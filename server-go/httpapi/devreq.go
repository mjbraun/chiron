package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/mjbraun/personal-apps/sprite/auth"
	"github.com/mjbraun/personal-apps/sprite/devreq"
)

// "Request a change" (SPRITE-DEV-PLAN.md phases G and H): an app posts
// what it wants changed with a picture of where it was; the agent on the
// sprite takes it from that project's queue; the app reads the queue to
// show progress. Every project in the config has a queue of its own
// under the requests root.

func requestsRoot(cfg *Config, root string) string {
	if cfg.RequestsDir != "" {
		return resolve(root, cfg.RequestsDir)
	}
	return filepath.Join(filepath.Dir(root), "state", "requests")
}

// requestsFor is the queue of the project a route names; a project the
// config does not know is a 404, written here.
func (s *Server) requestsFor(w http.ResponseWriter, r *http.Request) (*devreq.Store, bool) {
	name := r.PathValue("project")
	if _, ok := s.cfg.Projects[name]; !ok {
		writeError(w, http.StatusNotFound, "no project %q here", name)
		return nil, false
	}
	s.requestsMu.Lock()
	defer s.requestsMu.Unlock()
	st, ok := s.requests[name]
	if !ok {
		st = devreq.Open(filepath.Join(s.requestsDir, name))
		s.requests[name] = st
	}
	return st, true
}

type changeRequest struct {
	Text string `json:"text"`
	// ClientID is the id the app gave the request while it waited on the
	// device; sent again under it, the request is the one already queued.
	ClientID      string          `json:"client_id,omitempty"`
	State         json.RawMessage `json:"state,omitempty"`
	ScreenshotB64 string          `json:"screenshot_png_b64,omitempty"`
}

// POST /dev/{project}/requests
func (s *Server) handleRequestCreate(w http.ResponseWriter, r *http.Request) {
	store, ok := s.requestsFor(w, r)
	if !ok {
		return
	}
	var in changeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body: %v", err)
		return
	}
	var png []byte
	if in.ScreenshotB64 != "" {
		var err error
		if png, err = base64.StdEncoding.DecodeString(in.ScreenshotB64); err != nil {
			writeError(w, http.StatusBadRequest, "screenshot is not base64")
			return
		}
	}
	who := auth.PrincipalOf(r)
	device := ""
	if who.Device != nil {
		device = who.Device.Name
	}
	req, err := store.CreateBy(who.UserName(), device, in.ClientID, in.Text, in.State, png)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

// GET /dev/{project}/requests
func (s *Server) handleRequestList(w http.ResponseWriter, r *http.Request) {
	store, ok := s.requestsFor(w, r)
	if !ok {
		return
	}
	list, err := store.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "requests: %v", err)
		return
	}
	if who := auth.PrincipalOf(r); !who.Owner() {
		mine := []*devreq.Request{}
		for _, req := range list {
			if req.User == who.UserName() {
				mine = append(mine, req)
			}
		}
		list = mine
	}
	writeJSON(w, http.StatusOK, list)
}

// visible is the request a route names, if the one asking may see it: an
// owner any, anyone else their own. Another user's request is as absent
// as one that does not exist.
func visible(store *devreq.Store, r *http.Request) (*devreq.Request, error) {
	req, err := store.Get(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if who := auth.PrincipalOf(r); !who.Owner() && req.User != who.UserName() {
		return nil, fmt.Errorf("%w: %s", devreq.ErrNotFound, req.ID)
	}
	return req, nil
}

// GET /dev/{project}/requests/{id}
func (s *Server) handleRequestGet(w http.ResponseWriter, r *http.Request) {
	store, ok := s.requestsFor(w, r)
	if !ok {
		return
	}
	req, err := visible(store, r)
	if err != nil {
		writeError(w, http.StatusNotFound, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

// POST /dev/{project}/requests/{id}/answer: Matt's answer to what the
// agent asked.
func (s *Server) handleRequestAnswer(w http.ResponseWriter, r *http.Request) {
	store, ok := s.requestsFor(w, r)
	if !ok {
		return
	}
	var in struct {
		Answer string `json:"answer"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body: %v", err)
		return
	}
	req, err := visible(store, r)
	if err == nil {
		req, err = store.Answer(req.ID, in.Answer)
	}
	switch {
	case errors.Is(err, devreq.ErrNotFound):
		writeError(w, http.StatusNotFound, "%v", err)
	case errors.Is(err, devreq.ErrNotWaiting):
		writeError(w, http.StatusConflict, "%v", err)
	case errors.Is(err, devreq.ErrNoAnswer):
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, "%v", err)
	default:
		writeJSON(w, http.StatusOK, req)
	}
}
