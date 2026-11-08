package writing

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// A Pass is one mechanical check the model runs over a draft.
type Pass struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	// Notes: the pass reads the piece's notes, sources and reviews beside
	// the draft (never its other drafts), to check the draft against them.
	Notes bool `json:"notes,omitempty"`
	// Example shows how the pass is applied: a before and an after, on
	// text that is not the writer's. It is shown with the findings, never
	// sent to the model.
	Example string `json:"example,omitempty"`
}

// Settings are the writer's: the prompt every pass runs behind, and the
// library of passes.
type Settings struct {
	Global string `json:"global"`
	Passes []Pass `json:"passes"`
}

func (s Settings) Pass(id string) *Pass {
	for i := range s.Passes {
		if s.Passes[i].ID == id {
			return &s.Passes[i]
		}
	}
	return nil
}

func settingsPath(dir string) string { return filepath.Join(dir, "settings.json") }

// LoadSettings is what the writer saved under dir, or the defaults.
func LoadSettings(dir string) Settings {
	var s Settings
	if err := readJSON(settingsPath(dir), &s); err != nil || len(s.Passes) == 0 {
		return Settings{Global: DefaultGlobal, Passes: append([]Pass(nil), DefaultPasses...)}
	}
	// A default pass the writer kept, saved before passes had examples,
	// takes the default's example; the writer's own edits stay.
	for i := range s.Passes {
		if s.Passes[i].Example == "" {
			s.Passes[i].Example = defaultExamples[s.Passes[i].ID]
		}
	}
	return s
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(name string) string {
	return strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// SaveSettings keeps the writer's settings. Every pass needs a name and a
// prompt; one without an id gets one from its name.
func SaveSettings(dir string, s Settings) error {
	if strings.TrimSpace(s.Global) == "" {
		return errors.New("the global prompt is empty")
	}
	if len(s.Passes) == 0 {
		return errors.New("the library needs at least one pass")
	}
	seen := map[string]bool{}
	for i := range s.Passes {
		p := &s.Passes[i]
		p.Name, p.Prompt = strings.TrimSpace(p.Name), strings.TrimSpace(p.Prompt)
		if p.Name == "" || p.Prompt == "" {
			return fmt.Errorf("pass %d needs a name and a prompt", i+1)
		}
		if p.ID == "" {
			p.ID = slug(p.Name)
		}
		if p.ID == "" || seen[p.ID] {
			return fmt.Errorf("pass %q: its id %q is empty or used twice", p.Name, p.ID)
		}
		seen[p.ID] = true
	}
	return writeJSON(settingsPath(dir), s)
}

// DefaultGlobal is the prompt every pass runs behind.
const DefaultGlobal = `Workshop this piece with me. No encouragement: only corrections are useful to me, and praise makes me keep what I should cut.

Do not write copy. Any words you supply are unusable to me. Describe what is wrong and why, in terms of the current pass; never offer replacement wording, a rewritten sentence, or an example of how it could read. The one exception is a mechanical slip (a misspelling, a wrong name, capital or number, a word to cut), which you may give as a fix of a few words.

Assume I know my audience very well. Do not second-guess tone or register that looks deliberate.

We work in passes. Stay strictly inside the current pass; a problem that belongs to another pass is not yours to raise.

Note typos briefly, but do not spin them into structural critique. Assume I meant to write it correctly and move on.`

// DefaultPasses is the library a writer starts with: mechanical checks
// after Joseph Williams' Style, and two from the workshop itself.
var DefaultPasses = []Pass{
	{ID: "questions", Name: "Reader's questions", Prompt: `List the questions a careful reader would ask that the piece does not yet answer, or answers too late: "why not X", "why this and not that", "what happens when". Quote the passage where each question arises, or nothing if it is about the piece as a whole. Do not judge whether the piece should answer them; list them.`},
	{ID: "accuracy", Name: "Accuracy", Notes: true, Prompt: `Check the draft for accuracy only, against the notes and sources given with it. Flag errors, omissions and misstatements of fact: a claim the sources contradict, a claim they do not support, a name or number wrong, and something the sources say that the piece leaves out where it matters. For each, say which note or source and what it says. Leave grammar, typos and style alone. Where the sources are silent, say so rather than guess.`},
	{ID: "sanding", Name: "Sanding", Prompt: `Flag filler words that add nothing: "actually", "unfortunately", "really", "very", "basically", "just", "quite", "simply" and their kind. Leave a word that changes the meaning, such as "just" meaning "only a moment ago".`},
	{ID: "real-actors", Name: "Real actors", Prompt: `Flag sentences where whoever actually acts is not the grammatical subject: the doer is hidden in a prepositional phrase, a possessive, or left out. Name the real actor. Leave sentences where the subject is the actor.`},
	{ID: "nominalizations", Name: "Verbs from nouns", Prompt: `Flag nominalizations that hide a verb: nouns made from verbs or adjectives (-tion, -ment, -ance, -ity, -ness, -al) where the action would read better as a verb. Leave nominalizations that name a stable concept the reader knows, or that refer back to the previous sentence.`},
	{ID: "empty-verbs", Name: "Empty verbs", Prompt: `Flag empty verbs that carry a noun doing the real work: "make a decision", "conduct a review", "have an effect", "perform an analysis", "give consideration to". Name the action buried in the noun.`},
	{ID: "characters", Name: "Characters as subjects", Prompt: `Flag sentences that open on an abstraction instead of a character: "the fact that", "the issue of", "the question of", "the possibility of", an abstract noun as subject where a person, system or thing the reader can see is doing something.`},
	{ID: "subject-verb", Name: "Subject-verb gap", Prompt: `Flag long interruptions between a subject and its verb: clauses or phrases wedged between them that make the reader hold the subject in mind. Roughly, more than six or seven words between them is worth flagging.`},
	{ID: "verb-object", Name: "Verb-object gap", Prompt: `Flag material wedged between a verb and its object or complement, where a phrase or clause interrupts the action before the reader learns what it acts on.`},
	{ID: "familiar-openings", Name: "Familiar openings", Prompt: `Flag sentences whose first six or seven words are new information. A sentence should open on something the reader already knows or has just been told, and move to the new. Leave the first sentence of the piece.`},
	{ID: "stress", Name: "Stress position", Prompt: `Flag sentences whose newest or most important information is not at the end. The end of a sentence is where the reader puts the stress; flag sentences that end on something the reader already knows or on minor detail.`},
	{ID: "topic-flow", Name: "Topic flow", Prompt: `Read only the openings of the sentences, paragraph by paragraph. Flag where the openings stop tracking a consistent set of characters or ideas: a sentence whose subject jumps to something the paragraph is not about.`},
	{ID: "stress-flow", Name: "Stress flow", Prompt: `Read only the endings of the sentences. Flag sentences that end weakly: on a hedge, a date, a citation, a qualifier, "in some cases", "as well", or a prepositional phrase that trails off.`},
	{ID: "topic-sentences", Name: "Topic sentences", Prompt: `Flag paragraphs whose real topic is not near their start: the point the paragraph makes arrives in its last sentence, or never arrives. Quote the opening of the paragraph and name where its point actually is.`},
	{ID: "consistent-subjects", Name: "Consistent subjects", Prompt: `Flag pointless synonym-switching: the same referent called by different names in nearby sentences ("the server", "the daemon", "the process") so that the reader wonders whether they are different things.`},
	{ID: "passive", Name: "Passive voice", Prompt: `Flag passive constructions. Leave a passive that keeps the flow from known to new, or where the actor is unknown or does not matter. For each one flagged, say why the active would serve better here.`},
	{ID: "responsibility", Name: "Name responsibility", Prompt: `Flag agentless passives and phrasings that hide who is responsible: "mistakes were made", "it was decided", "the data was lost". Ask who did it.`},
	{ID: "metadiscourse", Name: "Metadiscourse", Prompt: `Flag writing about the writing: "it is important to note that", "as discussed above", "in this section I will", "it should be mentioned", "to put it another way". Leave signposts a long piece genuinely needs.`},
	{ID: "throat-clearing", Name: "Throat-clearing", Prompt: `Flag opening sentences, of the piece or of a section or paragraph, that only announce the subject or warm up before the real first point. Quote the sentence and name where the real start is.`},
	{ID: "redundant", Name: "Redundant modifiers", Prompt: `Flag modifiers the word already implies: "future plans", "completely eliminate", "final outcome", "past history", "end result", "each and every", "true facts".`},
	{ID: "vague-nouns", Name: "Vague nouns", Prompt: `Flag vague nouns standing where a specific one belongs: "situation", "issue", "aspect", "factor", "framework", "approach", "area", "thing". Ask what specifically is meant.`},
	{ID: "vague-verbs", Name: "Vague verbs", Prompt: `Flag vague verbs where a precise one belongs: "involves", "impacts", "relates to", "deals with", "addresses", "is" used to dodge the action. Do not purge "be" mechanically; flag only where the real action is hiding.`},
	{ID: "hedges", Name: "Hedges", Prompt: `Flag hedges: "perhaps", "arguably", "tends to", "somewhat", "it seems", "may", "in some sense". Keep a hedge that marks real uncertainty the writer has; flag the ones that only soften a claim the piece otherwise makes.`},
	{ID: "noun-stacks", Name: "Noun stacks", Prompt: `Flag clusters of three or more nouns modifying one another ("block device metadata cache layer") that the reader has to unpack from the right.`},
	{ID: "overloaded", Name: "Overloaded sentences", Prompt: `Flag sentences that chain several independent claims with "and", "but", "which", "while", so that no single claim lands. Count the claims.`},
	{ID: "choppy", Name: "Choppy sentences", Prompt: `Flag runs of short sentences whose relationship (cause, contrast, sequence) the reader has to supply, where joining them would show how they connect. Leave short sentences used for emphasis.`},
	{ID: "parallelism", Name: "Parallelism", Prompt: `Flag lists and coordinated phrases whose items do not share a grammatical form: a noun beside a clause, an infinitive beside a gerund, items of a bulleted list that do not all start the same way.`},
	{ID: "comparisons", Name: "Complete comparisons", Prompt: `Flag comparatives with nothing to compare against: "cheaper", "better", "faster", "more reliable" with no "than what". Name what the reader cannot tell.`},
	{ID: "connections", Name: "Logical connections", Prompt: `Flag missing or wrong logical connections between sentences: a cause stated as a sequence, a contrast with no "but", a "therefore" that does not follow. Do not ask for transitions where the logic is already plain.`},
	{ID: "pronouns", Name: "Pronoun reference", Prompt: `Flag ambiguous pronouns: "it", "this", "that", "they", "which" with more than one possible referent, or none nearby. A bare "this" opening a sentence usually wants a noun after it.`},
	{ID: "dangling", Name: "Dangling introductions", Prompt: `Flag introductory phrases whose implied actor is not the subject that follows: "Having measured the latency, the results showed..." Name who is actually doing the introductory action.`},
	{ID: "emphasis", Name: "Emphasis check", Prompt: `Read each paragraph as if aloud and note which words the sentences naturally stress. Flag paragraphs where the stressed words are not the ones the reader should remember.`},
	{ID: "reorder", Name: "Reorder paragraphs", Prompt: `Look for the two or three paragraphs that would read better elsewhere in the piece: a paragraph that answers a question before the reader has it, or that the reader needs earlier to follow what comes before it. Quote the opening of each and say where it belongs and why. Change nothing else.`},
}
