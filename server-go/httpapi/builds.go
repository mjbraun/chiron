package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mjbraun/chiron/server/devagent"
)

// App builds the build Mac made (SPRITE-DEV-PLAN.md phases E, F and H):
// each project's under builds/<project>/<token>/ with build.json,
// manifest.plist, the IPA, the Mac zip and build.log, the names the
// build script chose listed in build.json; `latest` links to the
// current one. An iPad installs from the manifest through iOS's own
// downloader, which cannot send the bearer key, so the manifest and the
// two packages are open at the token, 32 random bytes nobody lists; what
// is current, and everything else about a build, stays behind the key.

func buildsRoot(cfg *Config, root string) string {
	if cfg.BuildsDir != "" {
		return resolve(root, cfg.BuildsDir)
	}
	return filepath.Join(filepath.Dir(root), "builds")
}

var buildToken = regexp.MustCompile(`^[0-9a-f]{64}$`)

// An installer's file at a token: the manifest, the IPA and the Mac zip,
// the last two named for the scheme by the build.
var installerFile = regexp.MustCompile(`^(manifest\.plist|[A-Za-z0-9_-]+\.ipa|[A-Za-z0-9_-]+-mac\.zip)$`)

func installerType(file string) string {
	switch {
	case strings.HasSuffix(file, ".plist"):
		return "text/xml; charset=utf-8"
	case strings.HasSuffix(file, ".zip"):
		return "application/zip"
	default:
		return "application/octet-stream"
	}
}

// buildFileOpen says whether a path is one of the installer's files at a
// project's token: those, and only those, are served without the key.
func buildFileOpen(path string) bool {
	if !strings.HasPrefix(path, "/builds/") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(path, "/builds/"), "/")
	return len(parts) == 3 && devagent.ValidProjectName(parts[0]) && buildToken.MatchString(parts[1]) && installerFile.MatchString(parts[2])
}

type buildInfo struct {
	ID      string `json:"id"`
	Token   string `json:"token"`
	Commit  string `json:"commit"`
	Version string `json:"version"`
	Build   int    `json:"build"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Tests   struct {
		Passed int `json:"passed"`
		Failed int `json:"failed"`
	} `json:"tests"`
	Files    []string `json:"files"`
	Finished string   `json:"finished"`
}

// project is the project a build route names; one the config does not
// know is a 404, written here.
func (s *Server) project(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("project")
	if _, ok := s.cfg.Projects[name]; !ok {
		writeError(w, http.StatusNotFound, "no project %q here", name)
		return "", false
	}
	return name, true
}

// GET /builds/{project}/latest: the project's current build and where
// its packages are.
func (s *Server) handleBuildLatest(w http.ResponseWriter, r *http.Request) {
	project, ok := s.project(w, r)
	if !ok {
		return
	}
	data, err := os.ReadFile(filepath.Join(s.buildsDir, project, "latest", "build.json"))
	if err != nil {
		writeError(w, http.StatusNotFound, "no build yet")
		return
	}
	var b buildInfo
	if err := json.Unmarshal(data, &b); err != nil || !buildToken.MatchString(b.Token) {
		writeError(w, http.StatusInternalServerError, "the latest build is not readable")
		return
	}
	at := "/builds/" + project + "/" + b.Token + "/"
	var ipa, mac string
	for _, f := range b.Files {
		switch {
		case strings.HasSuffix(f, "-mac.zip"):
			mac = at + f
		case strings.HasSuffix(f, ".ipa"):
			ipa = at + f
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": b.ID, "commit": b.Commit, "version": b.Version, "build": b.Build,
		"status": b.Status, "reason": b.Reason, "tests": b.Tests, "finished": b.Finished,
		"manifest_path": at + "manifest.plist",
		"ipa_path":      ipa,
		"mac_path":      mac,
	})
}

// GET /builds/{project}/{token}/{file}: one of the installer's files, open.
func (s *Server) handleBuildFile(w http.ResponseWriter, r *http.Request) {
	project, ok := s.project(w, r)
	if !ok {
		return
	}
	token, file := r.PathValue("token"), r.PathValue("file")
	if !buildToken.MatchString(token) || !installerFile.MatchString(file) {
		writeError(w, http.StatusNotFound, "not a build file")
		return
	}
	f, err := os.Open(filepath.Join(s.buildsDir, project, token, file))
	if err != nil {
		writeError(w, http.StatusNotFound, "no such build")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeError(w, http.StatusNotFound, "no such build")
		return
	}
	w.Header().Set("Content-Type", installerType(file))
	w.Header().Set("Cache-Control", "private, max-age=0")
	http.ServeContent(w, r, file, st.ModTime(), f)
}
