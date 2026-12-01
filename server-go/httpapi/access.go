package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/mjbraun/personal-apps/sprite/auth"
)

// Who is let in (package auth): the root key stays on the sprite, and
// each device holds a token of its own. These routes are how a device
// gets one, and how an owner sees and takes back what is out.

func devicesStore(cfg *Config, root, token string) *auth.Store {
	if token == "" {
		return nil
	}
	if cfg.AuthDir != "" {
		return auth.OpenStore(resolve(root, cfg.AuthDir))
	}
	return auth.OpenStore(filepath.Join(filepath.Dir(root), "state", "auth"))
}

func (s *Server) devicesEnabled(w http.ResponseWriter) bool {
	if s.devices == nil {
		writeError(w, http.StatusNotFound, "this server is open: it has no key and enrols no devices")
		return false
	}
	return true
}

type deviceRequest struct {
	Code string `json:"code"`
	Name string `json:"name"`
	App  string `json:"app"`
}

func readDevice(w http.ResponseWriter, r *http.Request) (deviceRequest, bool) {
	var in deviceRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body: %v", err)
		return in, false
	}
	return in, true
}

// POST /auth/enrol, open: the invite's code is the credential. A device
// trades it for its token.
func (s *Server) handleDeviceEnrol(w http.ResponseWriter, r *http.Request) {
	if !s.devicesEnabled(w) {
		return
	}
	in, ok := readDevice(w, r)
	if !ok {
		return
	}
	token, d, err := s.devices.Enrol(in.Code, in.Name, in.App)
	switch {
	case errors.Is(err, auth.ErrBadInvite):
		writeError(w, http.StatusForbidden, "%v", err)
	case err != nil:
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"token": token, "device": d})
	}
}

// POST /auth/devices, with the root key itself: a device that was set up
// with the key trades it for a token and forgets the key.
func (s *Server) handleDeviceIssue(w http.ResponseWriter, r *http.Request) {
	if !s.devicesEnabled(w) {
		return
	}
	if !auth.PrincipalOf(r).Root {
		writeError(w, http.StatusForbidden, "only the root key issues a token outright; a device invites")
		return
	}
	in, ok := readDevice(w, r)
	if !ok {
		return
	}
	token, d, err := s.devices.Issue(auth.RootUser, in.Name, in.App, []string{auth.ScopeOwner})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "device": d})
}

// POST /auth/invites, an owner's: a code for one more device, the
// owner's own (no user named) or a member's with a project's requests.
func (s *Server) handleInvite(w http.ResponseWriter, r *http.Request) {
	if !s.devicesEnabled(w) {
		return
	}
	var in struct {
		User   string   `json:"user"`
		Scopes []string `json:"scopes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body: %v", err)
		return
	}
	if strings.TrimSpace(in.User) == "" {
		in.User = auth.PrincipalOf(r).UserName()
	}
	for _, sc := range in.Scopes {
		if project, ok := strings.CutSuffix(sc, auth.RequestScope("")); ok {
			if _, known := s.cfg.Projects[project]; !known {
				writeError(w, http.StatusUnprocessableEntity, "no project %q here", project)
				return
			}
		}
	}
	code, expires, err := s.devices.Invite(in.User, in.Scopes)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expires_at": expires.Format(time.RFC3339)})
}

// GET /auth/devices
func (s *Server) handleDeviceList(w http.ResponseWriter, r *http.Request) {
	if !s.devicesEnabled(w) {
		return
	}
	list, err := s.devices.Devices()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "devices: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": list})
}

// DELETE /auth/devices/{id}
func (s *Server) handleDeviceRevoke(w http.ResponseWriter, r *http.Request) {
	if !s.devicesEnabled(w) {
		return
	}
	s.revokeDevice(w, r.PathValue("id"))
}

func (s *Server) revokeDevice(w http.ResponseWriter, id string) {
	switch err := s.devices.Revoke(id); {
	case errors.Is(err, auth.ErrNoDevice):
		writeError(w, http.StatusNotFound, "%v", err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, "%v", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// GET /auth/me: who the sprite takes the caller for.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	who := auth.PrincipalOf(r)
	out := map[string]any{"user": who.UserName(), "owner": who.Owner(), "scopes": []string{auth.ScopeOwner}}
	if who.Device != nil {
		out["scopes"] = who.Device.Scopes
		out["device"] = who.Device
	}
	writeJSON(w, http.StatusOK, out)
}

// DELETE /auth/me: a device giving its own token up, when the reader
// takes the sprite off it.
func (s *Server) handleMeDelete(w http.ResponseWriter, r *http.Request) {
	who := auth.PrincipalOf(r)
	if who.Device == nil || s.devices == nil {
		writeError(w, http.StatusBadRequest, "only a device has a token to give up")
		return
	}
	s.revokeDevice(w, who.Device.ID)
}
