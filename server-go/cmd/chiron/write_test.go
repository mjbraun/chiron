package main

import (
	"encoding/json"
	"fmt"
	"github.com/mjbraun/chiron/server/bookclient"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The requests the write commands make, against a server that answers
// as the book server does.
type writeFake struct {
	seen    []string
	bodies  map[string]map[string]any
	raw     map[string][]byte
	shelves []map[string]string
}

func (f *writeFake) serve(w http.ResponseWriter, r *http.Request) {
	key := r.Method + " " + r.URL.Path
	f.seen = append(f.seen, key)
	data, _ := io.ReadAll(r.Body)
	if r.Header.Get("Content-Type") == "application/json" {
		var b map[string]any
		json.Unmarshal(data, &b)
		f.bodies[key] = b
	} else {
		f.raw[r.URL.RequestURI()] = data
	}
	enc := json.NewEncoder(w)
	switch {
	case key == "POST /pieces":
		enc.Encode(map[string]any{"id": "piece-0000abcd", "title": "petsem", "version": 1})
	case key == "GET /pieces/piece-0000abcd":
		enc.Encode(map[string]any{"piece": map[string]any{"id": "piece-0000abcd", "version": 7, "title": "Why sbd", "text": "A block device.\n\nNot a filesystem."}})
	case key == "GET /pieces/piece-0000ffff":
		enc.Encode(map[string]any{"piece": map[string]any{"id": "piece-0000ffff", "title": "Ignored", "text": "# Its own heading\n\nBody"}})
	case key == "PUT /pieces/piece-0000abcd":
		enc.Encode(map[string]any{"id": "piece-0000abcd", "version": 8})
	case key == "POST /pieces/piece-0000abcd/revisions":
		enc.Encode(map[string]any{"n": 1, "major": true})
	case key == "DELETE /pieces/piece-0000abcd/runs/run-1":
		enc.Encode(map[string]any{"deleted": "run-1"})
	case key == "DELETE /pieces/piece-0000abcd/notes/note-1":
		enc.Encode(map[string]any{"deleted": "note-1"})
	case key == "GET /writing/settings":
		enc.Encode(map[string]any{"passes": []map[string]any{{"id": "accuracy", "name": "Accuracy", "notes": true}, {"id": "sanding", "name": "Sanding"}}})
	case strings.HasSuffix(key, "/notes"), strings.HasSuffix(key, "/reviews"):
		enc.Encode(map[string]any{"id": "x"})
	case key == "POST /documents":
		enc.Encode(map[string]any{"id": "doc-1"})
	case key == "PUT /documents/doc-1/file":
		enc.Encode(map[string]any{"document": map[string]any{"id": "doc-1", "version": 2}, "ink": map[string]int{"carried": 1}})
	case key == "PUT /readings/read-1/file", key == "POST /readings/read-1/refetch":
		enc.Encode(map[string]any{"reading": map[string]any{"id": "read-1", "version": 2}})
	case key == "PUT /subjects/primer-1/units/p1/text", key == "PUT /subjects/ai/units/u3/text":
		enc.Encode(map[string]any{"version": 2})
	case key == "GET /subjects/ai/units/u3/text":
		w.Header().Set("Content-Type", "text/markdown")
		fmt.Fprint(w, "---\nassumes: []\n---\n\n## Hardware\n\nA chip is a lot of switches.\n")
	case key == "GET /shelves":
		enc.Encode(map[string]any{"shelves": f.shelves})
	case key == "POST /shelves":
		enc.Encode(map[string]any{"id": "s-new"})
	case strings.HasSuffix(key, "/shelf"):
		enc.Encode(map[string]any{})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func writeClient(t *testing.T) (*client, *writeFake) {
	f := &writeFake{bodies: map[string]map[string]any{}, raw: map[string][]byte{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return &client{&bookclient.Client{URL: srv.URL, Key: "k", HTTP: srv.Client()}}, f
}

func file(t *testing.T, name, text string) string {
	p := filepath.Join(t.TempDir(), name)
	os.WriteFile(p, []byte(text), 0o644)
	return p
}

func TestWriteNewMakesAPieceWithItsDraftAndPrompt(t *testing.T) {
	c, f := writeClient(t)
	draft := file(t, "blogpost.txt", "It's a hard time to be in infosec.")
	if _, err := run(c, "write", []string{"new", "-title", "petsem", "-file", draft, "-prompt", "For engineers."}, nil); err != nil {
		t.Fatal(err)
	}
	if f.bodies["POST /pieces"]["title"] != "petsem" {
		t.Fatalf("create: %v", f.bodies)
	}
	put := f.bodies["PUT /pieces/piece-0000abcd"]
	if put["text"] != "It's a hard time to be in infosec." || put["prompt"] != "For engineers." || put["base_version"] != float64(1) {
		t.Fatalf("the draft goes up at the new piece's version: %v", put)
	}
}

func TestWriteNoteAndReviewSendTheFiles(t *testing.T) {
	c, f := writeClient(t)
	notes := file(t, "beats.txt", "* Vault was slow")
	if _, err := run(c, "write", []string{"note", "piece-0000abcd", "-title", "Beats", "-kind", "notes", "-file", notes}, nil); err != nil {
		t.Fatal(err)
	}
	if b := f.bodies["POST /pieces/piece-0000abcd/notes"]; b["title"] != "Beats" || b["text"] != "* Vault was slow" || b["kind"] != "notes" {
		t.Fatalf("note: %v", b)
	}
	review := file(t, "review.txt", "- \"Hasicorp\" should be HashiCorp.")
	if _, err := run(c, "write", []string{"review", "piece-0000abcd", "-name", "Accuracy", "-file", review}, nil); err != nil {
		t.Fatal(err)
	}
	if b := f.bodies["POST /pieces/piece-0000abcd/reviews"]; b["name"] != "Accuracy" || !strings.Contains(b["text"].(string), "HashiCorp") {
		t.Fatalf("review: %v", b)
	}
}

func TestPDFGoesUpWithItsPageCount(t *testing.T) {
	c, f := writeClient(t)
	pdf := file(t, "bis-box-b.pdf", "%PDF-1.4\n1 0 obj << /Type /Pages >> endobj\n2 0 obj << /Type /Page >> endobj\n3 0 obj << /Type/Page >> endobj\n%%EOF")
	if _, err := run(c, "pdf", []string{pdf}, nil); err != nil {
		t.Fatal(err)
	}
	for uri, body := range f.raw {
		if strings.HasPrefix(uri, "/documents?") {
			if !strings.Contains(uri, "pages=2") || !strings.Contains(uri, "title=bis-box-b") || !strings.HasPrefix(string(body), "%PDF") {
				t.Fatalf("upload %s", uri)
			}
			return
		}
	}
	t.Fatalf("no upload: %v", f.seen)
}

func TestAReplacementGoesToTheRowsOwnRoute(t *testing.T) {
	c, f := writeClient(t)
	pdf := file(t, "paper-v2.pdf", "%PDF-1.4\n1 0 obj << /Type /Page >> endobj\n2 0 obj << /Type /Page >> endobj\n%%EOF")
	out, err := run(c, "replace", []string{"doc-1", pdf}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"version": 2`) {
		t.Fatalf("answer: %s", out)
	}
	if body, ok := f.raw["/documents/doc-1/file?pages=2"]; !ok || !strings.HasPrefix(string(body), "%PDF") {
		t.Fatalf("the PDF went up with its page count: %v", f.seen)
	}
	epub := file(t, "book-v2.epub", "PK\x03\x04 a book")
	if _, err := run(c, "replace", []string{"read-1", epub}, nil); err != nil {
		t.Fatal(err)
	}
	if body, ok := f.raw["/readings/read-1/file"]; !ok || !strings.HasPrefix(string(body), "PK") {
		t.Fatalf("the book went up: %v", f.seen)
	}
	md := file(t, "revised.md", "## Hardware\n\nA chip is a great many switches.\n")
	if _, err := run(c, "replace", []string{"ai", md}, nil); err == nil {
		t.Fatal("a built book's chapter is named with -unit")
	}
	if _, err := run(c, "replace", []string{"ai", md, "-unit", "u3"}, nil); err != nil {
		t.Fatal(err)
	}
	if body, ok := f.raw["/subjects/ai/units/u3/text"]; !ok || !strings.HasPrefix(string(body), "## Hardware") {
		t.Fatalf("the chapter went up as markdown: %v", f.seen)
	}
	if _, err := run(c, "replace", []string{"primer-1", md}, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.raw["/subjects/primer-1/units/p1/text"]; !ok {
		t.Fatalf("a primer's one chapter needs no -unit: %v", f.seen)
	}
	out, err = run(c, "text", []string{"ai", "-unit", "u3"}, nil)
	if err != nil || !strings.HasPrefix(out, "---\nassumes") || !strings.Contains(out, "## Hardware") {
		t.Fatalf("text: %v %q", err, out)
	}
	if _, err := run(c, "refetch", []string{"read-1"}, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.seen, "POST /readings/read-1/refetch") {
		t.Fatalf("refetch: %v", f.seen)
	}
}

func TestShelveMakesTheShelfOnlyWhenThereIsNone(t *testing.T) {
	c, f := writeClient(t)
	if _, err := run(c, "shelve", []string{"piece-0000abcd", "-shelf", "petsem"}, nil); err != nil {
		t.Fatal(err)
	}
	if f.bodies["POST /shelves"]["name"] != "petsem" || f.bodies["PUT /subjects/piece-0000abcd/shelf"]["shelf"] != "s-new" {
		t.Fatalf("made and filed: %v", f.bodies)
	}
	c, f = writeClient(t)
	f.shelves = []map[string]string{{"id": "s-1", "name": "petsem"}}
	run(c, "shelve", []string{"doc-1", "-shelf", "petsem"}, nil)
	if _, made := f.bodies["POST /shelves"]; made || f.bodies["PUT /subjects/doc-1/shelf"]["shelf"] != "s-1" {
		t.Fatalf("filed on the one there: %v", f.bodies)
	}
}

// An older draft goes in as the text at the piece's current version, and
// is then marked a revision with what it was.
func TestWriteTextAndRevisionBuildAHistory(t *testing.T) {
	c, f := writeClient(t)
	old := file(t, "draft.md", "The first draft.")
	out, err := run(c, "write", []string{"text", "piece-0000abcd", "-file", old}, nil)
	if err != nil || !strings.Contains(out, "version 8") {
		t.Fatalf("text: %q %v", out, err)
	}
	if b := f.bodies["PUT /pieces/piece-0000abcd"]; b["text"] != "The first draft." || b["base_version"] != float64(7) {
		t.Fatalf("put at the current version: %v", b)
	}
	if _, err := run(c, "write", []string{"revision", "piece-0000abcd", "-note", "draft.md, 2026-07-28"}, nil); err != nil {
		t.Fatal(err)
	}
	if f.bodies["POST /pieces/piece-0000abcd/revisions"]["note"] != "draft.md, 2026-07-28" {
		t.Fatalf("revision: %v", f.bodies)
	}
	out, _ = run(c, "write", []string{"passes"}, nil)
	if !strings.Contains(out, "accuracy") || !strings.Contains(out, "reads the notes") {
		t.Fatalf("passes: %q", out)
	}
}

func TestWriteUnnoteRemovesTheNote(t *testing.T) {
	c, f := writeClient(t)
	if _, err := run(c, "write", []string{"unnote", "piece-0000abcd", "note-1"}, nil); err != nil {
		t.Fatal(err)
	}
	if f.seen[len(f.seen)-1] != "DELETE /pieces/piece-0000abcd/notes/note-1" {
		t.Fatalf("seen: %v", f.seen)
	}
}

func TestWriteUnrunForgetsTheRun(t *testing.T) {
	c, f := writeClient(t)
	if _, err := run(c, "write", []string{"unrun", "piece-0000abcd", "run-1"}, nil); err != nil {
		t.Fatal(err)
	}
	if f.seen[len(f.seen)-1] != "DELETE /pieces/piece-0000abcd/runs/run-1" {
		t.Fatalf("seen: %v", f.seen)
	}
}

// A piece goes out as Markdown: its title as the heading, unless the
// draft opens on a heading of its own.
func TestWriteExportPrintsMarkdown(t *testing.T) {
	c, _ := writeClient(t)
	out, err := run(c, "write", []string{"export", "piece-0000abcd"}, nil)
	if err != nil || out != "# Why sbd\n\nA block device.\n\nNot a filesystem.\n" {
		t.Fatalf("export: %q %v", out, err)
	}
	out, _ = run(c, "write", []string{"export", "piece-0000ffff"}, nil)
	if out != "# Its own heading\n\nBody\n" {
		t.Fatalf("a draft with its own heading: %q", out)
	}
}
