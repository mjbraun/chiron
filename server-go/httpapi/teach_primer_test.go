package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// "Teach me something else" made a smart book of whatever was asked,
// a primer included (2026-11-11: "a primer on ISO 42001 and 27001" came
// back as nine units with a placement check). A conversation that
// settles on a primer builds a primer: a document on the shelf, and no
// generation job.
func TestTeachCreateAtPrimerScaleWritesAPrimer(t *testing.T) {
	s := newServer(t, "")
	chain := &cannedChain{payload: primerPayload()}
	s.chain = chain
	generated := false
	s.startGenerate = func(slug, title, brief string, named []string, plan bool) { generated = true }

	w := do(t, s, "POST", "/teach/create",
		`{"slug":"iso-primer","title":"ISO 42001 and 27001","brief":"I run security at an infrastructure company and want the short version.","scale":"primer","prompt":"write me a primer on ISO 42001 and 27001"}`, "")
	if w.Code != http.StatusOK {
		t.Fatalf("create -> %d: %s", w.Code, w.Body.String())
	}
	var rep scaledReply
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Scale != "primer" || !strings.HasPrefix(rep.Subject, "primer-") {
		t.Fatalf("reply = %+v", rep)
	}
	s.renders.Wait()
	if generated {
		t.Fatal("a primer must not start a book's generation")
	}
	if len(s.jobs) != 0 {
		t.Fatalf("a primer left a generation job: %v", s.jobs)
	}
	if !strings.Contains(chain.user, "the short version") || !strings.Contains(chain.user, "write me a primer on ISO 42001") {
		t.Errorf("author prompt lacks the brief or the ask:\n%s", chain.user)
	}
	row := shelf(t, s)[rep.Subject]
	if row.Kind != "primer" || row.Status != "ready" || row.Title != "ISO 42001 and 27001" {
		t.Fatalf("row = %+v", row)
	}
}

func TestTeachCreateRefusesAScaleItDoesNotBuild(t *testing.T) {
	s := newServer(t, "")
	w := do(t, s, "POST", "/teach/create", `{"slug":"x1","title":"x","brief":"y","scale":"summary"}`, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create -> %d: %s", w.Code, w.Body.String())
	}
}
