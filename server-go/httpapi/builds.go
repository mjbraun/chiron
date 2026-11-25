package httpapi

import (
	"encoding/json"
	"fmt"
	"html"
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
// project's token, or the install page there: those, and only those, are
// served without the key.
func buildFileOpen(path string) bool {
	if !strings.HasPrefix(path, "/builds/") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(path, "/builds/"), "/")
	return len(parts) == 3 && devagent.ValidProjectName(parts[0]) && buildToken.MatchString(parts[1]) &&
		(installerFile.MatchString(parts[2]) || parts[2] == "install")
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
		"install_path":  at + "install",
		"ipa_path":      ipa,
		"mac_path":      mac,
	})
}

// GET /builds/{project}/{token}/install: a page whose one link is the
// itms-services link to the manifest. iOS lets Safari open that link and
// refuses it to an app, so the app's Install button opens this page and
// Safari does the install. Open like the manifest.
func (s *Server) handleBuildInstallPage(w http.ResponseWriter, r *http.Request) {
	project, ok := s.project(w, r)
	if !ok {
		return
	}
	token := r.PathValue("token")
	if !buildToken.MatchString(token) {
		writeError(w, http.StatusNotFound, "not a build")
		return
	}
	data, err := os.ReadFile(filepath.Join(s.buildsDir, project, token, "build.json"))
	if err != nil {
		writeError(w, http.StatusNotFound, "no such build")
		return
	}
	var b buildInfo
	if err := json.Unmarshal(data, &b); err != nil {
		writeError(w, http.StatusInternalServerError, "the build is not readable")
		return
	}
	// The manifest's address as the device reached this page: the gate
	// in front says the scheme it was reached by.
	scheme := r.Header.Get("X-Forwarded-Proto")
	if scheme == "" {
		scheme = "http"
		if r.TLS != nil {
			scheme = "https"
		}
	}
	manifest := scheme + "://" + r.Host + "/builds/" + project + "/" + token + "/manifest.plist"
	link := "itms-services://?action=download-manifest&url=" + manifest
	title := strings.ToUpper(project[:1]) + project[1:]
	if p, ok := s.cfg.Projects[project]; ok && p.Brief.Name != "" {
		title = p.Brief.Name
	}
	label := fmt.Sprintf("%s %s (%d)", title, b.Version, b.Build)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=0")
	fmt.Fprintf(w, `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%[1]s</title>
<style>body{font-family:-apple-system,system-ui,sans-serif;margin:0;padding:48px 24px;text-align:center;color:#222;background:#fff}
h1{font-size:22px;margin:0 0 8px}p{color:#666;margin:0 0 32px;font-family:ui-monospace,monospace;font-size:14px}
a{display:inline-block;padding:14px 28px;border-radius:12px;background:#0a66c2;color:#fff;text-decoration:none;font-size:18px;font-weight:600}
@media (prefers-color-scheme:dark){body{color:#eee;background:#111}p{color:#999}}</style></head>
<body><h1>%[1]s</h1><p>commit %[2]s</p><a href="%[3]s">Install</a></body></html>
`, html.EscapeString(label), html.EscapeString(b.Commit), html.EscapeString(link))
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
