package writing

import (
	"strings"
	"testing"
)

// A finding is anchored by the words it quotes. A quote the draft holds
// twice takes the next occurrence each time it is used; one reflowed or
// with straightened quotes is matched to the draft's own characters; one
// that is not in the draft is dropped.
func TestFindingsAreAnchoredInTheDraft(t *testing.T) {
	draft := "It is really fast.  It is really\nsmall. He said “no.”"
	raw := []RawFinding{
		{Quote: "really", Problem: "filler"},
		{Quote: "really", Problem: "filler again"},
		{Quote: "really small", Problem: "reflowed"},
		{Quote: `He said "no."`, Problem: "straight quotes"},
		{Quote: "not in the draft", Problem: "invented"},
		{Quote: "", Problem: "about the whole piece"},
	}
	got, dropped := Anchor(draft, raw)
	if dropped != 1 {
		t.Fatalf("dropped %d, want 1", dropped)
	}
	want := []struct {
		quote string
		occ   int
	}{
		{"really", 0},
		{"really", 1},
		{"really\nsmall", 0},
		{"He said “no.”", 0},
		{"", 0},
	}
	if len(got) != len(want) {
		t.Fatalf("findings: %+v", got)
	}
	for i, w := range want {
		if got[i].Quote != w.quote || got[i].Occurrence != w.occ {
			t.Fatalf("finding %d: %+v, want %q at %d", i, got[i], w.quote, w.occ)
		}
		if got[i].ID == "" {
			t.Fatalf("finding %d has no id", i)
		}
	}
}

// Rule 1: wording the model offers is never shown. A quoted phrase in a
// problem that is neither in the draft nor in the prompts is struck.
func TestWordingTheModelOffersIsStruck(t *testing.T) {
	draft := "The decision was made by the team to ship."
	prompts := `Flag empty verbs like "make a decision".`
	problem := `The actor "the team" hides behind "was made"; try "The team decided to ship". Compare "make a decision".`
	got := StrikeWording(problem, draft, prompts)
	if strings.Contains(got, "decided") {
		t.Fatalf("offered wording survived: %s", got)
	}
	for _, keep := range []string{`"the team"`, `"was made"`, `"make a decision"`} {
		if !strings.Contains(got, keep) {
			t.Fatalf("%s is the draft's or the prompt's own and stays: %s", keep, got)
		}
	}
	if !strings.Contains(got, Struck) {
		t.Fatalf("the strike is marked: %s", got)
	}
	curly := StrikeWording("Say “we shipped it” instead.", draft, "")
	if strings.Contains(curly, "we shipped it") {
		t.Fatalf("curly quotes are quotes too: %s", curly)
	}
}

// Drive mode's stand-in for a model: filler words, found mechanically.
func TestTheStubFindsFillerWords(t *testing.T) {
	got := StubFindings("Really, it is very fast. It is actually very small.")
	var quotes []string
	for _, f := range got {
		quotes = append(quotes, f.Quote)
	}
	if strings.Join(quotes, ",") != "Really,very,actually,very" {
		t.Fatalf("stub: %+v", got)
	}
	if got[3].Occurrence != 1 || !strings.Contains(got[0].Problem, "[stub]") {
		t.Fatalf("the second very is the second occurrence, and the stub names itself: %+v", got)
	}
}
