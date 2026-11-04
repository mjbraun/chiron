package writing

import (
	"errors"
	"strings"
	"testing"
)

// A piece is made, saved at a version, caught when two devices both
// changed it, kept as revisions and forgotten whole.
func TestAPieceIsSavedAtAVersionAndAConflictIsCaught(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	p, err := st.Create("Why sbd")
	if err != nil {
		t.Fatal(err)
	}
	if !ValidID(p.ID) || p.Title != "Why sbd" || p.Version != 1 || p.Text != "" || p.CreatedAt == "" {
		t.Fatalf("new piece: %+v", p)
	}
	text := "A block device, not a filesystem."
	got, err := st.Update(p.ID, Change{BaseVersion: 1, Text: &text})
	if err != nil || got.Version != 2 || got.Text != text {
		t.Fatalf("update: %+v %v", got, err)
	}
	// The other device still thinks it is at version 1.
	other := "Something else entirely."
	server, err := st.Update(p.ID, Change{BaseVersion: 1, Text: &other})
	if !errors.Is(err, ErrConflict) || server == nil || server.Text != text || server.Version != 2 {
		t.Fatalf("a stale save must come back as a conflict with the server's copy: %+v %v", server, err)
	}
	prompt := "For engineers who have used EBS."
	got, err = st.Update(p.ID, Change{BaseVersion: 2, Prompt: &prompt})
	if err != nil || got.Prompt != prompt || got.Text != text || got.Version != 3 {
		t.Fatalf("a prompt-only change keeps the text: %+v %v", got, err)
	}
	if list := st.List(); len(list) != 1 || list[0].ID != p.ID {
		t.Fatalf("list: %+v", list)
	}
	if err := st.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(p.ID); err == nil {
		t.Fatal("a deleted piece is gone")
	}
}

// A revision keeps the text as it was. Keeping the same text twice is
// one revision, and marking it major later names it.
func TestRevisionsKeepTheTextAndAreNotDuplicated(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	p, _ := st.Create("x")
	one := "First draft."
	st.Update(p.ID, Change{BaseVersion: 1, Text: &one})
	r1, err := st.Keep(p.ID, "", false)
	if err != nil || r1.N != 1 || r1.Text != one || r1.Major {
		t.Fatalf("keep: %+v %v", r1, err)
	}
	again, _ := st.Keep(p.ID, "after the workshop", true)
	if again.N != 1 || !again.Major || again.Note != "after the workshop" {
		t.Fatalf("the same text is the same revision, now major: %+v", again)
	}
	two := "Second draft."
	st.Update(p.ID, Change{BaseVersion: 2, Text: &two})
	r2, _ := st.Keep(p.ID, "", false)
	if r2.N != 2 {
		t.Fatalf("new text is a new revision: %+v", r2)
	}
	revs := st.Revisions(p.ID)
	if len(revs) != 2 || revs[0].N != 1 || revs[0].Text != "" || !revs[0].Major {
		t.Fatalf("the list is oldest first and leaves the text out: %+v", revs)
	}
	back, err := st.Revision(p.ID, 1)
	if err != nil || back.Text != one {
		t.Fatalf("revision 1: %+v %v", back, err)
	}
}

// Runs are kept per piece, newest first, and a finding can be dismissed.
func TestRunsAreKeptAndFindingsDismissed(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	p, _ := st.Create("x")
	a := &Run{Pass: "sanding", Status: RunDone, StartedAt: "2026-11-04T10:00:00Z",
		Findings: []Finding{{ID: "f1", Quote: "really", Problem: "filler"}}}
	if err := st.SaveRun(p.ID, a); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(a.ID, "run-") {
		t.Fatalf("a run gets an id: %q", a.ID)
	}
	b := &Run{Pass: "hedges", Status: RunRunning, StartedAt: "2026-11-04T11:00:00Z"}
	st.SaveRun(p.ID, b)
	runs := st.Runs(p.ID)
	if len(runs) != 2 || runs[0].ID != b.ID {
		t.Fatalf("newest first: %+v", runs)
	}
	got, err := st.SetDismissed(p.ID, a.ID, "f1", true)
	if err != nil || !got.Findings[0].Dismissed {
		t.Fatalf("dismiss: %+v %v", got, err)
	}
	if _, err := st.SetDismissed(p.ID, a.ID, "f9", true); err == nil {
		t.Fatal("an unknown finding is an error")
	}
}

func TestIDsAreChecked(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	for _, id := range []string{"", "piece-", "piece-../../x", "doc-12345678", "piece-1234567g"} {
		if _, err := st.Get(id); err == nil {
			t.Fatalf("%q must not resolve", id)
		}
	}
}

func TestARunCanBeDeleted(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	p, _ := st.Create("x")
	r := &Run{Pass: "review", Status: RunDone, StartedAt: "2026-11-04T10:00:00Z"}
	st.SaveRun(p.ID, r)
	if err := st.DeleteRun(p.ID, r.ID); err != nil || len(st.Runs(p.ID)) != 0 {
		t.Fatalf("delete: %v", err)
	}
	if err := st.DeleteRun(p.ID, "run-../../piece"); err == nil {
		t.Fatal("ids are checked")
	}
}
