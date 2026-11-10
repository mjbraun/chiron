package taps

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mjbraun/chiron/server/llm"
)

// A chain that answers each schema by name and keeps what it was asked.
type evenChain struct {
	asked   map[string]string
	replies map[string][]map[string]string
}

func (c *evenChain) Structured(role, system, user string, schema map[string]any, name string, out any) error {
	if c.asked == nil {
		c.asked = map[string]string{}
	}
	c.asked[name] = user
	key := "items"
	if name == "evened_beats" {
		key = "beats"
	}
	data, _ := json.Marshal(map[string]any{key: c.replies[name]})
	return json.Unmarshal(data, out)
}

func (evenChain) Status() llm.Status { return llm.Status{Connected: true} }

const (
	longOptions = "    options:\n      - text: The audience claim names the resource server, so a token meant for one service is refused by every other service that checks it.\n        correct: true\n        explain: Yes.\n      - text: The token expires.\n        misconception: M1\n        explain: No.\n      - text: The scope is wrong.\n        misconception: M2\n        explain: No.\n"
	evenOptions = "    options:\n      - text: The audience claim names the resource server, so another service refuses it.\n        correct: true\n        explain: Yes.\n      - text: The token expires an hour after issue, so a replay the next day is refused.\n        misconception: M1\n        explain: No.\n      - text: The scope names a resource the service does not serve, so it is refused.\n        misconception: M2\n        explain: No.\n"
)

func TestOversizedCorrectOptionsAreEvenedInItemsAndBeats(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "depths"), 0o755)
	questions := "pretest: []\n\ncheck:\n  - id: u1-q1\n    concept: c-a\n    kind: mcq\n    prompt: Why refused?\n" + longOptions + "    check: choice\n    difficulty: core\n\n  - id: u1-q2\n    concept: c-a\n    kind: mcq\n    prompt: Why accepted?\n" + evenOptions + "    check: choice\n    difficulty: core\n\n  - id: u1-q3\n    concept: c-a\n    kind: constructed\n    prompt: How many?\n    answer: '4'\n    check: numeric(0.01)\n"
	os.WriteFile(filepath.Join(dir, "questions.yaml"), []byte(questions), 0o644)
	beatOpts := func(block string) string {
		var out []string
		for _, l := range strings.Split(strings.TrimRight(block, "\n"), "\n") {
			out = append(out, strings.TrimPrefix(l, "    "))
		}
		return strings.Join(out, "\n") + "\n"
	}
	longBeat := "id: u1-b1\ntype: self-explain\nconcept: c-a\nprompt: |\n  Why is it refused?\n" + beatOpts(longOptions) + "check: choice\n"
	evenBeat := "id: u1-b2\ntype: predict\nconcept: c-a\nprompt: Why accepted?\n" + beatOpts(evenOptions) + "check: choice\n"
	canon := "---\nunit: u1\ntitle: T\n---\n\n## One\n\nProse.\n\n```beat\n" + longBeat + "```\n\nMore.\n\n```beat\n" + evenBeat + "```\n\n## Two\n\nEnd.\n"
	os.WriteFile(filepath.Join(dir, "canon.md"), []byte(canon), 0o644)
	os.WriteFile(filepath.Join(dir, "depths", "less.md"), []byte("## One\n\nShort.\n\n```beat\n"+longBeat+"```\n\n## Two\n\nEnd.\n"), 0o644)

	evenedItem := "- id: u1-q1\n  concept: c-a\n  kind: mcq\n  prompt: Why refused?\n" + strings.ReplaceAll(evenOptions, "\n    ", "\n  ")[2:] + "  check: choice\n  difficulty: core\n"
	evenedBeat := "id: u1-b1\ntype: self-explain\nconcept: c-a\nprompt: |\n  Why is it refused?\n" + beatOpts(evenOptions) + "check: choice\n"
	chain := &evenChain{replies: map[string][]map[string]string{
		"evened_items": {{"id": "u1-q1", "yaml": evenedItem}},
		"evened_beats": {{"id": "u1-b1", "yaml": evenedBeat}},
	}}
	ids, err := Even(chain, dir, 6)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "u1-q1,u1-b1" {
		t.Fatalf("evened %v", ids)
	}
	// Only the offenders go to the model, with the chapter for context.
	items := chain.asked["evened_items"]
	if !strings.Contains(items, "- id: u1-q1\n") || strings.Contains(items, "- id: u1-q2\n") || strings.Contains(items, "- id: u1-q3\n") {
		t.Fatalf("items prompt:\n%s", items)
	}
	if !strings.Contains(items, "## One\n\nProse.") || !strings.Contains(items, "same length") {
		t.Fatalf("items prompt lacks the chapter or the rule:\n%s", items)
	}
	_, beats, found := strings.Cut(chain.asked["evened_beats"], "BEATS TO EVEN")
	if !found || !strings.Contains(beats, "id: u1-b1\n") || strings.Contains(beats, "id: u1-b2\n") {
		t.Fatalf("beats prompt:\n%s", beats)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "questions.yaml"))
	want := strings.Replace(questions, longOptions, evenOptions, 1)
	if string(got) != want {
		t.Fatalf("questions.yaml:\n%s", got)
	}
	gotCanon, _ := os.ReadFile(filepath.Join(dir, "canon.md"))
	if string(gotCanon) != strings.Replace(canon, longBeat, evenedBeat, 1) {
		t.Fatalf("canon.md:\n%s", gotCanon)
	}
	less, _ := os.ReadFile(filepath.Join(dir, "depths", "less.md"))
	if !strings.Contains(string(less), "so another service refuses it.") || !strings.Contains(string(less), "Short.") {
		t.Fatalf("the depth's copy was not evened:\n%s", less)
	}
	// A second pass finds nothing to do and asks nothing.
	chain.asked = nil
	ids, err = Even(chain, dir, 6)
	if err != nil || len(ids) != 0 || len(chain.asked) != 0 {
		t.Fatalf("second pass: ids %v err %v asked %v", ids, err, chain.asked)
	}
}

// A rewrite that still gives the answer away, or that breaks the item, is
// skipped: the item stays as it was and the rest go through.
func TestAnUnevenRewriteIsSkipped(t *testing.T) {
	dir := t.TempDir()
	questions := "check:\n  - id: u1-q1\n    kind: mcq\n    prompt: Why?\n" + longOptions + "    check: choice\n\n  - id: u1-q2\n    kind: mcq\n    prompt: Why not?\n" + longOptions + "    check: choice\n"
	os.WriteFile(filepath.Join(dir, "questions.yaml"), []byte(questions), 0o644)
	os.WriteFile(filepath.Join(dir, "canon.md"), []byte("---\nunit: u1\n---\n\n## One\n\nProse.\n"), 0o644)
	stillLong := "- id: u1-q1\n  kind: mcq\n  prompt: Why?\n" + strings.ReplaceAll(longOptions, "\n    ", "\n  ")[2:] + "  check: choice\n"
	broken := "- id: u1-q2\n  kind: mcq\n  prompt: Why not?\n  options:\n    - text: Only one option.\n      correct: true\n      explain: Yes.\n  check: choice\n"
	chain := &evenChain{replies: map[string][]map[string]string{
		"evened_items": {{"id": "u1-q1", "yaml": stillLong}, {"id": "u1-q2", "yaml": broken}},
	}}
	ids, err := Even(chain, dir, 6)
	if err != nil || len(ids) != 0 {
		t.Fatalf("ids %v err %v", ids, err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "questions.yaml"))
	if string(got) != questions {
		t.Fatalf("the file changed:\n%s", got)
	}
}
