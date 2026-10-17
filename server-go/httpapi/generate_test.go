package httpapi

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Records holds, renewals and releases, as the dev agent's test fake does.
type fakeKeeper struct {
	mu     sync.Mutex
	events []string
}

func (k *fakeKeeper) note(s string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.events = append(k.events, s)
	return nil
}
func (k *fakeKeeper) Hold(name string, d time.Duration) error  { return k.note("hold " + name) }
func (k *fakeKeeper) Renew(name string, d time.Duration) error { return k.note("renew " + name) }
func (k *fakeKeeper) Release(name string) error                { return k.note("release " + name) }
func (k *fakeKeeper) seen() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.events...)
}

// A book's generation runs for hours with no one connected, and the
// sprite pauses when no one is, so the job holds it awake from its first
// step to its last, whether it ends in a book or in a failure. The
// server here has no authoring spec, so the job fails at planning
// without a model call; the hold must still be released.
func TestGenerationHoldsTheSpriteAwakeUntilItEnds(t *testing.T) {
	corpus, err := filepath.Abs(filepath.Join("..", "..", "corpus"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "server")
	cfg := &Config{
		Subjects:   []SubjectSpec{{ID: "ai", Title: "How AI Works", CorpusDir: corpus, StateDir: t.TempDir()}},
		PrimersDir: t.TempDir(),
		Session: SessionConfig{
			MasteryGate: 0.8, ExtensionTrigger: 0.9, CheckItems: 9,
			CallbackFraction: 0.4, ChunkMinutes: 22, BreakMinutes: 5, LongBreakEveryChunks: 4,
		},
	}
	s, err := New(cfg, root)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	t.Cleanup(s.renders.Wait)
	k := &fakeKeeper{}
	s.Awake = k
	s.jobsMu.Lock()
	s.jobs["held"] = &Job{Slug: "held", Stage: "queued"}
	s.jobsMu.Unlock()

	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	s.generate("held", "Held", "a brief", nil, true)
	if !strings.Contains(logged.String(), "teach held: planning failed: authoring spec") {
		t.Fatalf("log %q: expected the job to fail at the authoring spec", logged.String())
	}

	ev := k.seen()
	if len(ev) < 2 || ev[0] != "hold generate-held" || ev[len(ev)-1] != "release generate-held" {
		t.Fatalf("events %v: want a hold first and a release last", ev)
	}
	s.jobsMu.Lock()
	job := *s.jobs["held"]
	s.jobsMu.Unlock()
	if !job.Done || job.Stage != "failed" {
		t.Fatalf("job %+v: expected to fail at planning with no authoring spec", job)
	}
}
