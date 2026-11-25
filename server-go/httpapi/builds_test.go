package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A build made on the MacBook lands under builds/<token>/ with a
// manifest an iPad installs from. iOS fetches the manifest and the IPA
// with its own downloader, which cannot send the bearer key, so those
// two files are open at an unguessable path; everything about which
// build is current stays behind the key.
func TestABuildIsOfferedAtItsTokenAndDescribedBehindTheKey(t *testing.T) {
	builds := t.TempDir()
	token := strings.Repeat("ab", 32)
	dir := filepath.Join(builds, "chiron", token)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "build.json"), []byte(`{"id":"20260919-1","project":"chiron","token":"`+token+`","commit":"c97416a","version":"2026.9.19","build":295,"status":"ready","tests":{"passed":100,"failed":0},"files":["build.json","build.log","manifest.plist","Chiron.ipa","Chiron-mac.zip"]}`), 0o644)
	os.WriteFile(filepath.Join(dir, "manifest.plist"), []byte("<plist/>"), 0o644)
	os.WriteFile(filepath.Join(dir, "Chiron.ipa"), []byte("PK ipa"), 0o644)
	os.WriteFile(filepath.Join(dir, "Chiron-mac.zip"), []byte("PK mac"), 0o644)
	os.WriteFile(filepath.Join(dir, "build.log"), []byte("secret-ish"), 0o644)
	os.Symlink(token, filepath.Join(builds, "chiron", "latest"))

	s := newServer(t, "sekrit")
	s.buildsDir = builds

	w := do(t, s, "GET", "/builds/chiron/latest", "", "sekrit")
	if w.Code != 200 {
		t.Fatalf("latest: %d %s", w.Code, w.Body)
	}
	var latest struct {
		Version  string `json:"version"`
		Build    int    `json:"build"`
		Commit   string `json:"commit"`
		Manifest string `json:"manifest_path"`
		IPA      string `json:"ipa_path"`
		Mac      string `json:"mac_path"`
		Tests    struct{ Passed int }
	}
	json.Unmarshal(w.Body.Bytes(), &latest)
	if latest.Version != "2026.9.19" || latest.Build != 295 || latest.Commit != "c97416a" || latest.Tests.Passed != 100 {
		t.Errorf("latest = %s", w.Body)
	}
	at := "/builds/chiron/" + token + "/"
	if latest.Manifest != at+"manifest.plist" || latest.IPA != at+"Chiron.ipa" || latest.Mac != at+"Chiron-mac.zip" {
		t.Errorf("paths = %q %q %q", latest.Manifest, latest.IPA, latest.Mac)
	}
	if w := do(t, s, "GET", "/builds/chiron/latest", "", ""); w.Code != 401 {
		t.Errorf("latest without the key: %d", w.Code)
	}
	if w := do(t, s, "GET", "/builds/stylish/latest", "", "sekrit"); w.Code != 404 {
		t.Errorf("a project the config does not name: %d %s", w.Code, w.Body)
	}

	// The installer's two files, open, typed for what they are.
	for _, tc := range []struct{ file, body, ctype string }{
		{"manifest.plist", "<plist/>", "text/xml"},
		{"Chiron.ipa", "PK ipa", "application/octet-stream"},
		{"Chiron-mac.zip", "PK mac", "application/zip"},
	} {
		w := do(t, s, "GET", "/builds/chiron/"+token+"/"+tc.file, "", "")
		if w.Code != 200 || w.Body.String() != tc.body || !strings.HasPrefix(w.Header().Get("Content-Type"), tc.ctype) {
			t.Errorf("%s: %d %q %s", tc.file, w.Code, w.Body, w.Header().Get("Content-Type"))
		}
	}
	// Nothing else at the token, and nothing at any other path.
	for _, path := range []string{
		"/builds/chiron/" + token + "/build.log",
		"/builds/chiron/" + token + "/build.json",
		"/builds/chiron/" + token + "/../latest/Chiron.ipa",
		"/builds/chiron/latest/Chiron.ipa",
		"/builds/chiron/" + strings.Repeat("cd", 32) + "/Chiron.ipa",
		"/builds/chiron/" + token[:20] + "/Chiron.ipa",
		"/builds/" + token + "/Chiron.ipa",
		"/builds/stylish/" + token + "/Chiron.ipa",
		"/builds/../chiron/" + token + "/Chiron.ipa",
		"/builds/",
	} {
		if w := do(t, s, "GET", path, "", ""); w.Code == 200 {
			t.Errorf("%s served: %s", path, w.Body)
		}
	}
}

func TestNoBuildYetIsSaidPlainly(t *testing.T) {
	s := newServer(t, "sekrit")
	s.buildsDir = t.TempDir()
	if w := do(t, s, "GET", "/builds/chiron/latest", "", "sekrit"); w.Code != 404 {
		t.Errorf("no build: %d %s", w.Code, w.Body)
	}
}

// iOS lets Safari open an itms-services link and refuses it to an app, so
// Install opens a page at the build's token instead: open like the
// manifest, naming the build, with the install link as its one button.
func TestAnInstallPageAtTheTokenOpensTheManifestInSafari(t *testing.T) {
	builds := t.TempDir()
	token := strings.Repeat("ab", 32)
	dir := filepath.Join(builds, "chiron", token)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "build.json"), []byte(`{"id":"20260919-1","project":"chiron","token":"`+token+`","commit":"c97416a","version":"2026.9.19","build":295,"status":"ready","files":["build.json","manifest.plist","Chiron.ipa"]}`), 0o644)
	os.WriteFile(filepath.Join(dir, "manifest.plist"), []byte("<plist/>"), 0o644)
	os.Symlink(token, filepath.Join(builds, "chiron", "latest"))
	s := newServer(t, "sekrit")
	s.buildsDir = builds

	w := do(t, s, "GET", "/builds/chiron/latest", "", "sekrit")
	var latest struct {
		Install string `json:"install_path"`
	}
	json.Unmarshal(w.Body.Bytes(), &latest)
	if latest.Install != "/builds/chiron/"+token+"/install" {
		t.Fatalf("install_path = %q", latest.Install)
	}

	r := httptest.NewRequest("GET", "https://book.example"+latest.Install, nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("install page: %d %s %s", w.Code, w.Header().Get("Content-Type"), body)
	}
	want := `href="itms-services://?action=download-manifest&amp;url=https://book.example/builds/chiron/` + token + `/manifest.plist"`
	if !strings.Contains(body, want) || !strings.Contains(body, "Chiron 2026.9.19 (295)") || !strings.Contains(body, "c97416a") {
		t.Errorf("the page links the manifest at this host and names the build:\n%s", body)
	}
	// Open like the manifest; nothing at a wrong token or project.
	if w := do(t, s, "GET", "/builds/chiron/"+strings.Repeat("cd", 32)+"/install", "", ""); w.Code == 200 {
		t.Error("a page for a build that is not there")
	}
	if w := do(t, s, "GET", "/builds/stylish/"+token+"/install", "", ""); w.Code == 200 {
		t.Error("a page under another project")
	}
}
