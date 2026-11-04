package writing

import "testing"

// The writer answers a finding, the editor answers back; a withdrawn
// finding says so, and what the writer said is kept as a ruling for the
// passes after.
func TestAThreadOnAFindingBecomesARuling(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	p, _ := st.Create("petsem")
	r := &Run{Pass: "review", PassName: "Accuracy review", Status: RunDone, StartedAt: "2026-11-04T10:00:00Z",
		Findings: []Finding{{ID: "f3", Quote: "not from a halted system", Problem: "isn't fully true of Fly"}, {ID: "f4", Quote: "x", Problem: "y"}}}
	st.SaveRun(p.ID, r)
	got, err := st.AddReplies(p.ID, r.ID, "f3",
		Reply{Who: ReplyWriter, Text: "True, but the gist is what we're capturing."},
		Reply{Who: ReplyEditor, Text: "Fair; the general claim holds.", Verdict: VerdictWithdrawn})
	if err != nil {
		t.Fatal(err)
	}
	f := got.Findings[0]
	if len(f.Thread) != 2 || !f.Withdrawn || f.Thread[0].At == "" {
		t.Fatalf("thread: %+v", f)
	}
	rulings := st.Rulings(p.ID)
	if len(rulings) != 1 || rulings[0].Said != "True, but the gist is what we're capturing." || rulings[0].Verdict != VerdictWithdrawn || rulings[0].Quote != "not from a halted system" {
		t.Fatalf("rulings: %+v", rulings)
	}
	if _, err := st.AddReplies(p.ID, r.ID, "f9", Reply{Who: ReplyWriter, Text: "?"}); err == nil {
		t.Fatal("an unknown finding")
	}
}
