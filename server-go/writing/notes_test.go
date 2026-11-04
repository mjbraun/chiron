package writing

import (
	"strings"
	"testing"
)

// A piece keeps what the writer works from beside the draft: beats, an
// outline, research, sources, other drafts. Listed without their text,
// read one at a time, removed when no longer wanted.
func TestNotesAreKeptBesideTheDraft(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	p, _ := st.Create("petsem")
	beats, err := st.AddNote(p.ID, Note{Title: "Beats", Kind: NoteNotes, Text: "* Vault was slow"})
	if err != nil || !strings.HasPrefix(beats.ID, "note-") || beats.AddedAt == "" {
		t.Fatalf("add: %+v %v", beats, err)
	}
	st.AddNote(p.ID, Note{Title: "Research", Kind: NoteSource, Text: "Ben measured it."})
	list := st.Notes(p.ID)
	if len(list) != 2 || list[0].Title != "Beats" || list[0].Text != "" || list[0].Size != len("* Vault was slow") {
		t.Fatalf("listed oldest first, without text: %+v", list)
	}
	got, err := st.Note(p.ID, beats.ID)
	if err != nil || got.Text != "* Vault was slow" {
		t.Fatalf("read: %+v %v", got, err)
	}
	if err := st.DeleteNote(p.ID, beats.ID); err != nil || len(st.Notes(p.ID)) != 1 {
		t.Fatalf("delete: %v", err)
	}
	for _, bad := range []Note{{Title: "", Text: "x"}, {Title: "x", Text: ""}, {Title: "x", Text: "y", Kind: "gossip"}} {
		if _, err := st.AddNote(p.ID, bad); err == nil {
			t.Fatalf("%+v must be refused", bad)
		}
	}
	if _, err := st.Note(p.ID, "note-../../piece"); err == nil {
		t.Fatal("ids are checked")
	}
}

// A review pasted in mechanically: each paragraph is one comment, kept in
// the reviewer's own words, pinned to the first quoted phrase in it the
// draft holds, or to the piece as a whole.
func TestAReviewIsSplitIntoCommentsPinnedToTheDraft(t *testing.T) {
	draft := "We used Hasicorp's Vault. It was slow. Raft did it."
	review := "Line 5\n- \"Hasicorp\" should be HashiCorp.\n\n- The p99 wasn't caused by \"Raft did it\"; it was round trips.\n\n- Omission: the write-only API is missing."
	got := ReviewFindings(draft, review)
	if len(got) != 3 {
		t.Fatalf("comments: %+v", got)
	}
	if got[0].Quote != "Hasicorp" || !strings.Contains(got[0].Problem, "should be HashiCorp") {
		t.Fatalf("first: %+v", got[0])
	}
	if got[1].Quote != "Raft did it" || got[2].Quote != "" {
		t.Fatalf("pinned: %+v", got)
	}
	if strings.Contains(got[0].Problem, "Line 5") {
		t.Fatalf("a bare heading is not a comment: %+v", got[0])
	}
}

// A comment under a "Line N" heading that quotes nothing the draft holds
// is pinned to the first sentence of that line of the draft.
func TestALineHeadingPinsItsComments(t *testing.T) {
	draft := "First paragraph here.\n\nVault ran Raft. It was slow.\n"
	review := "Line 3\n- Misstatement: Vault used Consul for storage.\n- \"Raft\" is the wrong culprit.\n\nAcross the draft\n- Omission: no write-only API."
	got := ReviewFindings(draft, review)
	if len(got) != 3 || got[0].Quote != "Vault ran Raft." || got[1].Quote != "Raft" || got[2].Quote != "" {
		t.Fatalf("pins: %+v", got)
	}
}
