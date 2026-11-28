// Package auth is the shared-key check every Chiron front door uses: the
// book server, and the gate that sits in front of it on the sprite. Both
// apply the same rule, so a book server that lost its key is still closed
// at the gate.
package auth

import (
	"crypto/subtle"
	"net/http"
	"regexp"
	"strings"
)

// Authorized reports whether r carries the shared key as
// "Authorization: Bearer <key>". Only the header: a key in the URL lands
// in the log of every proxy on the way. The compare is constant-time: a
// length- or prefix-leaking check on a shared secret is a bad habit even
// on a small deployment.
func Authorized(r *http.Request, key string) bool {
	expected := "Bearer " + key
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(expected)) == 1
}

// Open says whether a path is served without the key: /ping, a device
// trading its invite at /auth/enrol (the invite is its credential), and an
// installer's files and install page at a build's token. An iPad installs
// from the manifest through iOS's own downloader, which cannot send the
// bearer key, so those are open at the token, 32 random bytes nobody
// lists; what is current, and everything else about a build, stays behind
// the key.
func Open(path string) bool {
	if path == "/ping" || path == "/auth/enrol" {
		return true
	}
	if !strings.HasPrefix(path, "/builds/") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(path, "/builds/"), "/")
	return len(parts) == 3 && ProjectName(parts[0]) && BuildToken.MatchString(parts[1]) &&
		(InstallerFile.MatchString(parts[2]) || parts[2] == "install")
}

// BuildToken is the name a build is installed under: 32 random bytes in hex.
var BuildToken = regexp.MustCompile(`^[0-9a-f]{64}$`)

// InstallerFile is an installer's file at a token: the manifest, the IPA
// and the Mac zip, the last two named for the scheme by the build.
var InstallerFile = regexp.MustCompile(`^(manifest\.plist|[A-Za-z0-9_-]+\.ipa|[A-Za-z0-9_-]+-mac\.zip)$`)

// ProjectName says whether a name can be a path segment and a word in a
// route: the same rule the build Mac's runner applies.
func ProjectName(name string) bool {
	if name == "" || name == "latest" {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case i > 0 && (r == '.' || r == '-' || r == '_'):
		default:
			return false
		}
	}
	return true
}
