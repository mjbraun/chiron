// Package bookclient speaks to the book server with its shared key, for
// the programs that drive Chiron from outside it: the chiron command on
// the Mac and the MCP server on the sprite. It knows the shelf, a
// chapter's text, the comments a reader left on it, a capture, and a
// change request.
package bookclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Client struct {
	// URL is where the book answers. Shared is the sprite's address,
	// where who is let in and every app's change requests are.
	URL    string
	Shared string
	Key    string
	HTTP   *http.Client
	// Patience is how long to keep knocking while a hibernated sprite
	// wakes; 90 seconds when zero.
	Patience time.Duration
	// Log, when set, hears about each wait on the server.
	Log func(format string, args ...any)
}

type APIError struct {
	Status int
	Detail string
}

func (e *APIError) Error() string { return fmt.Sprintf("%d: %s", e.Status, e.Detail) }

// Call sends one request and decodes the JSON reply into out. A sprite
// that is waking answers with a gateway error or no connection at all;
// those are retried for Patience.
func (c *Client) Call(method, path string, body any, out any) error {
	return c.call(c.URL, method, path, body, out)
}

// CallShared is Call for a route every app on the sprite shares.
func (c *Client) CallShared(method, path string, body any, out any) error {
	return c.call(c.Shared, method, path, body, out)
}

func (c *Client) call(base, method, path string, body any, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	patience := c.Patience
	if patience == 0 {
		patience = 90 * time.Second
	}
	deadline := time.Now().Add(patience)
	for {
		req, err := http.NewRequest(method, base+path, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.Key)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			var netErr net.Error
			if (errors.As(err, &netErr) || strings.Contains(err.Error(), "connection refused")) && time.Now().Before(deadline) {
				c.log("waiting for the server (%v)", err)
				time.Sleep(3 * time.Second)
				continue
			}
			return err
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout {
			if time.Now().Before(deadline) {
				c.log("waiting for the server (%d)", resp.StatusCode)
				time.Sleep(3 * time.Second)
				continue
			}
		}
		if resp.StatusCode/100 != 2 {
			var e struct {
				Detail string `json:"detail"`
			}
			json.Unmarshal(data, &e)
			if e.Detail == "" {
				e.Detail = strings.TrimSpace(string(data))
			}
			return &APIError{Status: resp.StatusCode, Detail: e.Detail}
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(data, out)
	}
}

func (c *Client) log(format string, args ...any) {
	if c.Log != nil {
		c.Log(format, args...)
	}
}

// A Row of the shelf, as GET /subjects lists it.
type Row struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	UnitsTotal   int    `json:"units_total"`
	UnitsCleared int    `json:"units_cleared"`
	Status       string `json:"status,omitempty"`
	Error        string `json:"error,omitempty"`
	Scale        string `json:"scale,omitempty"`
	Book         string `json:"book,omitempty"`
	Progress     string `json:"progress,omitempty"`
}

type Shelf struct {
	Subjects []Row  `json:"subjects"`
	Active   string `json:"active"`
}

func (c *Client) Shelf() (Shelf, error) {
	var s Shelf
	err := c.Call("GET", "/subjects", nil, &s)
	return s, err
}

// Where says, in a few words, where a row stands.
func Where(r Row, active string) string {
	switch {
	case r.Status == "failed":
		return "failed: " + r.Error
	case r.Status != "" && r.Status != "ready":
		if r.Progress != "" {
			return r.Status + ", " + r.Progress
		}
		return r.Status
	case r.Kind == "primer":
		return "ready"
	case r.ID == active:
		return fmt.Sprintf("%d/%d units, open now", r.UnitsCleared, r.UnitsTotal)
	default:
		return fmt.Sprintf("%d/%d units", r.UnitsCleared, r.UnitsTotal)
	}
}

// A Chapter as the server hands it to a reader.
type Chapter struct {
	Unit  string `json:"unit"`
	Title string `json:"title"`
	HTML  string `json:"html"`
}

// Chapter is the unit named, or the current one when unit is empty.
func (c *Client) Chapter(id, unit string) (*Chapter, error) {
	var out struct {
		Chapter        *Chapter `json:"chapter"`
		Authoring      bool     `json:"authoring"`
		AuthoringError string   `json:"authoring_error"`
	}
	path := "/chapter/" + id
	if unit != "" {
		path += "?unit=" + unit
	}
	if err := c.Call("GET", path, nil, &out); err != nil {
		return nil, err
	}
	if out.Chapter == nil && unit == "" && !out.Authoring && out.AuthoringError == "" {
		// Nothing has been opened yet: open it the way the app does, which
		// makes the first unit current and returns its chapter.
		if err := c.Call("POST", "/exchange", map[string]string{"subject": id, "phase": "start"}, &out); err != nil {
			return nil, err
		}
	}
	if out.Chapter == nil {
		if out.AuthoringError != "" {
			return nil, fmt.Errorf("%s: %s", id, out.AuthoringError)
		}
		if out.Authoring {
			return nil, fmt.Errorf("%s is still being written", id)
		}
		return nil, fmt.Errorf("%s has no chapter to read", id)
	}
	return out.Chapter, nil
}

// Markdown is the chapter as a reader of text gets it: its title as a
// heading, its body as Plain gives it.
func (ch *Chapter) Markdown() string {
	return fmt.Sprintf("# %s\n\n%s\n", ch.Title, Plain(ch.HTML))
}

var (
	blockEnd = regexp.MustCompile(`(?i)</(p|div|h[1-6]|li|blockquote|pre|tr|section|article|figcaption)>|<br\s*/?>`)
	tags     = regexp.MustCompile(`(?s)<[^>]*>`)
	blanks   = regexp.MustCompile(`\n{3,}`)
)

// Plain is a chapter's HTML as text: a blank line where a block ended,
// tags gone, entities unescaped.
func Plain(h string) string {
	h = blockEnd.ReplaceAllString(h, "\n\n")
	h = tags.ReplaceAllString(h, "")
	h = html.UnescapeString(h)
	lines := strings.Split(h, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	return strings.TrimSpace(blanks.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// Comments is what the reader said, with the comment tool, about passages
// of a chapter: remarks meant for another reader, so each comes under the
// words it is about, in the order of the page, as Markdown. The app's
// share button writes the same text (Mark.commentsMarkdown).
func (c *Client) Comments(id, unit string) (string, error) {
	ch, err := c.Chapter(id, unit)
	if err != nil {
		return "", err
	}
	var notes struct {
		Marks []struct {
			Kind     string `json:"kind"`
			Start    int    `json:"start"`
			End      int    `json:"end"`
			Text     string `json:"text"`
			Detached bool   `json:"detached"`
			Question string `json:"question"`
			Thread   []struct {
				Question string `json:"question"`
			} `json:"thread"`
		} `json:"marks"`
	}
	var missing *APIError
	if err := c.Call("GET", "/annotations/"+id+"/"+ch.Unit, nil, &notes); err != nil && !(errors.As(err, &missing) && missing.Status == http.StatusNotFound) {
		return "", err
	}
	marks := notes.Marks[:0]
	for _, m := range notes.Marks {
		if m.Kind == "comment" && m.Question != "" {
			marks = append(marks, m)
		}
	}
	if len(marks) == 0 {
		return fmt.Sprintf("No comments on %s (%s, %s).\n", ch.Title, id, ch.Unit), nil
	}
	// The page's order, with passages a revised copy dropped after it.
	sort.SliceStable(marks, func(i, j int) bool {
		a, b := marks[i], marks[j]
		if a.Detached != b.Detached {
			return b.Detached
		}
		if a.Detached {
			return false
		}
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		return a.End < b.End
	})
	var b strings.Builder
	fmt.Fprintf(&b, "# Comments on %s\n", ch.Title)
	for _, m := range marks {
		b.WriteString("\n")
		for _, line := range strings.Split(m.Text, "\n") {
			b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
		}
		if m.Detached {
			b.WriteString("\n(This passage is no longer in the text.)\n")
		}
		fmt.Fprintf(&b, "\n%s\n", m.Question)
		for _, t := range m.Thread {
			if t.Question != "" {
				fmt.Fprintf(&b, "\n%s\n", t.Question)
			}
		}
	}
	return b.String(), nil
}

// A Capture is a passage sent in to become a summary, a detail, a primer
// or a book.
type Capture struct {
	Text      string
	Prompt    string
	Scale     string
	Title     string
	SourceURL string
	SourceApp string
}

func (c *Client) Capture(in Capture) (map[string]any, error) {
	var out map[string]any
	err := c.Call("POST", "/primer/capture", map[string]any{
		"text": in.Text, "prompt": in.Prompt, "scale": in.Scale, "title": in.Title,
		"source_url": in.SourceURL, "source_app": in.SourceApp,
	}, &out)
	return out, err
}

// RequestChange hands the development agent a change to make to one of
// the apps the server knows.
func (c *Client) RequestChange(project, text string) (map[string]any, error) {
	var out map[string]any
	err := c.CallShared("POST", "/"+project+"/dev/requests", map[string]any{"text": text}, &out)
	return out, err
}
