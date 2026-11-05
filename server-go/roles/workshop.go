package roles

import (
	"fmt"
	"strings"

	"github.com/mjbraun/chiron/server/llm"
	"github.com/mjbraun/chiron/server/writing"
)

// The writing side's two calls. A pass copyedits a draft for one
// mechanical problem and returns where it occurs and what is wrong,
// never wording. A comparison reads two passages it knows nothing about
// and says which reads better.

var passSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"findings": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"quote": map[string]any{"type": "string",
						"description": "the draft's exact words the problem is in, copied character for character; enough words to be unique in the draft, at most a sentence; empty for a problem with the piece as a whole"},
					"problem": map[string]any{"type": "string",
						"description": "what is wrong with those words in terms of this pass, and why; no replacement wording"},
					"fixes": map[string]any{
						"type":        "array",
						"description": "only for a mechanical slip in the quoted words themselves: a misspelling, a wrong name, capital or number, a word to cut. Each fix gives words of the quote as they are and as they should be, a few words at most; empty for anything else",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"from": map[string]any{"type": "string"},
								"to":   map[string]any{"type": "string"},
							},
							"required": []string{"from", "to"},
						},
					},
				},
				"required": []string{"quote", "problem"},
			},
		},
	},
	"required": []string{"findings"},
}

const passFrame = `

How to answer:
- Return every instance of this pass's problem in the draft, in the order they occur, and nothing outside this pass. No findings is a correct answer when there are none.
- Quote the draft exactly, character for character, so the writer's app can find the words.
- The problem says what is wrong and why. It never contains wording for the writer to use: no replacement, no rewritten sentence, no example of how it could read.
- The one exception is a mechanical slip in the quoted words themselves: a misspelling, a wrong name, capital or number, a word to cut. For those, give the fix in the fixes field, a few words at most. Never use a fix to rephrase.
- No praise, no summary, no verdict on the piece.`

// PassResult is a pass's findings, anchored in the draft, with the count
// of those whose words the draft does not hold.
type PassResult struct {
	Findings []writing.Finding
	Dropped  int
}

// RunPass runs one pass over draft behind the writer's global prompt.
// piecePrompt is the piece's own: its audience, what it must land.
//
// A pass that reads notes is given the piece's notes, sources and reviews
// (not its other drafts, which are not evidence), up to NotesBudget.
// PassContext is what a call knows beyond the draft: the piece's notes
// (sent only to a pass that reads them) and the writer's rulings on
// earlier findings.
type PassContext struct {
	Notes   []writing.Note
	Rulings []writing.Ruling
}

func RunPass(chain llm.Chain, set writing.Settings, pass writing.Pass, piecePrompt, draft string, ctx PassContext) (PassResult, error) {
	about := strings.TrimSpace(piecePrompt)
	if about == "" {
		about = "(none given)"
	}
	sources := ""
	if pass.Notes {
		sources = notesBlock(ctx.Notes)
	}
	user := fmt.Sprintf(`THE CURRENT PASS: %s
%s

ABOUT THIS PIECE, FROM THE WRITER:
%s
%s%s
THE DRAFT:
%s`, pass.Name, pass.Prompt, about, sources, rulingsBlock(ctx.Rulings), draft)
	var out struct {
		Findings []writing.RawFinding `json:"findings"`
	}
	if err := chain.Structured("editor", set.Global+passFrame, user, passSchema, "pass", &out); err != nil {
		return PassResult{}, err
	}
	// Wording quoted from the prompts or the sources is theirs, not the
	// model's.
	prompts := set.Global + "\n" + pass.Prompt + "\n" + piecePrompt + "\n" + sources
	for i := range out.Findings {
		f := &out.Findings[i]
		// A fix's words may be named in its problem; only the fixes that
		// pass the check count.
		allowed := prompts
		for _, x := range writing.CheckFixes(f.Quote, f.Fixes, "") {
			allowed += "\n" + x.To
		}
		f.Problem = writing.StrikeWording(f.Problem, draft, allowed)
	}
	found, dropped := writing.Anchor(draft, out.Findings)
	return PassResult{Findings: found, Dropped: dropped}, nil
}

// rulingsBlock tells a call what the writer has already said about
// earlier findings, so the same point is not raised again.
func rulingsBlock(rulings []writing.Ruling) string {
	if len(rulings) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nTHE WRITER HAS ALREADY ANSWERED THESE POINTS. Do not raise them, or anything they settle, again:\n")
	for _, r := range rulings {
		fmt.Fprintf(&b, "- On %q (%s): %s\n  The writer said: %s\n  Outcome: %s\n", r.Quote, r.Pass, clip(r.Problem, 600), clip(r.Said, 600), r.Verdict)
	}
	return b.String()
}

var reconsiderSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"verdict": map[string]any{"type": "string", "enum": []string{"stands", "withdrawn", "narrowed"},
			"description": "withdrawn when the writer's answer settles it; narrowed when only part of it still matters; stands otherwise"},
		"response": map[string]any{"type": "string",
			"description": "to the writer, in two or three sentences: why; if narrowed, what still matters. No wording for the draft"},
	},
	"required": []string{"verdict", "response"},
}

const reconsiderFrame = `

The writer has answered one of your findings. Reconsider it in light of what they said. They know their audience and what the piece is for: when their answer settles the point (it is deliberate, out of scope for this piece, or the general claim is what matters), withdraw it. When it still matters, say so plainly and briefly, and why. When only part of it still matters, narrow it to that part. No praise, and no wording for the draft.`

// Reconsider asks the editor to look again at a finding the writer has
// answered: the whole thread, the pass it came from, and the notes when
// that pass reads them. The reply carries a verdict.
func Reconsider(chain llm.Chain, set writing.Settings, pass writing.Pass, piecePrompt, draft string, f writing.Finding, ctx PassContext) (writing.Reply, error) {
	about := strings.TrimSpace(piecePrompt)
	if about == "" {
		about = "(none given)"
	}
	sources := ""
	if pass.Notes {
		sources = notesBlock(ctx.Notes)
	}
	var thread strings.Builder
	for _, t := range f.Thread {
		who := "The writer"
		if t.Who == writing.ReplyEditor {
			who = "You"
		}
		fmt.Fprintf(&thread, "%s: %s\n", who, t.Text)
	}
	quote := f.Quote
	if quote == "" {
		quote = "(the piece as a whole)"
	}
	user := fmt.Sprintf(`THE PASS THE FINDING CAME FROM: %s
%s

ABOUT THIS PIECE, FROM THE WRITER:
%s
%s
THE FINDING
On: %s
%s

THE EXCHANGE SINCE (oldest first):
%s
THE DRAFT AS IT STANDS:
%s`, pass.Name, pass.Prompt, about, sources, quote, f.Problem, thread.String(), draft)
	var out struct {
		Verdict  string `json:"verdict"`
		Response string `json:"response"`
	}
	if err := chain.Structured("editor", set.Global+reconsiderFrame, user, reconsiderSchema, "reconsider", &out); err != nil {
		return writing.Reply{}, err
	}
	switch out.Verdict {
	case writing.VerdictWithdrawn, writing.VerdictNarrowed:
	default:
		out.Verdict = writing.VerdictStands
	}
	text := writing.StrikeWording(strings.TrimSpace(out.Response), draft, set.Global+"\n"+pass.Prompt+"\n"+piecePrompt+"\n"+sources+"\n"+f.Problem+"\n"+thread.String())
	return writing.Reply{Who: writing.ReplyEditor, Text: text, Verdict: out.Verdict}, nil
}

// NotesBudget bounds the notes one pass is sent: a book's worth of
// research would crowd out the draft.
const NotesBudget = 400_000

func notesBlock(notes []writing.Note) string {
	var b strings.Builder
	left := NotesBudget
	cut := 0
	for _, n := range notes {
		if n.Kind == writing.NoteDraft || strings.TrimSpace(n.Text) == "" {
			continue
		}
		if left <= 0 {
			cut++
			continue
		}
		text := n.Text
		if len(text) > left {
			text = text[:left] + "\n[cut here: past the budget for notes]"
			cut++
		}
		left -= len(text)
		fmt.Fprintf(&b, "\n--- %s (%s) ---\n%s\n", n.Title, n.Kind, text)
	}
	if b.Len() == 0 {
		return ""
	}
	head := "\nTHE WRITER'S NOTES AND SOURCES:\n"
	if cut > 0 {
		head = fmt.Sprintf("\nTHE WRITER'S NOTES AND SOURCES (%d cut or left out for length):\n", cut)
	}
	return head + b.String()
}

var compareSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"better": map[string]any{"type": "string", "enum": []string{"first", "second", "neither"},
			"description": "which passage reads better, or neither when there is nothing between them"},
		"why": map[string]any{"type": "string",
			"description": "the reason, in two or three sentences, about the passages as they stand; no new wording"},
	},
	"required": []string{"better", "why"},
}

const compareSystem = `Two passages of prose are below, each meant to say the same thing in the same place in a piece. Say which reads better: clearer, with its actors as subjects, its known information first and its new information last. Judge only what is on the page. If there is nothing to choose between them, say neither. Give the reason plainly and briefly, and do not offer wording of your own.`

// Verdict is a blind comparison's answer: "a", "b" or "neither", and why.
type Verdict struct {
	Better string `json:"better"`
	Why    string `json:"why"`
}

// Compare asks a fresh call which of two passages reads better, telling
// it nothing of where they came from. flip shows b first; the caller
// picks it at random so position cannot decide. about is the piece's own
// prompt, the audience both passages are for.
func Compare(chain llm.Chain, about, a, b string, flip bool) (Verdict, error) {
	first, second := a, b
	if flip {
		first, second = b, a
	}
	var user strings.Builder
	if t := strings.TrimSpace(about); t != "" {
		fmt.Fprintf(&user, "THE PIECE IS FOR:\n%s\n\n", t)
	}
	fmt.Fprintf(&user, "FIRST PASSAGE:\n%s\n\nSECOND PASSAGE:\n%s", first, second)
	var out Verdict
	if err := chain.Structured("grader", compareSystem, user.String(), compareSchema, "comparison", &out); err != nil {
		return Verdict{}, err
	}
	out.Why = writing.StrikeWording(out.Why, a+"\n"+b, about)
	pick := map[string]string{"first": "a", "second": "b"}
	if flip {
		pick = map[string]string{"first": "b", "second": "a"}
	}
	if p, ok := pick[out.Better]; ok {
		out.Better = p
	} else {
		out.Better = "neither"
	}
	return out, nil
}

var pinSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"pins": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"comment": map[string]any{"type": "integer", "description": "the comment's number"},
					"quote": map[string]any{"type": "string",
						"description": "the draft's exact words the comment is about, copied character for character, at most a sentence; empty when it is about the piece as a whole"},
					"fixes": map[string]any{
						"type":        "array",
						"description": "only when the comment itself says what some of the quoted words should be (a spelling, a name, a number): those words as they are and as the comment says they should be, copied from the comment; empty otherwise",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"from": map[string]any{"type": "string"},
								"to":   map[string]any{"type": "string"},
							},
							"required": []string{"from", "to"},
						},
					},
				},
				"required": []string{"comment", "quote"},
			},
		},
	},
	"required": []string{"pins"},
}

const pinSystem = `A reviewer's comments on a draft are below, numbered. For each comment, find the words in the draft it is about: the shortest passage, at most a sentence, that the comment addresses, copied exactly from the draft. A comment about the piece as a whole, or about something missing from it, gets an empty quote. When the comment itself says what some of those words should be (a spelling, a name, a number), give that as a fix, in the comment's own words. Do not judge, summarise or reword the comments, and never invent a fix the comment does not state; only point at the draft.`

// PinReview turns a review into findings: the review is split into its
// comments mechanically, each kept in the reviewer's words, and the model
// only says where in the draft each one points. A pin the draft does not
// hold falls back to the mechanical one.
func PinReview(chain llm.Chain, draft, review string) ([]writing.Finding, error) {
	comments := writing.ReviewComments(review)
	if len(comments) == 0 {
		return nil, llm.Errorf("the review has no comments")
	}
	var list strings.Builder
	for i, c := range comments {
		fmt.Fprintf(&list, "%d. %s\n", i+1, c.Text)
		if c.Line > 0 {
			fmt.Fprintf(&list, "   (the reviewer's heading: line %d of the draft)\n", c.Line)
		}
	}
	user := fmt.Sprintf("THE DRAFT:\n%s\n\nTHE COMMENTS:\n%s", draft, list.String())
	var out struct {
		Pins []struct {
			Comment int           `json:"comment"`
			Quote   string        `json:"quote"`
			Fixes   []writing.Fix `json:"fixes"`
		} `json:"pins"`
	}
	if err := chain.Structured("editor", pinSystem, user, pinSchema, "pins", &out); err != nil {
		return nil, err
	}
	pins := map[int]writing.Pin{}
	for _, p := range out.Pins {
		pins[p.Comment] = writing.Pin{Quote: p.Quote, Fixes: p.Fixes}
	}
	return writing.PinComments(draft, comments, pins), nil
}

// ResearchSources are where a fact-check may look: the internal sources
// fly-search treats as low-hostility and the writer allows on the sprite.
var ResearchSources = []string{"slack", "slab", "discourse"}

// A ResearchQuery is one search a fact-check runs, and the claim of the
// draft it checks.
type ResearchQuery struct {
	Query  string `json:"query"`
	Source string `json:"source"`
	Claim  string `json:"claim"`
}

var researchSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"queries": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":  map[string]any{"type": "string", "description": "a few distinctive keywords, the way you would search Slack or a wiki; names of systems, not sentences"},
					"source": map[string]any{"type": "string", "enum": ResearchSources, "description": "slack for discussion and decisions, slab for internal docs and runbooks, discourse for announcements and incident reports"},
					"claim":  map[string]any{"type": "string", "description": "the draft's words the search checks, copied exactly"},
				},
				"required": []string{"query", "source", "claim"},
			},
		},
	},
	"required": []string{"queries"},
}

const researchSystem = `You are preparing to fact-check a draft about Fly.io against Fly's own internal record: its Slack, its Slab wiki and its Discourse forum. Read the draft and pick the factual claims most worth checking: numbers, dates, names, how a system works, why a decision was made. For each, give one search that would find the evidence. At most twelve searches, the most important first. Do not judge the claims yet and do not write anything for the draft.`

// ResearchQueries proposes the searches a fact-check runs. The model sees
// the draft and the piece's prompt and nothing internal.
func ResearchQueries(chain llm.Chain, piecePrompt, draft string) ([]ResearchQuery, error) {
	about := strings.TrimSpace(piecePrompt)
	if about == "" {
		about = "(none given)"
	}
	user := fmt.Sprintf("ABOUT THIS PIECE, FROM THE WRITER:\n%s\n\nTHE DRAFT:\n%s", about, draft)
	var out struct {
		Queries []ResearchQuery `json:"queries"`
	}
	if err := chain.Structured("planner", researchSystem, user, researchSchema, "research", &out); err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, s := range ResearchSources {
		allowed[s] = true
	}
	var keep []ResearchQuery
	for _, q := range out.Queries {
		q.Query = strings.TrimSpace(q.Query)
		if q.Query != "" && allowed[q.Source] && len(keep) < 12 {
			keep = append(keep, q)
		}
	}
	return keep, nil
}
