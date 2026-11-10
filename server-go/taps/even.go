package taps

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mjbraun/chiron/server/checkers"
	"github.com/mjbraun/chiron/server/llm"
	"gopkg.in/yaml.v3"
)

// The reader noticed that the one long option was always the right one,
// and the corpora bear it out: in the hand-written books and the
// generated ones alike the correct option of a self-explain beat was the
// longest every single time, and of the check items four times in five.
// Authors give the right answer every qualification and leave the wrong
// ones bare. Even asks the model to redress only the choices that tell.

const evenSystem = `You are the author of an adaptive textbook, revising multiple choice options so that nothing about their size says which one is right. You follow the authoring contract exactly and return YAML that parses.`

const evenRule = `Every option of a choice must be about the same length as the others, within a few words: a reader who notices that the long answer is always the right one stops reading the options. Give the distractors the same precision the correct option has (the named condition, the clause that says why, the number), or trim the correct option to the distractors' level, whichever keeps the item honest. A distractor stays the answer a reader holding its misconception would give; the correct option stays correct. Keep every id, every field, every explain and every misconception key as they are, and keep the number of options. Never write an option that refers to another option's position.`

const evenItemInstructions = `Rewrite the options of each item below so that no option stands out by its size. ` + evenRule + `

In YAML, put LaTeX and anything with a backslash in a single-quoted string or a block scalar (|), never in double quotes.

Return each item as one YAML list item starting with "- id: <id>" at zero indent with two-space fields, exactly as it was given apart from the options, and nothing else in that string.`

const evenBeatInstructions = `Rewrite the options of each beat below so that no option stands out by its size. ` + evenRule + `

In YAML, put LaTeX and anything with a backslash in a single-quoted string or a block scalar (|), never in double quotes.

Return each beat as the YAML body that goes inside its fence (no fence markers), starting with "id: <id>", exactly as it was given apart from the options.`

// choiceOptions is what a size check needs of an item or a beat.
type choiceOptions struct {
	ID      string            `yaml:"id"`
	Options []checkers.Option `yaml:"options"`
}

// tells reports whether these options give the answer away by size.
func tells(opts []checkers.Option) bool {
	if len(opts) < 2 {
		return false
	}
	_, _, tell := checkers.SizeTell(opts)
	return tell
}

// Even rewrites the choices of the unit at dir whose correct option gives
// itself away by its size: the items of questions.yaml, then the beats of
// canon.md and of every depth variant that carries them. It returns the
// ids rewritten, items first. A rewrite that still tells, or that breaks
// the item, is skipped and the item left as it was.
func Even(chain llm.Chain, dir string, batch int) ([]string, error) {
	if batch <= 0 {
		batch = 6
	}
	canon, _ := os.ReadFile(filepath.Join(dir, "canon.md"))
	items, err := evenItems(chain, dir, string(canon), batch)
	if err != nil {
		return nil, err
	}
	beats, err := evenBeats(chain, dir, string(canon), batch)
	if err != nil {
		return items, err
	}
	return append(items, beats...), nil
}

func evenItems(chain llm.Chain, dir, canon string, batch int) ([]string, error) {
	qpath := filepath.Join(dir, "questions.yaml")
	raw, err := os.ReadFile(qpath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	text := string(raw)
	var offending []Item
	before := map[string]int{}
	for _, it := range items(text) {
		var list []choiceOptions
		if yaml.Unmarshal([]byte(it.YAML), &list) != nil || len(list) != 1 {
			continue
		}
		if tells(list[0].Options) {
			offending = append(offending, it)
			before[it.ID] = len(list[0].Options)
		}
	}
	if len(offending) == 0 {
		return nil, nil
	}
	context := "THE UNIT'S canon.md, for what each item is about:\n" + canon
	replacements := map[string]string{}
	for i := 0; i < len(offending); i += batch {
		end := min(i+batch, len(offending))
		var blocks []string
		for _, it := range offending[i:end] {
			blocks = append(blocks, it.YAML)
		}
		user := context + "\n\n" + evenItemInstructions + "\n\nITEMS TO EVEN:\n\n" + strings.Join(blocks, "\n")
		var out struct {
			Items []struct {
				ID   string `json:"id"`
				YAML string `json:"yaml"`
			} `json:"items"`
		}
		if err := chain.Structured("author", evenSystem, user, schema(), "evened_items", &out); err != nil {
			return nil, err
		}
		for _, r := range out.Items {
			r.YAML = withChoiceCheck(r.YAML)
			if err := validateEvenItem(r.ID, r.YAML, before[r.ID]); err != nil {
				fmt.Fprintf(os.Stderr, "%s: skipped: %v\n", filepath.Base(dir), err)
				continue
			}
			replacements[r.ID] = strings.TrimRight(r.YAML, "\n") + "\n"
		}
	}
	if len(replacements) == 0 {
		return nil, nil
	}
	spliced, err := Splice(text, replacements)
	if err != nil {
		return nil, err
	}
	var whole map[string]any
	if err := yaml.Unmarshal([]byte(spliced), &whole); err != nil {
		return nil, fmt.Errorf("the evened file does not parse: %w", err)
	}
	if err := os.WriteFile(qpath, []byte(spliced), 0o644); err != nil {
		return nil, err
	}
	var ids []string
	for _, it := range offending {
		if _, ok := replacements[it.ID]; ok {
			ids = append(ids, it.ID)
		}
	}
	return ids, nil
}

// validateEvenItem: the block is still a sound tap-answered item with the
// same number of options, and its size no longer tells.
func validateEvenItem(id, block string, options int) error {
	if err := validate(id, block); err != nil {
		return err
	}
	var list []choiceOptions
	if err := yaml.Unmarshal([]byte(block), &list); err != nil || len(list) != 1 {
		return fmt.Errorf("%s: evened item does not parse as one item", id)
	}
	return evenEnough(id, list[0].Options, options)
}

func evenEnough(id string, opts []checkers.Option, options int) error {
	if options > 0 && len(opts) != options {
		return fmt.Errorf("%s: evened with %d options, had %d", id, len(opts), options)
	}
	if correct, nearest, tell := checkers.SizeTell(opts); tell {
		return fmt.Errorf("%s: still tells by size (correct %d words, nearest distractor %d)", id, correct, nearest)
	}
	return nil
}

func evenBeats(chain llm.Chain, dir, canon string, batch int) ([]string, error) {
	if canon == "" {
		return nil, nil
	}
	offending := map[string]string{}
	before := map[string]int{}
	var ids []string
	for _, m := range beatFence.FindAllStringSubmatch(canon, -1) {
		var b choiceOptions
		if yaml.Unmarshal([]byte(m[1]), &b) != nil || b.ID == "" || !tells(b.Options) {
			continue
		}
		if _, seen := offending[b.ID]; seen {
			continue
		}
		offending[b.ID] = m[1]
		before[b.ID] = len(b.Options)
		ids = append(ids, b.ID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	context := "THE CHAPTER (canon.md), for the argument each beat sits in:\n" + canon
	bodies := map[string]string{}
	for i := 0; i < len(ids); i += batch {
		end := min(i+batch, len(ids))
		var blocks []string
		for _, id := range ids[i:end] {
			blocks = append(blocks, offending[id])
		}
		user := context + "\n\n" + evenBeatInstructions + "\n\nBEATS TO EVEN:\n\n" + strings.Join(blocks, "\n---\n")
		var out struct {
			Beats []struct {
				ID   string `json:"id"`
				YAML string `json:"yaml"`
			} `json:"beats"`
		}
		if err := chain.Structured("author", evenSystem, user, beatSchema(), "evened_beats", &out); err != nil {
			return nil, err
		}
		for _, r := range out.Beats {
			if err := validateEvenBeat(r.ID, r.YAML, before[r.ID]); err != nil {
				fmt.Fprintf(os.Stderr, "%s: skipped: %v\n", filepath.Base(dir), err)
				continue
			}
			bodies[r.ID] = strings.TrimRight(r.YAML, "\n") + "\n"
		}
	}
	if len(bodies) == 0 {
		return nil, nil
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "depths", "*.md"))
	paths = append([]string{filepath.Join(dir, "canon.md")}, paths...)
	for _, path := range paths {
		text, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if spliced := spliceBeats(string(text), bodies); spliced != string(text) {
			if err := os.WriteFile(path, []byte(spliced), 0o644); err != nil {
				return nil, err
			}
		}
	}
	var done []string
	for _, id := range ids {
		if _, ok := bodies[id]; ok {
			done = append(done, id)
		}
	}
	sort.Strings(done)
	return done, nil
}

func validateEvenBeat(id, body string, options int) error {
	if err := validateBeat(id, body); err != nil {
		return err
	}
	var b choiceOptions
	if err := yaml.Unmarshal([]byte(body), &b); err != nil {
		return fmt.Errorf("%s: evened beat does not parse: %w", id, err)
	}
	return evenEnough(id, b.Options, options)
}
