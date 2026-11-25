package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/mjbraun/chiron/server/bookclient"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The writing side from a shell: bring a piece begun elsewhere in, with
// what it was written from, and file what goes with it on a shelf.

const writeUsage = `  chiron write new -title T [-file F] [-prompt P]
                                       a piece of writing; -file is its draft so far
  chiron write note ID -title T [-kind K] -file F
                                       keep a note beside the draft; K is notes,
                                       source, draft or review
  chiron write unnote ID NOTE          take a note away from the piece
  chiron write unrun ID RUN            forget a pass's or a review's run
  chiron write review ID -name N -file F
                                       a review someone gave, pinned to the draft
  chiron write text ID -file F         replace the draft with the file's text
  chiron write revision ID [-note N]   mark the draft as it stands a revision
  chiron write passes                  the pass library, by id and name
  chiron write show ID                 the piece, its notes and its runs
  chiron write export ID               the piece as Markdown, to stdout
  chiron pdf FILE [-title T]           put a PDF in the library
  chiron shelve ID -shelf NAME         file a row on a shelf, made if need be
  chiron replace ID FILE [-unit U]     a revised copy in the row's place, the old one
                                       kept as a version: a PDF or an EPUB whole; a
                                       primer's text, or one chapter (-unit) of a
                                       built book, as markdown
  chiron refetch ID                    a page read from the web, fetched again
  chiron text ID [-unit U]             a primer's text, or a chapter's, as markdown
`

func (c *client) write(args []string) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("%w: write needs new, note, review or show", errUsage)
	}
	switch args[0] {
	case "new":
		return c.writeNew(args[1:])
	case "note":
		return c.writeNote(args[1:])
	case "review":
		return c.writeReview(args[1:])
	case "unnote":
		if len(args) < 3 {
			return "", fmt.Errorf("%w: write unnote needs a piece id and a note id", errUsage)
		}
		if err := c.Call("DELETE", "/pieces/"+args[1]+"/notes/"+args[2], nil, nil); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s no longer has %s\n", args[1], args[2]), nil
	case "unrun":
		if len(args) < 3 {
			return "", fmt.Errorf("%w: write unrun needs a piece id and a run id", errUsage)
		}
		if err := c.Call("DELETE", "/pieces/"+args[1]+"/runs/"+args[2], nil, nil); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s no longer has %s\n", args[1], args[2]), nil
	case "text":
		return c.writeText(args[1:])
	case "revision":
		return c.writeRevision(args[1:])
	case "passes":
		var set struct {
			Passes []struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Notes bool   `json:"notes"`
			} `json:"passes"`
		}
		if err := c.Call("GET", "/writing/settings", nil, &set); err != nil {
			return "", err
		}
		var b strings.Builder
		for _, p := range set.Passes {
			reads := ""
			if p.Notes {
				reads = "  (reads the notes)"
			}
			fmt.Fprintf(&b, "%-20s %s%s\n", p.ID, p.Name, reads)
		}
		return b.String(), nil
	case "export":
		if len(args) < 2 {
			return "", fmt.Errorf("%w: write export needs a piece id", errUsage)
		}
		var d struct {
			Piece struct {
				Title string `json:"title"`
				Text  string `json:"text"`
			} `json:"piece"`
		}
		if err := c.Call("GET", "/pieces/"+args[1], nil, &d); err != nil {
			return "", err
		}
		return markdown(d.Piece.Title, d.Piece.Text), nil
	case "show":
		if len(args) < 2 {
			return "", fmt.Errorf("%w: write show needs a piece id", errUsage)
		}
		var out json.RawMessage
		if err := c.Call("GET", "/pieces/"+args[1], nil, &out); err != nil {
			return "", err
		}
		return pretty(out), nil
	default:
		return "", fmt.Errorf("%w: unknown write command %q", errUsage, args[0])
	}
}

func (c *client) writeNew(args []string) (string, error) {
	fs := flags("write new", args)
	title := fs.String("title", "", "the piece's title")
	file := fs.String("file", "", "its draft so far")
	prompt := fs.String("prompt", "", "who it is for and what it must land")
	if err := fs.Parse(args); err != nil {
		return "", fmt.Errorf("%w: %v", errUsage, err)
	}
	if *title == "" {
		return "", fmt.Errorf("%w: write new needs -title", errUsage)
	}
	var p struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	if err := c.Call("POST", "/pieces", map[string]string{"title": *title}, &p); err != nil {
		return "", err
	}
	change := map[string]any{"base_version": p.Version}
	if *file != "" {
		b, err := os.ReadFile(*file)
		if err != nil {
			return "", err
		}
		change["text"] = string(b)
	}
	if *prompt != "" {
		change["prompt"] = *prompt
	}
	var out json.RawMessage
	if len(change) > 1 {
		if err := c.Call("PUT", "/pieces/"+p.ID, change, &out); err != nil {
			return "", err
		}
	} else if err := c.Call("GET", "/pieces/"+p.ID, nil, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

func (c *client) writeText(args []string) (string, error) {
	fs := flags("write text", args)
	file := fs.String("file", "", "the draft's new text")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	if *file == "" {
		return "", fmt.Errorf("%w: write text needs -file", errUsage)
	}
	b, err := os.ReadFile(*file)
	if err != nil {
		return "", err
	}
	var cur struct {
		Piece struct {
			Version int `json:"version"`
		} `json:"piece"`
	}
	if err := c.Call("GET", "/pieces/"+id, nil, &cur); err != nil {
		return "", err
	}
	var out struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	if err := c.Call("PUT", "/pieces/"+id, map[string]any{"base_version": cur.Piece.Version, "text": string(b)}, &out); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s is at version %d\n", out.ID, out.Version), nil
}

func (c *client) writeRevision(args []string) (string, error) {
	fs := flags("write revision", args)
	note := fs.String("note", "", "what this revision is")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	var out json.RawMessage
	if err := c.Call("POST", "/pieces/"+id+"/revisions", map[string]string{"note": *note}, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

func (c *client) writeNote(args []string) (string, error) {
	fs := flags("write note", args)
	title := fs.String("title", "", "what the note is")
	kind := fs.String("kind", "notes", "notes, source, draft or review")
	file := fs.String("file", "", "the note's text")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	if *title == "" || *file == "" {
		return "", fmt.Errorf("%w: write note needs -title and -file", errUsage)
	}
	b, err := os.ReadFile(*file)
	if err != nil {
		return "", err
	}
	var out json.RawMessage
	if err := c.Call("POST", "/pieces/"+id+"/notes", map[string]string{"title": *title, "kind": *kind, "text": string(b)}, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

func (c *client) writeReview(args []string) (string, error) {
	fs := flags("write review", args)
	name := fs.String("name", "Review", "whose review, or what kind")
	file := fs.String("file", "", "the review as given")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	if *file == "" {
		return "", fmt.Errorf("%w: write review needs -file", errUsage)
	}
	b, err := os.ReadFile(*file)
	if err != nil {
		return "", err
	}
	var out json.RawMessage
	if err := c.Call("POST", "/pieces/"+id+"/reviews", map[string]string{"name": *name, "text": string(b)}, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

var pdfPage = regexp.MustCompile(`/Type\s*/Page[^s]`)

// pdf uploads a PDF to the library. The page count is read from the file
// itself, near enough for the row's "n pages".
func (c *client) pdf(args []string) (string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", fmt.Errorf("%w: pdf needs a file", errUsage)
	}
	path := args[0]
	fs := flags("pdf", args)
	title := fs.String("title", "", "the row's title; the file's name when empty")
	if err := fs.Parse(args[1:]); err != nil {
		return "", fmt.Errorf("%w: %v", errUsage, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if *title == "" {
		*title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	pages := len(pdfPage.FindAll(data, -1))
	q := url.Values{"title": {*title}, "pages": {fmt.Sprint(pages)}}
	req, err := http.NewRequest("POST", c.URL+"/documents?"+q.Encode(), bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Content-Type", "application/pdf")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", &bookclient.APIError{Status: resp.StatusCode, Detail: strings.TrimSpace(string(body))}
	}
	var out json.RawMessage = body
	return pretty(out), nil
}

// replace puts a revised copy of a PDF or an imported book in the row's
// place, under the same id: the shelf, the place in it and what the
// reader added stay with it. A PDF's pages are taken to be where they
// were; the app, which reads both copies, says where each page went.
func (c *client) replace(args []string) (string, error) {
	if len(args) < 2 || strings.HasPrefix(args[0], "-") || strings.HasPrefix(args[1], "-") {
		return "", fmt.Errorf("%w: replace needs an id and a file", errUsage)
	}
	id, path := args[0], args[1]
	fs := flags("replace", args)
	unit := fs.String("unit", "", "the chapter, for a built book; a primer has one")
	if err := fs.Parse(args[2:]); err != nil {
		return "", fmt.Errorf("%w: %v", errUsage, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var route, kind string
	switch {
	case strings.HasPrefix(id, "doc-"):
		pages := len(pdfPage.FindAll(data, -1))
		q := url.Values{"pages": {fmt.Sprint(pages)}}
		route, kind = "/documents/"+id+"/file?"+q.Encode(), "application/pdf"
	case strings.HasPrefix(id, "read-"):
		route, kind = "/readings/"+id+"/file", "application/epub+zip"
	default:
		u, err := unitOf(id, *unit)
		if err != nil {
			return "", err
		}
		route, kind = "/subjects/"+id+"/units/"+u+"/text", "text/markdown"
	}
	return c.send("PUT", route, kind, data)
}

// unitOf is the chapter a text command is about: a primer has the one.
func unitOf(id, unit string) (string, error) {
	if unit != "" {
		return unit, nil
	}
	if strings.HasPrefix(id, "primer-") {
		return "p1", nil
	}
	return "", fmt.Errorf("%w: a built book needs -unit", errUsage)
}

// text prints a primer's text, or one chapter of a built book, as the
// markdown a revision is made from.
func (c *client) text(args []string) (string, error) {
	fs := flags("text", args)
	unit := fs.String("unit", "", "the chapter, for a built book; a primer has one")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	u, err := unitOf(id, *unit)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest("GET", c.URL+"/subjects/"+id+"/units/"+u+"/text", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", &bookclient.APIError{Status: resp.StatusCode, Detail: strings.TrimSpace(string(body))}
	}
	return string(body), nil
}

// refetch reads a page from the web again, in its place on the shelf.
func (c *client) refetch(args []string) (string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", fmt.Errorf("%w: refetch needs an id", errUsage)
	}
	return c.send("POST", "/readings/"+args[0]+"/refetch", "", nil)
}

// send is a request with a body that is not JSON, answered with JSON.
func (c *client) send(method, route, contentType string, data []byte) (string, error) {
	req, err := http.NewRequest(method, c.URL+route, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", &bookclient.APIError{Status: resp.StatusCode, Detail: strings.TrimSpace(string(body))}
	}
	var out json.RawMessage = body
	return pretty(out), nil
}

// shelve files a row on the shelf of that name, making the shelf first
// when there is none.
func (c *client) shelve(args []string) (string, error) {
	fs := flags("shelve", args)
	name := fs.String("shelf", "", "the shelf's name")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	if *name == "" {
		return "", fmt.Errorf("%w: shelve needs -shelf", errUsage)
	}
	var list struct {
		Shelves []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"shelves"`
	}
	if err := c.Call("GET", "/shelves", nil, &list); err != nil {
		return "", err
	}
	shelf := ""
	for _, s := range list.Shelves {
		if s.Name == *name {
			shelf = s.ID
		}
	}
	if shelf == "" {
		var made struct {
			ID string `json:"id"`
		}
		if err := c.Call("POST", "/shelves", map[string]string{"name": *name}, &made); err != nil {
			return "", err
		}
		shelf = made.ID
	}
	if err := c.Call("PUT", "/subjects/"+id+"/shelf", map[string]string{"shelf": shelf}, nil); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s is on %q (%s)\n", id, *name, shelf), nil
}

// markdown is a piece as a Markdown file: its title as the heading,
// unless the draft opens on a heading of its own, and a final newline.
func markdown(title, text string) string {
	body := strings.TrimRight(text, "\n") + "\n"
	if strings.HasPrefix(strings.TrimLeft(text, "\n"), "# ") {
		return strings.TrimLeft(body, "\n")
	}
	return "# " + title + "\n\n" + body
}
