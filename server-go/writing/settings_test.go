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
