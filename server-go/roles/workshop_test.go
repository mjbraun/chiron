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
// prompt, the pass and the draft. Its answer has room for a quote, a
// problem and small checked fixes, and wording it offers is struck.
func TestAPassSeesItsPromptsAndCannotOfferWording(t *testing.T) {
	draft := "It is really fast. The decision was made to ship."
	c := &workshopChain{reply: map[string]any{"findings": []map[string]any{
		{"quote": "really", "problem": "filler"},
		{"quote": "The decision was made", "problem": `hides the actor; say "We decided" instead`},
		{"quote": "nowhere in the draft", "problem": "invented"},
	}}}
	set := writing.Settings{Global: "GLOBAL RULES", Passes: []writing.Pass{{ID: "p", Name: "Sanding", Prompt: "PASS RULES"}}}
	got, err := RunPass(c, set, set.Passes[0], "PIECE PROMPT: engineers", draft, PassContext{})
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
	if len(props) != 3 || props["quote"] == nil || props["problem"] == nil || props["fixes"] == nil {
		t.Fatalf("a finding is a quote, a problem and small fixes, nothing else: %v", props)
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

// Pinning a review: the model names the draft's words each comment is
// about, and nothing else; the comments stay the reviewer's own, and a
// pin the draft does not hold falls back to the mechanical one.
func TestAReviewIsPinnedButNotReworded(t *testing.T) {
	draft := "We used Hasicorp's Vault.\n\nVault ran Raft. It was slow because of consensus.\n"
	review := "Line 3\n- Error: the slowness was round trips, not consensus.\n- Misstatement: Consul ran Raft.\n- Odd claim."
	c := &workshopChain{reply: map[string]any{"pins": []map[string]any{
		{"comment": 1, "quote": "It was slow because of consensus."},
		{"comment": 2, "quote": "Vault ran Raft."},
		{"comment": 3, "quote": "words the draft lacks"},
	}}}
	got, err := PinReview(c, draft, review)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("findings: %+v", got)
	}
	if got[0].Quote != "It was slow because of consensus." || got[0].Problem != "Error: the slowness was round trips, not consensus." {
		t.Fatalf("first: %+v", got[0])
	}
	if got[1].Quote != "Vault ran Raft." {
		t.Fatalf("second: %+v", got[1])
	}
	if got[2].Quote != "Vault ran Raft." || got[2].Problem != "Odd claim." {
		t.Fatalf("a pin the draft lacks falls back to the line: %+v", got[2])
	}
	props := c.schema["properties"].(map[string]any)["pins"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	if len(props) != 3 || props["comment"] == nil || props["quote"] == nil || props["fixes"] == nil {
		t.Fatalf("a pin is a comment number, a quote and the comment's own fixes, with no room for the comment's text: %v", props)
	}
	if !strings.Contains(c.user, "1. Error: the slowness") || !strings.Contains(c.user, draft) {
		t.Fatalf("the call numbers the comments and carries the draft:\n%s", c.user)
	}
}

// A pass that reads notes checks the draft against them: notes, sources
// and reviews go with the call, other drafts do not, and a source's own
// wording quoted in a finding is not struck as the model's.
func TestAnAccuracyPassReadsTheNotesButNotOtherDrafts(t *testing.T) {
	draft := "We used Hasicorp's Vault, which ran Raft."
	c := &workshopChain{reply: map[string]any{"findings": []map[string]any{
		{"quote": "which ran Raft", "problem": `The research notes say "Vault used Consul as its storage backend".`},
	}}}
	set := writing.Settings{Global: "G"}
	pass := writing.Pass{ID: "accuracy", Name: "Accuracy", Prompt: "Flag errors of fact.", Notes: true}
	notes := []writing.Note{
		{Title: "Research", Kind: writing.NoteSource, Text: "Vault used Consul as its storage backend."},
		{Title: "Beats", Kind: writing.NoteNotes, Text: "* Vault slow"},
		{Title: "Draft 2", Kind: writing.NoteDraft, Text: "AN OLDER DRAFT"},
	}
	got, err := RunPass(c, set, pass, "", draft, PassContext{Notes: notes})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Research", "Vault used Consul as its storage backend.", "Beats"} {
		if !strings.Contains(c.user, want) {
			t.Fatalf("the call lacks %q:\n%s", want, c.user)
		}
	}
	if strings.Contains(c.user, "AN OLDER DRAFT") {
		t.Fatalf("another draft is not a source:\n%s", c.user)
	}
	if len(got.Findings) != 1 || strings.Contains(got.Findings[0].Problem, writing.Struck) {
		t.Fatalf("a source's words stay: %+v", got.Findings)
	}
	// A pass that does not read notes is not sent them.
	RunPass(c, set, writing.Pass{ID: "sanding", Name: "Sanding", Prompt: "Flag filler."}, "", draft, PassContext{Notes: notes})
	if strings.Contains(c.user, "Vault used Consul") {
		t.Fatalf("sanding was sent the notes:\n%s", c.user)
	}
}

// Notes past the budget are cut, and the call says so.
func TestNotesPastTheBudgetAreCut(t *testing.T) {
	c := &workshopChain{reply: map[string]any{"findings": []map[string]any{}}}
	big := strings.Repeat("x", NotesBudget)
	RunPass(c, writing.Settings{Global: "G"}, writing.Pass{Name: "Accuracy", Prompt: "p", Notes: true}, "", "draft", PassContext{Notes: []writing.Note{
		{Title: "A", Kind: writing.NoteSource, Text: big}, {Title: "B", Kind: writing.NoteSource, Text: "late"}}})
	if len(c.user) > NotesBudget+20000 || !strings.Contains(c.user, "cut") {
		t.Fatalf("budget: %d bytes", len(c.user))
	}
}

// A pass may offer a fix for a mechanical slip; the fix's own words are
// not struck from the problem, but anything else offered still is.
func TestAPassMayOfferASmallFix(t *testing.T) {
	draft := "We used Hasicorp's Vault. It was really slow."
	c := &workshopChain{reply: map[string]any{"findings": []map[string]any{
		{"quote": "Hasicorp's Vault", "problem": `"Hasicorp" is misspelt; the name is "HashiCorp".`, "fixes": []map[string]any{{"from": "Hasicorp", "to": "HashiCorp"}}},
		{"quote": "really slow", "problem": `filler; say "glacial" instead`, "fixes": []map[string]any{{"from": "really slow", "to": "slower than anything we had ever run in production"}}},
	}}}
	got, _ := RunPass(c, writing.Settings{Global: "G"}, writing.Pass{Name: "Sanding", Prompt: "p"}, "", draft, PassContext{})
	if len(got.Findings[0].Fixes) != 1 || strings.Contains(got.Findings[0].Problem, writing.Struck) {
		t.Fatalf("the fix and its words stay: %+v", got.Findings[0])
	}
	if len(got.Findings[1].Fixes) != 0 || !strings.Contains(got.Findings[1].Problem, writing.Struck) {
		t.Fatalf("a rephrasing is no fix, and offered wording is struck: %+v", got.Findings[1])
	}
	item := c.schema["properties"].(map[string]any)["findings"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	if item["fixes"] == nil {
		t.Fatalf("the schema has room for fixes: %v", item)
	}
}

// A review's fix comes from the comment; the model may only point at it.
func TestAReviewsFixIsTheReviewersOwn(t *testing.T) {
	draft := "We used Hasicorp's Vault and Cyberark."
	review := "- \"Hasicorp\" should be HashiCorp, and \"Cyberark\" is styled CyberArk."
	c := &workshopChain{reply: map[string]any{"pins": []map[string]any{
		{"comment": 1, "quote": "We used Hasicorp's Vault and Cyberark.", "fixes": []map[string]any{
			{"from": "Hasicorp", "to": "HashiCorp"}, {"from": "Cyberark", "to": "CyberArk"}, {"from": "Vault", "to": "OpenBao"}}},
	}}}
	got, err := PinReview(c, draft, review)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Fixes) != 2 {
		t.Fatalf("the reviewer's two fixes, not the model's third: %+v", got)
	}
}

// The writer answers a finding and the editor reconsiders it: with the
// pass, the piece's prompt, the draft, the finding and the whole thread,
// and the notes when the pass reads them. Its reply carries no wording.
func TestAFindingIsReconsideredInLightOfTheWritersAnswer(t *testing.T) {
	c := &workshopChain{reply: map[string]any{"verdict": "withdrawn", "response": `Fair: the post says "the gist", so say "close enough" instead.`}}
	f := writing.Finding{Quote: "not from a halted system", Problem: "isn't fully true of Fly",
		Thread: []writing.Reply{{Who: writing.ReplyWriter, Text: "The gist is what we're capturing."}}}
	pass := writing.Pass{Name: "Accuracy review", Prompt: "A review.", Notes: true}
	got, err := Reconsider(c, writing.Settings{Global: "GLOBAL"}, pass, "For engineers.", "Attackers can't pull creds not from a halted system.", f,
		PassContext{Notes: []writing.Note{{Title: "Research", Kind: writing.NoteSource, Text: "flyd caches plaintext"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != writing.VerdictWithdrawn || got.Who != writing.ReplyEditor {
		t.Fatalf("reply: %+v", got)
	}
	if !strings.Contains(got.Text, writing.Struck) || strings.Contains(got.Text, "close enough") {
		t.Fatalf("offered wording is struck: %s", got.Text)
	}
	for _, want := range []string{"GLOBAL"} {
		if !strings.Contains(c.system, want) {
			t.Fatalf("system lacks %q", want)
		}
	}
	for _, want := range []string{"isn't fully true of Fly", "The gist is what we're capturing.", "For engineers.", "flyd caches plaintext", "Accuracy review"} {
		if !strings.Contains(c.user, want) {
			t.Fatalf("the call lacks %q:\n%s", want, c.user)
		}
	}
}

// A pass is told what the writer has already ruled, so it does not raise
// it again.
func TestAPassIsToldTheWritersRulings(t *testing.T) {
	c := &workshopChain{reply: map[string]any{"findings": []map[string]any{}}}
	RunPass(c, writing.Settings{Global: "G"}, writing.Pass{Name: "Accuracy", Prompt: "p"}, "", "draft", PassContext{
		Rulings: []writing.Ruling{{Pass: "Accuracy review", Quote: "not from a halted system", Problem: "not true of Fly", Said: "The gist is what we're capturing.", Verdict: "withdrawn"}}})
	if !strings.Contains(c.user, "The gist is what we're capturing.") || !strings.Contains(c.user, "not from a halted system") {
		t.Fatalf("the rulings were not sent:\n%s", c.user)
	}
}

// Fact-checking starts from the draft alone: the model proposes what to
// look up in Fly's Slack, Slab and Discourse, and for which claim. No
// internal text goes to it at this step.
func TestResearchQueriesComeFromTheDraftAlone(t *testing.T) {
	draft := "Vault ran Raft, and petsem's discharge says worker X hosts app Y."
	c := &workshopChain{reply: map[string]any{"queries": []map[string]any{
		{"query": "petsem tkdb discharge", "source": "slack", "claim": "petsem's discharge says worker X hosts app Y."},
		{"query": "vault consul storage backend", "source": "slab", "claim": "Vault ran Raft"},
		{"query": "x", "source": "helpscout", "claim": "Vault ran Raft"},
		{"query": "", "source": "slab", "claim": "Vault ran Raft"},
	}}}
	got, err := ResearchQueries(c, "For engineers.", draft)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Source != "slack" || got[1].Query != "vault consul storage backend" {
		t.Fatalf("only Slack, Slab and Discourse queries with words survive: %+v", got)
	}
	if !strings.Contains(c.user, draft) || !strings.Contains(c.user, "For engineers.") {
		t.Fatalf("the call: %s", c.user)
	}
	enum := c.schema["properties"].(map[string]any)["queries"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)["source"].(map[string]any)["enum"]
	if len(enum.([]string)) != 3 {
		t.Fatalf("sources: %v", enum)
	}
}
