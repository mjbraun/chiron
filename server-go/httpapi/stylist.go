package httpapi

import (
	"encoding/json"
	"log"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/mjbraun/personal-apps/sprite/advisor"
	"github.com/mjbraun/personal-apps/sprite/auth"
	"github.com/mjbraun/personal-apps/sprite/devagent"
)

// Researcher answers a question by reading the web: system is who it is
// and what it knows of the person, prompt the conversation.
type Researcher interface {
	Research(system, prompt string) (string, error)
}

// stylistTurns is the turns of one project's advisor.
func (s *Server) stylistTurns(project string) *advisor.Store {
	return advisor.Open(filepath.Join(filepath.Dir(s.requestsDir), "stylist", project))
}

// stylistFor is the turns of the project a route names. A project the
// config gives no stylist, or a server with nothing to research with, is
// a 404, written here: the app reads that as "no stylist yet".
func (s *Server) stylistFor(w http.ResponseWriter, r *http.Request) (*advisor.Store, bool) {
	name := r.PathValue("project")
	if p, ok := s.cfg.Projects[name]; !ok || !p.Stylist || s.researcher == nil {
		writeError(w, http.StatusNotFound, "no stylist for %q here", name)
		return nil, false
	}
	return s.stylistTurns(name), true
}

// POST /apps/{project}/stylist/turns: a member's question, with the
// conversation before it. The answer is researched after the reply; the
// app asks for it with the id.
func (s *Server) handleStylistAsk(w http.ResponseWriter, r *http.Request) {
	store, ok := s.stylistFor(w, r)
	if !ok {
		return
	}
	var in struct {
		Member   string            `json:"member"`
		System   string            `json:"system"`
		Messages []advisor.Message `json:"messages"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body: %v", err)
		return
	}
	if strings.TrimSpace(in.System) == "" {
		writeError(w, http.StatusUnprocessableEntity, "no prompt for the stylist")
		return
	}
	prompt, err := advisor.Prompt(in.Messages)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	turn, err := store.Create(auth.PrincipalOf(r).UserName(), in.Member)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "keep turn: %v", err)
		return
	}
	s.turnsMu.Lock()
	s.turnsRunning[turn.ID] = true
	s.turnsMu.Unlock()
	s.turns.Add(1)
	go func() {
		defer s.turns.Done()
		defer devagent.KeepAwake(s.Awake, "stylist-"+turn.ID, s.RenewEvery)()
		// One research at a time: each is a browser's worth of work on a
		// machine that serves the book meanwhile.
		s.researchMu.Lock()
		text, err := s.researcher.Research(in.System, prompt)
		s.researchMu.Unlock()
		if err != nil {
			turn.Status, turn.Error = advisor.Failed, err.Error()
			log.Printf("stylist %s: %v", turn.ID, err)
		} else {
			turn.Status, turn.Text = advisor.Done, text
		}
		if err := store.Save(turn); err != nil {
			log.Printf("stylist %s: keep answer: %v", turn.ID, err)
		}
		s.turnsMu.Lock()
		delete(s.turnsRunning, turn.ID)
		s.turnsMu.Unlock()
	}()
	writeJSON(w, http.StatusOK, map[string]string{"id": turn.ID})
}

// GET /apps/{project}/stylist/turns/{id}: the answer, or that it is still
// being worked. Another user's turn is as absent as one that does not
// exist.
func (s *Server) handleStylistAnswer(w http.ResponseWriter, r *http.Request) {
	store, ok := s.stylistFor(w, r)
	if !ok {
		return
	}
	turn, err := store.Get(r.PathValue("id"))
	if who := auth.PrincipalOf(r); err != nil || (!who.Owner() && turn.User != who.UserName()) {
		writeError(w, http.StatusNotFound, "%v: %s", advisor.ErrNotFound, r.PathValue("id"))
		return
	}
	s.turnsMu.Lock()
	running := s.turnsRunning[turn.ID]
	s.turnsMu.Unlock()
	if turn.Status == advisor.Working && !running {
		// The server stopped while this was researched; nothing will
		// finish it.
		turn.Status, turn.Error = advisor.Failed, "The sprite restarted before the stylist finished. Ask again."
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": turn.Status, "text": turn.Text, "error": turn.Error})
}
