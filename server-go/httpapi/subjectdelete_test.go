package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A book the learner had built is theirs to be rid of, like a primer or a
// PDF: it goes with its chapters, its record and its marks, and stays gone
// after a restart. A book the server is configured with is not the
// learner's to remove, and a primer goes through its own route.
func TestABuiltBookCanBeTakenOffTheShelf(t *testing.T) {
	parent := t.TempDir()
	copyTree(t, filepath.Join("..", "..", "corpus"), filepath.Join(parent, "corpus-tiny"))
	configured := t.TempDir()
	copyTree(t, filepath.Join("..", "..", "corpus"), configured)
	root := filepath.Join(parent, "server")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		Subjects:   []SubjectSpec{{ID: "ai", Title: "How AI Works", CorpusDir: configured, StateDir: t.TempDir()}},
		PrimersDir: t.TempDir(),
		Session:    SessionConfig{MasteryGate: 0.8, ExtensionTrigger: 0.9, CheckItems: 9, CallbackFraction: 0.4, ChunkMinutes: 22, BreakMinutes: 5, LongBreakEveryChunks: 4},
	}
	s, err := New(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.renders.Wait)
	if _, ok := s.subject("tiny"); !ok {
		t.Fatal("the built book beside the server was not discovered")
	}
	// Read a little, mark a little, file it on a shelf.
	do(t, s, "PUT", "/annotations/tiny/u1", `{"marks":[{"id":"m1","kind":"highlight","start":0,"end":5,"text":"model"}],"base_version":0}`, "")
	do(t, s, "POST", "/shelves", `{"name":"Work"}`, "")
	rows := shelf(t, s)
	if !rows["tiny"].Built || rows["ai"].Built {
		t.Fatalf("the shelf says which books were built here: tiny %+v, ai %+v", rows["tiny"], rows["ai"])
	}

	w := do(t, s, "DELETE", "/subjects/tiny", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if _, ok := s.subject("tiny"); ok {
		t.Error("tiny is still on the shelf")
	}
	if w := do(t, s, "GET", "/subjects", "", ""); strings.Contains(w.Body.String(), `"tiny"`) {
		t.Errorf("the shelf still lists it:\n%s", w.Body)
	}
	for _, dir := range []string{filepath.Join(parent, "corpus-tiny"), filepath.Join(parent, "state", "tiny")} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s is still there", dir)
		}
	}
	again := newServerAt(t, s)
	if _, ok := again.subject("tiny"); ok {
		t.Error("it came back after a restart")
	}

	if w := do(t, s, "DELETE", "/subjects/tiny", "", ""); w.Code != http.StatusNotFound {
		t.Errorf("deleting it twice -> %d", w.Code)
	}
	if w := do(t, s, "DELETE", "/subjects/ai", "", ""); w.Code != http.StatusConflict {
		t.Errorf("a configured book -> %d %s", w.Code, w.Body)
	}
	if _, ok := s.subject("ai"); !ok {
		t.Error("and the configured book is still there")
	}
}

// A primer has its own route; the book route does not take it.
func TestAPrimerIsNotTakenOffTheShelfAsABook(t *testing.T) {
	s := newServer(t, "")
	s.chain = &cannedChain{payload: primerPayload()}
	rep := capture(t, s, `{"text":"Each hop appends a caveat.","prompt":"How do macaroons attenuate?"}`)
	s.renders.Wait()
	if w := do(t, s, "DELETE", "/subjects/"+rep.Subject, "", ""); w.Code != http.StatusConflict {
		t.Errorf("a primer through the book route -> %d %s", w.Code, w.Body)
	}
	if _, ok := s.subject(rep.Subject); !ok {
		t.Error("and the primer is still there")
	}
}
