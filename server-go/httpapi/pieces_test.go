package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mjbraun/chiron/server/roles"
	"github.com/mjbraun/chiron/server/writing"
)

func decode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

func newPiece(t *testing.T, s *Server, title string) writing.Piece {
	t.Helper()
	w := do(t, s, "POST", "/pieces", `{"title":"`+title+`"}`, "")
	if w.Code != http.StatusOK {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	return decode[writing.Piece](t, w.Body.Bytes())
}

// A piece of writing is made, listed in the library as its own kind, can
// go on a shelf, is saved at a version with a stale save caught, and is
// forgotten.
func TestAPieceIsMadeListedSavedAndForgotten(t *testing.T) {
	s := newServer(t, "")
	p := newPiece(t, s, "Why sbd")

	w := do(t, s, "GET", "/subjects", "", "")
	type row struct {
		ID, Kind, Title string
		Shelf           string `json:"shelf"`
	}
	rows := decode[struct{ Subjects []row }](t, w.Body.Bytes()).Subjects
	var found *row
	for i := range rows {
		if rows[i].ID == p.ID {
			found = &rows[i]
		}
	}
	if found == nil || found.Kind != "piece" || found.Title != "Why sbd" {
		t.Fatalf("the piece is not in the library: %s", w.Body)
	}

	w = do(t, s, "POST", "/shelves", `{"name":"Fly posts"}`, "")
	shelf := decode[struct{ ID string }](t, w.Body.Bytes()).ID
	if w = do(t, s, "PUT", "/subjects/"+p.ID+"/shelf", `{"shelf":"`+shelf+`"}`, ""); w.Code != http.StatusOK {
		t.Fatalf("a piece goes on a shelf: %d %s", w.Code, w.Body)
	}

	w = do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"A block device."}`, "")
	if w.Code != http.StatusOK || decode[writing.Piece](t, w.Body.Bytes()).Version != 2 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	w = do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"Other."}`, "")
	if w.Code != http.StatusConflict {
		t.Fatalf("stale save: %d %s", w.Code, w.Body)
	}
	server := decode[struct{ Server writing.Piece }](t, w.Body.Bytes()).Server
	if server.Text != "A block device." || server.Version != 2 {
		t.Fatalf("a conflict carries the server's copy: %s", w.Body)
	}

	w = do(t, s, "POST", "/pieces/"+p.ID+"/revisions", `{"note":"after the workshop"}`, "")
	if rev := decode[writing.Revision](t, w.Body.Bytes()); w.Code != http.StatusOK || !rev.Major || rev.N != 1 {
		t.Fatalf("mark a revision: %d %s", w.Code, w.Body)
	}
	w = do(t, s, "GET", "/pieces/"+p.ID+"/revisions/1", "", "")
	if decode[writing.Revision](t, w.Body.Bytes()).Text != "A block device." {
		t.Fatalf("revision 1: %s", w.Body)
	}

	if w = do(t, s, "DELETE", "/pieces/"+p.ID, "", ""); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w = do(t, s, "GET", "/pieces/"+p.ID, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("a deleted piece is gone: %d", w.Code)
	}
	if w = do(t, s, "GET", "/pieces/doc-1234", "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("not a piece: %d", w.Code)
	}
}

// A pass runs in the background on a revision of the text, holding the
// sprite awake; its findings come back anchored, and one can be
// dismissed.
func TestAPassRunsOnARevisionAndItsFindingsCanBeDismissed(t *testing.T) {
	s := newServer(t, "")
	k := &fakeKeeper{}
	s.Awake = k
	s.chain = &cannedChain{payload: map[string]any{"findings": []map[string]any{
		{"quote": "really", "problem": "filler"},
		{"quote": "not there", "problem": "invented"},
	}}}
	p := newPiece(t, s, "x")
	do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"It is really fast."}`, "")

	if w := do(t, s, "POST", "/pieces/"+p.ID+"/runs", `{"pass":"no-such-pass"}`, ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an unknown pass: %d", w.Code)
	}
	w := do(t, s, "POST", "/pieces/"+p.ID+"/runs", `{"pass":"sanding"}`, "")
	if w.Code != http.StatusOK {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	run := decode[writing.Run](t, w.Body.Bytes())
	if run.Status != writing.RunRunning || run.Revision != 1 || run.PassName != "Sanding" {
		t.Fatalf("a run starts running on revision 1: %+v", run)
	}
	s.passes.Wait()

	w = do(t, s, "GET", "/pieces/"+p.ID+"/runs/"+run.ID, "", "")
	run = decode[writing.Run](t, w.Body.Bytes())
	if run.Status != writing.RunDone || len(run.Findings) != 1 || run.Findings[0].Quote != "really" || run.Dropped != 1 {
		t.Fatalf("done: %s", w.Body)
	}
	if run.Generated == nil {
		t.Fatalf("a run records who answered: %s", w.Body)
	}
	ev := k.seen()
	if len(ev) < 2 || !strings.HasPrefix(ev[0], "hold pass-") || !strings.HasPrefix(ev[len(ev)-1], "release pass-") {
		t.Fatalf("the pass holds the sprite awake: %v", ev)
	}

	w = do(t, s, "PUT", "/pieces/"+p.ID+"/runs/"+run.ID+"/findings/f1", `{"dismissed":true}`, "")
	if w.Code != http.StatusOK || !decode[writing.Run](t, w.Body.Bytes()).Findings[0].Dismissed {
		t.Fatalf("dismiss: %d %s", w.Code, w.Body)
	}

	w = do(t, s, "GET", "/pieces/"+p.ID, "", "")
	got := decode[struct {
		Piece     writing.Piece
		Runs      []writing.Run
		Revisions []writing.Revision
	}](t, w.Body.Bytes())
	if got.Piece.Text != "It is really fast." || len(got.Runs) != 1 || len(got.Revisions) != 1 {
		t.Fatalf("the piece comes with its runs and revisions: %s", w.Body)
	}
}

// A pass whose model fails says so on the run.
func TestAFailedPassSaysWhy(t *testing.T) {
	s := newServer(t, "")
	s.chain = &capturingFail{}
	p := newPiece(t, s, "x")
	w := do(t, s, "POST", "/pieces/"+p.ID+"/runs", `{"pass":"hedges"}`, "")
	run := decode[writing.Run](t, w.Body.Bytes())
	s.passes.Wait()
	w = do(t, s, "GET", "/pieces/"+p.ID+"/runs/"+run.ID, "", "")
	run = decode[writing.Run](t, w.Body.Bytes())
	if run.Status != writing.RunFailed || run.Error == "" {
		t.Fatalf("failed: %s", w.Body)
	}
}

// In drive mode with no model a pass is the mechanical filler finder, so
// the Simulator exercises the whole flow without spending a call.
func TestADriveModePassIsTheStub(t *testing.T) {
	t.Setenv("CHIRON_DRIVE", "1")
	s := newServer(t, "")
	s.chain = &capturingFail{}
	p := newPiece(t, s, "x")
	do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"It is very, very fast."}`, "")
	w := do(t, s, "POST", "/pieces/"+p.ID+"/runs", `{"pass":"hedges"}`, "")
	run := decode[writing.Run](t, w.Body.Bytes())
	s.passes.Wait()
	w = do(t, s, "GET", "/pieces/"+p.ID+"/runs/"+run.ID, "", "")
	run = decode[writing.Run](t, w.Body.Bytes())
	if run.Status != writing.RunDone || len(run.Findings) != 2 || run.Findings[1].Occurrence != 1 {
		t.Fatalf("stub run: %s", w.Body)
	}
}

// A blind comparison says which passage reads better, in the caller's
// terms, whatever order the model saw them in.
func TestABlindComparisonAnswersInTheCallersTerms(t *testing.T) {
	s := newServer(t, "")
	chain := &cannedChain{payload: map[string]any{"better": "first", "why": "plainer"}}
	s.chain = chain
	p := newPiece(t, s, "x")
	do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"prompt":"For engineers who use EBS."}`, "")
	seen := map[string]bool{}
	for range 40 {
		w := do(t, s, "POST", "/writing/compare", `{"piece":"`+p.ID+`","a":"Alpha.","b":"Beta."}`, "")
		if w.Code != http.StatusOK {
			t.Fatalf("compare: %d %s", w.Code, w.Body)
		}
		v := decode[struct{ Better, Why string }](t, w.Body.Bytes())
		first := "a"
		if strings.Index(chain.user, "Beta.") < strings.Index(chain.user, "Alpha.") {
			first = "b"
		}
		if v.Better != first {
			t.Fatalf("the model chose the first it saw (%s), the answer says %s", first, v.Better)
		}
		seen[first] = true
		if !strings.Contains(chain.user, "For engineers who use EBS.") {
			t.Fatalf("the piece's audience goes with it: %s", chain.user)
		}
	}
	if !seen["a"] || !seen["b"] {
		t.Fatal("the order is random")
	}
	if w := do(t, s, "POST", "/writing/compare", `{"a":"","b":"x"}`, ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("two passages are needed: %d", w.Code)
	}
}

// The global prompt and the pass library are the writer's to edit.
func TestWritingSettingsAreTheWritersToEdit(t *testing.T) {
	s := newServer(t, "")
	w := do(t, s, "GET", "/writing/settings", "", "")
	set := decode[writing.Settings](t, w.Body.Bytes())
	if len(set.Passes) != len(writing.DefaultPasses) {
		t.Fatalf("defaults: %s", w.Body)
	}
	body := `{"global":"Only corrections.","passes":[{"name":"Adverbs","prompt":"Flag every adverb."}]}`
	if w = do(t, s, "PUT", "/writing/settings", body, ""); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	w = do(t, s, "GET", "/writing/settings", "", "")
	set = decode[writing.Settings](t, w.Body.Bytes())
	if set.Global != "Only corrections." || len(set.Passes) != 1 || set.Passes[0].ID != "adverbs" {
		t.Fatalf("saved: %s", w.Body)
	}
	if w = do(t, s, "PUT", "/writing/settings", `{"global":"","passes":[]}`, ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty settings are refused: %d", w.Code)
	}
}

// Notes ride beside the draft: added, listed without text, read and
// removed.
func TestAPiecesNotesAreAddedReadAndRemoved(t *testing.T) {
	s := newServer(t, "")
	p := newPiece(t, s, "petsem")
	w := do(t, s, "POST", "/pieces/"+p.ID+"/notes", `{"title":"Beats","kind":"notes","text":"* Vault was slow"}`, "")
	if w.Code != http.StatusOK {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	n := decode[writing.Note](t, w.Body.Bytes())
	w = do(t, s, "GET", "/pieces/"+p.ID+"/notes", "", "")
	list := decode[struct{ Notes []writing.Note }](t, w.Body.Bytes()).Notes
	if len(list) != 1 || list[0].Text != "" || list[0].Title != "Beats" {
		t.Fatalf("list: %s", w.Body)
	}
	w = do(t, s, "GET", "/pieces/"+p.ID+"/notes/"+n.ID, "", "")
	if decode[writing.Note](t, w.Body.Bytes()).Text != "* Vault was slow" {
		t.Fatalf("read: %s", w.Body)
	}
	w = do(t, s, "GET", "/pieces/"+p.ID, "", "")
	if got := decode[struct{ Notes []writing.Note }](t, w.Body.Bytes()).Notes; len(got) != 1 {
		t.Fatalf("the piece comes with its notes: %s", w.Body)
	}
	if w = do(t, s, "POST", "/pieces/"+p.ID+"/notes", `{"title":"","text":"x"}`, ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a note without a title: %d", w.Code)
	}
	if w = do(t, s, "DELETE", "/pieces/"+p.ID+"/notes/"+n.ID, "", ""); w.Code != http.StatusOK {
		t.Fatalf("delete: %d", w.Code)
	}
}

// A review pasted in becomes a run like a pass: its comments in the
// reviewer's words, pinned where the model says, the whole review kept
// as a note so nothing is lost.
func TestAReviewBecomesARunAndANote(t *testing.T) {
	s := newServer(t, "")
	s.chain = &cannedChain{payload: map[string]any{"pins": []map[string]any{{"comment": 1, "quote": "It was slow."}}}}
	p := newPiece(t, s, "petsem")
	do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"Vault ran Raft. It was slow."}`, "")
	body, _ := json.Marshal(map[string]string{"name": "Accuracy review", "text": "- Error: round trips, not Raft.\n- Omission: the write-only API."})
	w := do(t, s, "POST", "/pieces/"+p.ID+"/reviews", string(body), "")
	if w.Code != http.StatusOK {
		t.Fatalf("review: %d %s", w.Code, w.Body)
	}
	run := decode[writing.Run](t, w.Body.Bytes())
	if run.Source != "review" || run.PassName != "Accuracy review" || run.Note == "" {
		t.Fatalf("started: %+v", run)
	}
	s.passes.Wait()
	w = do(t, s, "GET", "/pieces/"+p.ID+"/runs/"+run.ID, "", "")
	run = decode[writing.Run](t, w.Body.Bytes())
	if run.Status != writing.RunDone || len(run.Findings) != 2 {
		t.Fatalf("done: %s", w.Body)
	}
	if run.Findings[0].Quote != "It was slow." || run.Findings[0].Problem != "Error: round trips, not Raft." || run.Findings[1].Quote != "" {
		t.Fatalf("findings: %+v", run.Findings)
	}
	w = do(t, s, "GET", "/pieces/"+p.ID+"/notes/"+run.Note, "", "")
	if n := decode[writing.Note](t, w.Body.Bytes()); n.Kind != writing.NoteReview || !strings.Contains(n.Text, "write-only API") {
		t.Fatalf("the review is kept whole: %s", w.Body)
	}
	if w = do(t, s, "POST", "/pieces/"+p.ID+"/reviews", `{"name":"x","text":"  "}`, ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an empty review: %d", w.Code)
	}
}

// With no model, a review is pinned mechanically, so the Simulator and a
// sleeping model still take one.
func TestAReviewWithoutAModelIsPinnedMechanically(t *testing.T) {
	s := newServer(t, "")
	s.chain = &capturingFail{}
	p := newPiece(t, s, "petsem")
	do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"We used Hasicorp's Vault."}`, "")
	w := do(t, s, "POST", "/pieces/"+p.ID+"/reviews", `{"name":"r","text":"- \"Hasicorp\" should be HashiCorp."}`, "")
	run := decode[writing.Run](t, w.Body.Bytes())
	s.passes.Wait()
	w = do(t, s, "GET", "/pieces/"+p.ID+"/runs/"+run.ID, "", "")
	run = decode[writing.Run](t, w.Body.Bytes())
	if run.Status != writing.RunDone || len(run.Findings) != 1 || run.Findings[0].Quote != "Hasicorp" {
		t.Fatalf("mechanical: %s", w.Body)
	}
}

// The accuracy pass is sent the piece's notes with the draft.
func TestTheAccuracyPassIsSentTheNotes(t *testing.T) {
	s := newServer(t, "")
	chain := &cannedChain{payload: map[string]any{"findings": []map[string]any{}}}
	s.chain = chain
	p := newPiece(t, s, "petsem")
	do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"Vault ran Raft."}`, "")
	do(t, s, "POST", "/pieces/"+p.ID+"/notes", `{"title":"Research","kind":"source","text":"Vault used Consul for storage."}`, "")
	w := do(t, s, "POST", "/pieces/"+p.ID+"/runs", `{"pass":"accuracy"}`, "")
	if w.Code != http.StatusOK {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	s.passes.Wait()
	if !strings.Contains(chain.user, "Vault used Consul for storage.") {
		t.Fatalf("the notes were not sent:\n%s", chain.user)
	}
}

func TestARunIsDeleted(t *testing.T) {
	s := newServer(t, "")
	s.chain = &capturingFail{}
	p := newPiece(t, s, "x")
	run := decode[writing.Run](t, do(t, s, "POST", "/pieces/"+p.ID+"/runs", `{"pass":"hedges"}`, "").Body.Bytes())
	s.passes.Wait()
	if w := do(t, s, "DELETE", "/pieces/"+p.ID+"/runs/"+run.ID, "", ""); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, "GET", "/pieces/"+p.ID+"/runs/"+run.ID, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("gone: %d", w.Code)
	}
}

// The writer answers a finding; the editor reconsiders it there and then,
// and the next pass is told what the writer said.
func TestTheWriterAnswersAFindingAndItIsReconsidered(t *testing.T) {
	s := newServer(t, "")
	s.chain = &cannedChain{payload: map[string]any{"findings": []map[string]any{{"quote": "halted", "problem": "not true of Fly"}}}}
	p := newPiece(t, s, "petsem")
	do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"Not from a halted system."}`, "")
	run := decode[writing.Run](t, do(t, s, "POST", "/pieces/"+p.ID+"/runs", `{"pass":"accuracy"}`, "").Body.Bytes())
	s.passes.Wait()

	chain := &cannedChain{payload: map[string]any{"verdict": "withdrawn", "response": "The general claim holds."}}
	s.chain = chain
	w := do(t, s, "POST", "/pieces/"+p.ID+"/runs/"+run.ID+"/findings/f1/replies", `{"text":"The gist is what we're capturing."}`, "")
	if w.Code != http.StatusOK {
		t.Fatalf("reply: %d %s", w.Code, w.Body)
	}
	got := decode[writing.Run](t, w.Body.Bytes()).Findings[0]
	if len(got.Thread) != 2 || got.Thread[1].Verdict != "withdrawn" || !got.Withdrawn {
		t.Fatalf("thread: %+v", got)
	}
	if !strings.Contains(chain.user, "The gist is what we're capturing.") || !strings.Contains(chain.user, "not true of Fly") {
		t.Fatalf("the reconsidering call: %s", chain.user)
	}

	next := &cannedChain{payload: map[string]any{"findings": []map[string]any{}}}
	s.chain = next
	do(t, s, "POST", "/pieces/"+p.ID+"/runs", `{"pass":"accuracy"}`, "")
	s.passes.Wait()
	if !strings.Contains(next.user, "The gist is what we're capturing.") {
		t.Fatalf("the next pass is told the ruling: %s", next.user)
	}
	if w := do(t, s, "POST", "/pieces/"+p.ID+"/runs/"+run.ID+"/findings/f1/replies", `{"text":"  "}`, ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an empty reply: %d", w.Code)
	}
}

// Without a model the answer is kept, and the editor's reply says it is
// a stub.
func TestAnAnswerWithoutAModelIsKept(t *testing.T) {
	t.Setenv("CHIRON_DRIVE", "1")
	s := newServer(t, "")
	s.chain = &capturingFail{}
	p := newPiece(t, s, "x")
	do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"It is very fast."}`, "")
	run := decode[writing.Run](t, do(t, s, "POST", "/pieces/"+p.ID+"/runs", `{"pass":"sanding"}`, "").Body.Bytes())
	s.passes.Wait()
	w := do(t, s, "POST", "/pieces/"+p.ID+"/runs/"+run.ID+"/findings/f1/replies", `{"text":"It is emphatic on purpose."}`, "")
	got := decode[writing.Run](t, w.Body.Bytes()).Findings[0]
	if w.Code != http.StatusOK || len(got.Thread) != 2 || !strings.Contains(got.Thread[1].Text, "[stub]") {
		t.Fatalf("stub: %d %s", w.Code, w.Body)
	}
}

// A fact-check's searches are proposed from the piece's draft.
func TestAFactCheckProposesSearches(t *testing.T) {
	s := newServer(t, "")
	s.chain = &cannedChain{payload: map[string]any{"queries": []map[string]any{{"query": "petsem tkdb", "source": "slack", "claim": "tkdb"}}}}
	p := newPiece(t, s, "petsem")
	do(t, s, "PUT", "/pieces/"+p.ID, `{"base_version":1,"text":"tkdb says so."}`, "")
	w := do(t, s, "POST", "/pieces/"+p.ID+"/research/queries", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("queries: %d %s", w.Code, w.Body)
	}
	got := decode[struct{ Queries []roles.ResearchQuery }](t, w.Body.Bytes()).Queries
	if len(got) != 1 || got[0].Query != "petsem tkdb" {
		t.Fatalf("queries: %s", w.Body)
	}
}

// Without a model, drive mode proposes the piece's title on each source.
func TestAFactCheckWithoutAModelSearchesTheTitle(t *testing.T) {
	t.Setenv("CHIRON_DRIVE", "1")
	s := newServer(t, "")
	s.chain = &capturingFail{}
	p := newPiece(t, s, "petsem")
	w := do(t, s, "POST", "/pieces/"+p.ID+"/research/queries", "", "")
	got := decode[struct{ Queries []roles.ResearchQuery }](t, w.Body.Bytes()).Queries
	if w.Code != http.StatusOK || len(got) != 3 || got[0].Query != "petsem" {
		t.Fatalf("stub: %d %s", w.Code, w.Body)
	}
}
