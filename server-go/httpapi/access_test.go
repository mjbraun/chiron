package httpapi

import (
	"testing"

	"github.com/mjbraun/personal-apps/sprite/auth"
)

// The book is its owner's: the root key and an owner's device open it,
// and a device let in to file an app's requests gets nothing here, not
// even a route its scope names on the shared server.
func TestTheBookIsItsOwnersAlone(t *testing.T) {
	s := newServer(t, "rootkey")
	s.devices = auth.OpenStore(t.TempDir())
	owner, _, _ := s.devices.Issue("matt", "iPad", "chiron", []string{auth.ScopeOwner})
	member, _, _ := s.devices.Issue("Anna", "iPhone", "chiron", []string{auth.RequestScope("chiron")})

	for _, c := range []struct {
		name, path, token string
		want              int
	}{
		{"ping is open", "/ping", "", 200},
		{"nobody", "/subjects", "", 401},
		{"the root key", "/subjects", "rootkey", 200},
		{"an owner's device", "/subjects", owner, 200},
		{"a member's device", "/subjects", member, 403},
		{"a member, at what the shared server gives them", "/chiron/builds/latest", member, 403},
		{"a member, their own record", "/auth/me", member, 403},
		{"nobody, at an installer's address", "/chiron/builds/" + "abababababababababababababababababababababababababababababababab" + "/install", "", 401},
	} {
		if w := do(t, s, "GET", c.path, "", c.token); w.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, w.Code, c.want)
		}
	}
}
