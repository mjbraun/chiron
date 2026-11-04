package roles

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mjbraun/chiron/server/llm"
	"github.com/mjbraun/chiron/server/writing"
)

type workshopChain struct {
	reply        map[string]any
	system, user string
	schema       map[string]any
}

func (c *workshopChain) Structured(role, system, user string, schema map[string]any, name string, out any) error {
	c.system, c.user, c.schema = system, user, schema
	data, _ := json.Marshal(c.reply)
	return json.Unmarshal(data, out)
}
func (workshopChain) Status() llm.Status { return llm.Status{Connected: true} }

// A pass runs behind the writer's global prompt, with the piece's own
// prompt, the pass and the draft. Its answer has room for a quote and a
// problem and nothing else, and wording it offers is struck.
func TestAPassSeesItsPromptsAndCannotOfferWording(t *testing.T) {
	draft := "It is really fast. The decision was made to ship."
	c := &workshopChain{reply: map[string]any{"findings": []map[string]any{
		{"quote": "really", "problem": "filler"},
		{"quote": "The decision was made", "problem": `hides the actor; say "We decided" instead`},
		{"quote": "nowhere in the draft", "problem": "invented"},
	}}}
	set := writing.Settings{Global: "GLOBAL RULES", Passes: []writing.Pass{{ID: "p", Name: "Sanding", Prompt: "PASS RULES"}}}
	got, err := RunPass(c, set, set.Passes[0], "PIECE PROMPT: engineers", draft)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.system, "GLOBAL RULES") {
		t.Fatalf("the global prompt is the system prompt: %s", c.system)
	}
	for _, want := range []string{"PASS RULES", "Sanding", "PIECE PROMPT: engineers", draft} {
		if !strings.Contains(c.user, want) {
			t.Fatalf("the call is missing %q:\n%s", want, c.user)
		}
	}
	item := c.schema["properties"].(map[string]any)["findings"].(map[string]any)["items"].(map[string]any)
	props := item["properties"].(map[string]any)
	if len(props) != 2 || props["quote"] == nil || props["problem"] == nil {
		t.Fatalf("a finding is a quote and a problem, nothing else: %v", props)
	}
	if len(got.Findings) != 2 || got.Dropped != 1 {
		t.Fatalf("findings %+v dropped %d", got.Findings, got.Dropped)
	}
	if strings.Contains(got.Findings[1].Problem, "We decided") || !strings.Contains(got.Findings[1].Problem, writing.Struck) {
		t.Fatalf("offered wording reached the writer: %s", got.Findings[1].Problem)
	}
}

// A blind comparison is a fresh call that knows nothing of the editing:
// no global prompt, no word of which passage is the rewrite, the two in
// the order given, and the verdict mapped back to them.
func TestABlindComparisonKnowsNothingOfTheRewrite(t *testing.T) {
	c := &workshopChain{reply: map[string]any{"better": "second", "why": "the actor is the subject"}}
	v, err := Compare(c, "For engineers.", "Alpha passage.", "Beta passage.", true)
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(c.system + c.user)
	for _, banned := range []string{"rewrite", "rewritten", "original", "revision", "edit"} {
		if strings.Contains(lower, banned) {
			t.Fatalf("the comparison gives away the history with %q:\n%s\n%s", banned, c.system, c.user)
		}
	}
	// Flipped: the rewrite went first, so "second" is the original.
	if strings.Index(c.user, "Beta passage.") > strings.Index(c.user, "Alpha passage.") {
		t.Fatalf("flipped puts b first:\n%s", c.user)
	}
	if v.Better != "a" || v.Why != "the actor is the subject" {
		t.Fatalf("verdict %+v: second of the flipped pair is a", v)
	}
	c.reply = map[string]any{"better": "neither", "why": "same"}
	v, _ = Compare(c, "", "x", "y", false)
	if v.Better != "neither" {
		t.Fatalf("neither stays neither: %+v", v)
	}
}
