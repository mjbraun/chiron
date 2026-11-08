package writing

import (
	"strings"
	"testing"
)

// With nothing saved the writer gets the defaults: the global prompt and
// the pass library. What they save comes back, and a pass without an id
// gets one from its name.
func TestSettingsDefaultAndSave(t *testing.T) {
	dir := t.TempDir()
	s := LoadSettings(dir)
	if !strings.Contains(s.Global, "No encouragement") || len(s.Passes) != len(DefaultPasses) {
		t.Fatalf("defaults: %d passes, global %q", len(s.Passes), s.Global)
	}
	if s.Pass("sanding") == nil || s.Pass("questions") == nil || s.Pass("reorder") == nil {
		t.Fatal("the library holds sanding, the reader's questions and reordering")
	}
	s.Global = "Only corrections."
	s.Passes = append(s.Passes[:1], Pass{Name: "My own check", Prompt: "Flag every adverb."})
	if err := SaveSettings(dir, s); err != nil {
		t.Fatal(err)
	}
	back := LoadSettings(dir)
	if back.Global != "Only corrections." || len(back.Passes) != 2 || back.Passes[1].ID != "my-own-check" {
		t.Fatalf("saved: %+v", back)
	}
}

func TestSettingsRejectAnEmptyOrDuplicatePass(t *testing.T) {
	dir := t.TempDir()
	for _, passes := range [][]Pass{
		{{ID: "a", Name: "A", Prompt: ""}},
		{{ID: "a", Name: "", Prompt: "x"}},
		{{ID: "a", Name: "A", Prompt: "x"}, {ID: "a", Name: "B", Prompt: "y"}},
	} {
		if err := SaveSettings(dir, Settings{Global: "g", Passes: passes}); err == nil {
			t.Fatalf("%+v must be refused", passes)
		}
	}
}

// Every default pass checks something mechanical and says what to leave
// alone; none asks for wording.
func TestTheDefaultPassesAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range DefaultPasses {
		if p.ID == "" || p.Name == "" || len(p.Prompt) < 60 || seen[p.ID] {
			t.Fatalf("pass %+v", p)
		}
		seen[p.ID] = true
		if strings.Contains(strings.ToLower(p.Prompt), "rewrite") {
			t.Fatalf("pass %s asks for a rewrite", p.ID)
		}
	}
}

// Every default pass shows how it is applied: a before and an after on
// text that is not the writer's.
func TestEveryDefaultPassHasAWorkedExample(t *testing.T) {
	for _, p := range DefaultPasses {
		if !strings.Contains(p.Example, "Before:") || !strings.Contains(p.Example, "After:") {
			t.Fatalf("pass %s has no worked example: %q", p.ID, p.Example)
		}
	}
}

// A library the writer saved before passes had examples gets the
// default's example for a default pass it kept, and keeps its own edits.
func TestASavedLibraryGainsTheDefaultExamples(t *testing.T) {
	dir := t.TempDir()
	saved := Settings{Global: "Mine.", Passes: []Pass{
		{ID: "characters", Name: "Characters", Prompt: "My own wording."},
		{ID: "mine", Name: "Mine", Prompt: "Flag adverbs."},
		{ID: "hedges", Name: "Hedges", Prompt: "p", Example: "Before: x After: y"},
	}}
	if err := SaveSettings(dir, saved); err != nil {
		t.Fatal(err)
	}
	got := LoadSettings(dir)
	if got.Passes[0].Prompt != "My own wording." || got.Pass("characters").Example == "" {
		t.Fatalf("characters: %+v", got.Passes[0])
	}
	if got.Pass("mine").Example != "" {
		t.Fatalf("a pass of the writer's own has no default to take: %+v", got.Pass("mine"))
	}
	if got.Pass("hedges").Example != "Before: x After: y" {
		t.Fatalf("the writer's own example stays: %+v", got.Pass("hedges"))
	}
}
