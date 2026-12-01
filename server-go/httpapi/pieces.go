package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mjbraun/chiron/server/llm"
	"github.com/mjbraun/chiron/server/roles"
	"github.com/mjbraun/chiron/server/writing"
	"github.com/mjbraun/personal-apps/sprite/devagent"
)

// The writing side: pieces the writer drafts in the app, kept here with
// their revisions, and the copyediting passes run over them. A piece is a
// row in the library like a PDF is, of its own kind.

const KindPiece = "piece"

func (s *Server) writingRoot() string { return filepath.Dir(s.documentsDir()) }

// pieceStore is the one store of pieces; its lock is what keeps two saves
// from interleaving.
func (s *Server) pieceStore() *writing.Store {
	s.piecesOnce.Do(func() {
		s.pieces = &writing.Store{Dir: filepath.Join(s.writingRoot(), "pieces")}
	})
	return s.pieces
}

func (s *Server) writingSettingsDir() string { return filepath.Join(s.writingRoot(), "writing") }

func (s *Server) pieceExists(id string) bool {
	_, err := s.pieceStore().Get(id)
	return err == nil
}

// piece is the piece the path names, or a 404 written.
func (s *Server) piece(w http.ResponseWriter, r *http.Request) (*writing.Piece, bool) {
	p, err := s.pieceStore().Get(r.PathValue("id"))
	if err != nil {
		http.Error(w, "unknown piece", http.StatusNotFound)
		return nil, false
	}
	return p, true
}

func (s *Server) handlePieceCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request: %v", err)
		return
	}
	p, err := s.pieceStore().Create(req.Title)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	s.opened.mark(p.ID)
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handlePieceGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.piece(w, r)
	if !ok {
		return
	}
	s.opened.mark(p.ID)
	runs := s.pieceStore().Runs(p.ID)
	if runs == nil {
		runs = []writing.Run{}
	}
	revs := s.pieceStore().Revisions(p.ID)
	if revs == nil {
		revs = []writing.Revision{}
	}
	notes := s.pieceStore().Notes(p.ID)
	if notes == nil {
		notes = []writing.Note{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"piece": p, "runs": runs, "revisions": revs, "notes": notes})
}

func (s *Server) handlePiecePut(w http.ResponseWriter, r *http.Request) {
	var c writing.Change
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request: %v", err)
		return
	}
	p, err := s.pieceStore().Update(r.PathValue("id"), c)
	switch {
	case errors.Is(err, writing.ErrNotFound):
		http.Error(w, "unknown piece", http.StatusNotFound)
	case errors.Is(err, writing.ErrConflict):
		writeJSON(w, http.StatusConflict, map[string]any{"server": p})
	case err != nil:
		writeError(w, http.StatusInternalServerError, "save piece: %v", err)
	default:
		writeJSON(w, http.StatusOK, p)
	}
}

func (s *Server) handlePieceDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.pieceStore().Delete(id); err != nil {
		http.Error(w, "unknown piece", http.StatusNotFound)
		return
	}
	s.opened.forget(id)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handlePieceRevisions(w http.ResponseWriter, r *http.Request) {
	p, ok := s.piece(w, r)
	if !ok {
		return
	}
	revs := s.pieceStore().Revisions(p.ID)
	if revs == nil {
		revs = []writing.Revision{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": revs})
}

func (s *Server) handlePieceRevision(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		http.Error(w, "unknown revision", http.StatusNotFound)
		return
	}
	rev, err := s.pieceStore().Revision(r.PathValue("id"), n)
	if err != nil {
		http.Error(w, "unknown revision", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

// handlePieceMark marks the text as it stands a major revision.
func (s *Server) handlePieceMark(w http.ResponseWriter, r *http.Request) {
	p, ok := s.piece(w, r)
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	rev, err := s.pieceStore().Keep(p.ID, strings.TrimSpace(req.Note), true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "keep revision: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

// handlePassStart keeps the text as a revision and runs the pass over it
// in the background: on the sprite a pass over a long piece takes
// minutes, longer than a request should be held open.
func (s *Server) handlePassStart(w http.ResponseWriter, r *http.Request) {
	p, ok := s.piece(w, r)
	if !ok {
		return
	}
	var req struct {
		Pass string `json:"pass"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request: %v", err)
		return
	}
	set := writing.LoadSettings(s.writingSettingsDir())
	pass := set.Pass(req.Pass)
	if pass == nil {
		writeError(w, http.StatusUnprocessableEntity, "no pass %q in the library", req.Pass)
		return
	}
	store := s.pieceStore()
	rev, err := store.Keep(p.ID, "", false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "keep revision: %v", err)
		return
	}
	run := &writing.Run{Pass: pass.ID, PassName: pass.Name, Revision: rev.N, Status: writing.RunRunning,
		StartedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := store.SaveRun(p.ID, run); err != nil {
		writeError(w, http.StatusInternalServerError, "keep run: %v", err)
		return
	}
	ctx := roles.PassContext{Rulings: store.Rulings(p.ID)}
	if pass.Notes {
		ctx.Notes = store.NotesWithText(p.ID)
	}
	started := *run
	s.passes.Add(1)
	go func() {
		defer s.passes.Done()
		defer devagent.KeepAwake(s.Awake, "pass-"+run.ID, s.RenewEvery)()
		s.runPass(p, rev.Text, set, *pass, run, ctx)
	}()
	writeJSON(w, http.StatusOK, started)
}

func (s *Server) runPass(p *writing.Piece, text string, set writing.Settings, pass writing.Pass, run *writing.Run, ctx roles.PassContext) {
	rec := llm.Record(s.chain)
	result, err := roles.RunPass(rec, set, pass, p.Prompt, text, ctx)
	if err != nil && driveEnabled() && !s.chain.Status().Connected {
		// A dev server without a model still runs the whole flow; each
		// stub finding names itself.
		result, err = roles.PassResult{Findings: writing.StubFindings(text)}, nil
	}
	run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	if err != nil {
		run.Status, run.Error = writing.RunFailed, err.Error()
		log.Printf("pass %s on %s: %v", pass.ID, p.ID, err)
	} else {
		run.Status, run.Findings, run.Dropped = writing.RunDone, result.Findings, result.Dropped
	}
	if calls := rec.Calls(); len(calls) > 0 {
		run.Generated = calls[0].Brief()
	}
	if err := s.pieceStore().SaveRun(p.ID, run); err != nil {
		log.Printf("pass %s on %s: keep run: %v", pass.ID, p.ID, err)
	}
}

func (s *Server) handlePassGet(w http.ResponseWriter, r *http.Request) {
	run, err := s.pieceStore().Run(r.PathValue("id"), r.PathValue("run"))
	if err != nil {
		http.Error(w, "unknown run", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handlePassDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.pieceStore().DeleteRun(r.PathValue("id"), r.PathValue("run")); err != nil {
		http.Error(w, "unknown run", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": r.PathValue("run")})
}

// handleFindingReply takes the writer's answer to a finding and has the
// editor reconsider it there and then: one call, answered in the request.
// The answer is kept whatever the editor says, and later passes are told
// it.
func (s *Server) handleFindingReply(w http.ResponseWriter, r *http.Request) {
	p, ok := s.piece(w, r)
	if !ok {
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request: %v", err)
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" {
		writeError(w, http.StatusUnprocessableEntity, "an answer needs words")
		return
	}
	store := s.pieceStore()
	runID, fid := r.PathValue("run"), r.PathValue("finding")
	run, err := store.AddReplies(p.ID, runID, fid, writing.Reply{Who: writing.ReplyWriter, Text: req.Text})
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	var f writing.Finding
	for _, x := range run.Findings {
		if x.ID == fid {
			f = x
		}
	}
	set := writing.LoadSettings(s.writingSettingsDir())
	pass := writing.Pass{Name: run.PassName}
	if run.Source == "review" {
		pass.Prompt, pass.Notes = "A review someone gave of the draft; the finding is one of its comments.", true
	} else if lib := set.Pass(run.Pass); lib != nil {
		pass = *lib
	}
	var ctx roles.PassContext
	if pass.Notes {
		ctx.Notes = store.NotesWithText(p.ID)
	}
	defer devagent.KeepAwake(s.Awake, "reply-"+run.ID, s.RenewEvery)()
	reply, err := roles.Reconsider(s.chain, set, pass, p.Prompt, p.Text, f, ctx)
	if err != nil && driveEnabled() && !s.chain.Status().Connected {
		reply, err = writing.Reply{Who: writing.ReplyEditor, Text: "[stub] no model to reconsider with.", Verdict: writing.VerdictStands}, nil
	}
	if err != nil {
		// The writer's answer is kept; the editor can be asked again.
		writeError(w, http.StatusBadGateway, "the finding could not be reconsidered: %v", err)
		return
	}
	run, err = store.AddReplies(p.ID, runID, fid, reply)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "keep reply: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleFindingPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dismissed bool `json:"dismissed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request: %v", err)
		return
	}
	run, err := s.pieceStore().SetDismissed(r.PathValue("id"), r.PathValue("run"), r.PathValue("finding"), req.Dismissed)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// handleCompare is the blind comparison: two passages to a fresh call in
// random order, the answer given back as a, b or neither.
func (s *Server) handleCompare(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Piece string `json:"piece"`
		A     string `json:"a"`
		B     string `json:"b"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request: %v", err)
		return
	}
	if strings.TrimSpace(req.A) == "" || strings.TrimSpace(req.B) == "" {
		writeError(w, http.StatusUnprocessableEntity, "a comparison needs two passages")
		return
	}
	about := ""
	if req.Piece != "" {
		if p, err := s.pieceStore().Get(req.Piece); err == nil {
			about = p.Prompt
		}
	}
	s.rngMu.Lock()
	flip := s.rng.Intn(2) == 1
	s.rngMu.Unlock()
	v, err := roles.Compare(s.chain, about, req.A, req.B, flip)
	if err != nil && driveEnabled() && !s.chain.Status().Connected {
		v, err = roles.Verdict{Better: "neither", Why: "[stub] no model to compare with."}, nil
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "no comparison: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// handleResearchQueries proposes the searches a fact-check runs. The
// searches themselves run on the Mac, which holds the credentials for
// Fly's Slack, Slab and Discourse; what they find comes back as a note.
func (s *Server) handleResearchQueries(w http.ResponseWriter, r *http.Request) {
	p, ok := s.piece(w, r)
	if !ok {
		return
	}
	qs, err := roles.ResearchQueries(s.chain, p.Prompt, p.Text)
	if err != nil && driveEnabled() && !s.chain.Status().Connected {
		qs, err = nil, nil
		for _, src := range roles.ResearchSources {
			qs = append(qs, roles.ResearchQuery{Query: p.Title, Source: src, Claim: "[stub] the piece's title"})
		}
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "no searches proposed: %v", err)
		return
	}
	if qs == nil {
		qs = []roles.ResearchQuery{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"queries": qs})
}

func (s *Server) handleWritingSettingsGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, writing.LoadSettings(s.writingSettingsDir()))
}

func (s *Server) handleWritingSettingsPut(w http.ResponseWriter, r *http.Request) {
	var set writing.Settings
	if err := json.NewDecoder(r.Body).Decode(&set); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request: %v", err)
		return
	}
	if err := writing.SaveSettings(s.writingSettingsDir(), set); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, writing.LoadSettings(s.writingSettingsDir()))
}

// pieceRows are the library's rows for the writer's pieces.
func (s *Server) pieceRows() []pieceRow {
	var out []pieceRow
	for _, p := range s.pieceStore().List() {
		out = append(out, pieceRow{ID: p.ID, Title: p.Title,
			Shelf: s.shelves.shelfOf(p.ID), UpdatedAt: s.updatedAt(p.ID, stamp(p.UpdatedAt))})
	}
	return out
}

type pieceRow struct{ ID, Title, Shelf, UpdatedAt string }

func (s *Server) handleNotes(w http.ResponseWriter, r *http.Request) {
	p, ok := s.piece(w, r)
	if !ok {
		return
	}
	notes := s.pieceStore().Notes(p.ID)
	if notes == nil {
		notes = []writing.Note{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"notes": notes})
}

func (s *Server) handleNoteAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.piece(w, r)
	if !ok {
		return
	}
	var n writing.Note
	if err := json.NewDecoder(io.LimitReader(r.Body, writing.MaxNoteBytes+4096)).Decode(&n); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request: %v", err)
		return
	}
	added, err := s.pieceStore().AddNote(p.ID, n)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	added.Text = ""
	writeJSON(w, http.StatusOK, added)
}

func (s *Server) handleNoteGet(w http.ResponseWriter, r *http.Request) {
	n, err := s.pieceStore().Note(r.PathValue("id"), r.PathValue("note"))
	if err != nil {
		http.Error(w, "unknown note", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, n)
}

func (s *Server) handleNoteDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.pieceStore().DeleteNote(r.PathValue("id"), r.PathValue("note")); err != nil {
		http.Error(w, "unknown note", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": r.PathValue("note")})
}

// handleReview takes a review someone gave, pasted in. It is kept whole
// as a note, and becomes a run like a pass: its comments in the
// reviewer's words, each pinned to the words of the draft it is about.
func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	p, ok := s.piece(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, writing.MaxNoteBytes+4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request: %v", err)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "Review"
	}
	if len(writing.ReviewComments(req.Text)) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "the review has no comments")
		return
	}
	store := s.pieceStore()
	note, err := store.AddNote(p.ID, writing.Note{Title: req.Name, Kind: writing.NoteReview, Text: req.Text})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	rev, err := store.Keep(p.ID, "", false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "keep revision: %v", err)
		return
	}
	run := &writing.Run{Pass: "review", PassName: req.Name, Revision: rev.N, Status: writing.RunRunning,
		StartedAt: time.Now().UTC().Format(time.RFC3339), Source: "review", Note: note.ID}
	if err := store.SaveRun(p.ID, run); err != nil {
		writeError(w, http.StatusInternalServerError, "keep run: %v", err)
		return
	}
	started := *run
	s.passes.Add(1)
	go func() {
		defer s.passes.Done()
		defer devagent.KeepAwake(s.Awake, "pass-"+run.ID, s.RenewEvery)()
		rec := llm.Record(s.chain)
		found, err := roles.PinReview(rec, rev.Text, req.Text)
		if err != nil {
			// Without a model the comments are still the reviewer's: they
			// are pinned mechanically, by what they quote and by line.
			log.Printf("review %s on %s: pinned without a model: %v", run.ID, p.ID, err)
			found = writing.ReviewFindings(rev.Text, req.Text)
		}
		if calls := rec.Calls(); len(calls) > 0 && err == nil {
			run.Generated = calls[0].Brief()
		}
		run.Status, run.Findings = writing.RunDone, found
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		if err := store.SaveRun(p.ID, run); err != nil {
			log.Printf("review %s on %s: keep run: %v", run.ID, p.ID, err)
		}
	}()
	writeJSON(w, http.StatusOK, started)
}
