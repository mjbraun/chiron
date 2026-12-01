package bookclient

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A book server that answers the handful of routes the client speaks,
// remembering the last request.
type fake struct {
	last struct {
		method, path, auth string
		body               map[string]any
	}
	opened bool
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	f.last.method, f.last.path, f.last.auth = r.Method, r.URL.RequestURI(), r.Header.Get("Authorization")
	f.last.body = nil
	json.NewDecoder(r.Body).Decode(&f.last.body)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/subjects":
		json.NewEncoder(w).Encode(map[string]any{
			"active": "ai",
			"subjects": []map[string]any{
				{"id": "ai", "title": "How AI Works", "kind": "book", "units_total": 14, "units_cleared": 3},
				{"id": "primer-why", "title": "Why?", "kind": "primer", "status": "ready", "scale": "primer"},
			},
		})
	case r.URL.Path == "/chapter/ai" && !f.opened:
		json.NewEncoder(w).Encode(map[string]any{"chapter": nil})
	case r.URL.Path == "/exchange":
		f.opened = true
		json.NewEncoder(w).Encode(map[string]any{"chapter": map[string]any{"unit": "u1", "title": "Tokens", "html": "<h2>Tokens</h2><p>A <em>token</em> is a piece.</p><p>Two.</p>"}})
	case r.URL.Path == "/chapter/ai":
		json.NewEncoder(w).Encode(map[string]any{"chapter": map[string]any{"unit": r.URL.Query().Get("unit"), "title": "Tokens", "html": "<p>A <em>token</em> is a piece.</p>"}})
	case r.URL.Path == "/chapter/primer-why":
		json.NewEncoder(w).Encode(map[string]any{"authoring": true})
	case r.URL.Path == "/annotations/ai/u1":
		json.NewEncoder(w).Encode(map[string]any{"marks": []map[string]any{
			{"kind": "highlight", "start": 1, "end": 2, "text": "A", "question": "not a comment"},
			{"kind": "comment", "start": 30, "end": 34, "text": "Two.", "question": "Second remark", "thread": []map[string]any{{"question": "and more"}}},
			{"kind": "comment", "start": 3, "end": 8, "text": "token", "question": "First remark"},
			{"kind": "comment", "start": 0, "end": 0, "text": "gone", "detached": true, "question": "Detached remark"},
		}})
	case r.URL.Path == "/annotations/ai/u2":
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{"detail": "no annotations"})
	case r.URL.Path == "/primer/capture":
		json.NewEncoder(w).Encode(map[string]any{"subject": "primer-why", "status": "planning", "reply_md": "Which part?", "done": false})
	case r.URL.Path == "/shared/chiron/dev/requests":
		json.NewEncoder(w).Encode(map[string]any{"id": "r1", "text": f.last.body["text"], "status": "queued"})
	default:
		w.WriteHeader(http.StatusTeapot)
		json.NewEncoder(w).Encode(map[string]any{"detail": "no such route " + r.URL.Path})
	}
}

func newClient(t *testing.T) (*fake, *Client) {
	t.Helper()
	f := &fake{}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, &Client{URL: srv.URL, Shared: srv.URL + "/shared", Key: "k1", HTTP: srv.Client()}
}

func TestShelfCarriesTheKey(t *testing.T) {
	f, c := newClient(t)
	s, err := c.Shelf()
	if err != nil {
		t.Fatal(err)
	}
	if f.last.auth != "Bearer k1" {
		t.Errorf("auth %q", f.last.auth)
	}
	if len(s.Subjects) != 2 || s.Active != "ai" || s.Subjects[1].Kind != "primer" {
		t.Errorf("shelf %+v", s)
	}
	if got := Where(s.Subjects[0], s.Active); got != "3/14 units, open now" {
		t.Errorf("where %q", got)
	}
	if got := Where(s.Subjects[1], s.Active); got != "ready" {
		t.Errorf("where %q", got)
	}
}

func TestChapterOpensAnUnopenedBook(t *testing.T) {
	f, c := newClient(t)
	ch, err := c.Chapter("ai", "")
	if err != nil {
		t.Fatal(err)
	}
	if !f.opened || ch.Unit != "u1" || ch.Title != "Tokens" {
		t.Errorf("chapter %+v opened=%v", ch, f.opened)
	}
	if got := Plain(ch.HTML); got != "Tokens\n\nA token is a piece.\n\nTwo." {
		t.Errorf("plain %q", got)
	}
	ch, err = c.Chapter("ai", "u7")
	if err != nil || ch.Unit != "u7" || f.last.path != "/chapter/ai?unit=u7" {
		t.Errorf("unit: %v %+v %s", err, ch, f.last.path)
	}
	if _, err := c.Chapter("primer-why", ""); err == nil || !strings.Contains(err.Error(), "still being written") {
		t.Errorf("authoring: %v", err)
	}
}

func TestCommentsInPageOrder(t *testing.T) {
	_, c := newClient(t)
	md, err := c.Comments("ai", "")
	if err != nil {
		t.Fatal(err)
	}
	want := "# Comments on Tokens\n\n> token\n\nFirst remark\n\n> Two.\n\nSecond remark\n\nand more\n\n> gone\n\n(This passage is no longer in the text.)\n\nDetached remark\n"
	if md != want {
		t.Errorf("comments:\n%s\nwant:\n%s", md, want)
	}
	md, err = c.Comments("ai", "u2")
	if err != nil || md != "No comments on Tokens (ai, u2).\n" {
		t.Errorf("none: %v %q", err, md)
	}
}

func TestCaptureAndRequest(t *testing.T) {
	f, c := newClient(t)
	out, err := c.Capture(Capture{Text: "a passage", Prompt: "why", Scale: "primer", Title: "Why?"})
	if err != nil {
		t.Fatal(err)
	}
	if f.last.body["scale"] != "primer" || f.last.body["text"] != "a passage" || out["subject"] != "primer-why" {
		t.Errorf("capture sent %v got %v", f.last.body, out)
	}
	req, err := c.RequestChange("chiron", "make the wrench blue")
	if err != nil {
		t.Fatal(err)
	}
	if f.last.path != "/shared/chiron/dev/requests" || req["status"] != "queued" || req["text"] != "make the wrench blue" {
		t.Errorf("request %s %v", f.last.path, req)
	}
}

func TestErrorsCarryTheDetail(t *testing.T) {
	_, c := newClient(t)
	err := c.Call("GET", "/nowhere", nil, nil)
	var api *APIError
	if !errors.As(err, &api) || api.Status != http.StatusTeapot || api.Detail != "no such route /nowhere" {
		t.Errorf("err %v", err)
	}
}
