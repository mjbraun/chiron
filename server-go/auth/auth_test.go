package auth

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuthorized(t *testing.T) {
	cases := []struct {
		name   string
		header string
		query  string
		want   bool
	}{
		{"bearer header", "Bearer k1", "", true},
		{"wrong header", "Bearer k2", "", false},
		{"nothing", "", "", false},
		{"prefix only", "Bearer k", "", false},
		// A key in the URL lands in every proxy's log on the way.
		{"query token", "", "?token=k1", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/x"+c.query, nil)
		if c.header != "" {
			r.Header.Set("Authorization", c.header)
		}
		if got := Authorized(r, "k1"); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestOpen(t *testing.T) {
	token := strings.Repeat("ab", 32)
	cases := map[string]bool{
		"/ping":         true,
		"/auth/enrol":   true,
		"/auth/enrol/x": false,
		"/auth/devices": false,
		"/builds/chiron/" + token + "/manifest.plist":   true,
		"/builds/chiron/" + token + "/Chiron.ipa":       true,
		"/builds/stylish/" + token + "/Stylish-mac.zip": true,
		"/builds/chiron/" + token + "/install":          true,
		"/builds/chiron/" + token + "/build.json":       false,
		"/builds/chiron/" + token + "/":                 false,
		"/builds/chiron/latest":                         false,
		"/builds/chiron/latest/manifest.plist":          false,
		"/builds/../x/" + token + "/manifest.plist":     false,
		"/builds/chiron/" + token[:40] + "/Chiron.ipa":  false,
		"/health":   false,
		"/":         false,
		"/subjects": false,
	}
	for path, want := range cases {
		if got := Open(path); got != want {
			t.Errorf("Open(%q) = %v want %v", path, got, want)
		}
	}
}

func TestProjectName(t *testing.T) {
	for name, want := range map[string]bool{
		"chiron": true, "stylish": true, "my-app.v2_x": true, "A1": true,
		"": false, "latest": false, "-x": false, ".x": false, "a/b": false, "a b": false, "ä": false,
	} {
		if got := ProjectName(name); got != want {
			t.Errorf("ProjectName(%q) = %v want %v", name, got, want)
		}
	}
}
