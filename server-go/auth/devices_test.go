package auth

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnrolWithAnInviteGivesADeviceItsOwnToken(t *testing.T) {
	s := OpenStore(t.TempDir())
	code, expires, err := s.Invite("Anna", []string{RequestScope("stylish")})
	if err != nil {
		t.Fatal(err)
	}
	if !expires.After(time.Now()) {
		t.Fatalf("invite already expired: %v", expires)
	}
	token, d, err := s.Enrol(code, "Anna's iPhone", "stylish")
	if err != nil {
		t.Fatal(err)
	}
	if !IsDeviceToken(token) {
		t.Fatalf("token %q does not look like a device token", token)
	}
	if d.User != "Anna" || d.Name != "Anna's iPhone" || d.App != "stylish" || len(d.Scopes) != 1 || d.Scopes[0] != "stylish:request" {
		t.Fatalf("device %+v", d)
	}
	got, ok := s.Lookup(token)
	if !ok || got.ID != d.ID {
		t.Fatalf("lookup: %+v %v", got, ok)
	}
	if _, ok := s.Lookup(token + "0"); ok {
		t.Fatal("a different token was let in")
	}
}

func TestAnInviteWorksOnceAndNotAfterItExpires(t *testing.T) {
	s := OpenStore(t.TempDir())
	now := time.Now()
	s.now = func() time.Time { return now }
	code, _, _ := s.Invite("matt", []string{ScopeOwner})
	if _, _, err := s.Enrol(code, "iPad", "chiron"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Enrol(code, "someone else", "chiron"); !errors.Is(err, ErrBadInvite) {
		t.Fatalf("second use: %v", err)
	}
	late, _, _ := s.Invite("matt", []string{ScopeOwner})
	now = now.Add(InviteLife + time.Second)
	if _, _, err := s.Enrol(late, "iPad", "chiron"); !errors.Is(err, ErrBadInvite) {
		t.Fatalf("expired invite: %v", err)
	}
	if _, _, err := s.Enrol("no such code", "iPad", "chiron"); !errors.Is(err, ErrBadInvite) {
		t.Fatalf("unknown code: %v", err)
	}
}

func TestNeitherTokenNorInviteCodeIsWrittenDown(t *testing.T) {
	dir := t.TempDir()
	s := OpenStore(dir)
	code, _, _ := s.Invite("matt", []string{ScopeOwner})
	spare, _, _ := s.Invite("matt", []string{ScopeOwner})
	token, _, _ := s.Enrol(code, "iPad", "chiron")
	entries, _ := os.ReadDir(dir)
	if len(entries) == 0 {
		t.Fatal("nothing was stored")
	}
	for _, e := range entries {
		data, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		for _, secret := range []string{token, strings.TrimPrefix(token, tokenPrefix), code, spare} {
			if strings.Contains(string(data), secret) {
				t.Errorf("%s holds a secret in the clear", e.Name())
			}
		}
		info, _ := e.Info()
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v, want 0600", e.Name(), info.Mode().Perm())
		}
	}
}

func TestARevokedDeviceIsOutAndTheOthersStay(t *testing.T) {
	s := OpenStore(t.TempDir())
	a, da, _ := s.Issue("matt", "iPad", "chiron", []string{ScopeOwner})
	b, _, _ := s.Issue("matt", "iPhone", "chiron", []string{ScopeOwner})
	if err := s.Revoke(da.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Lookup(a); ok {
		t.Fatal("revoked token still works")
	}
	if _, ok := s.Lookup(b); !ok {
		t.Fatal("the other device lost its token")
	}
	if err := s.Revoke(da.ID); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("second revoke: %v", err)
	}
	list, _ := s.Devices()
	if len(list) != 1 || list[0].Name != "iPhone" {
		t.Fatalf("devices: %+v", list)
	}
}

// The gate and the MCP server read what the book server writes: a second
// store on the same directory sees an enrolment and a revocation without
// a restart.
func TestAnotherProcessSeesChanges(t *testing.T) {
	dir := t.TempDir()
	writer, reader := OpenStore(dir), OpenStore(dir)
	if _, ok := reader.Lookup("dev_nothing"); ok {
		t.Fatal("empty store let a token in")
	}
	token, d, _ := writer.Issue("matt", "iPad", "chiron", []string{ScopeOwner})
	if _, ok := reader.Lookup(token); !ok {
		t.Fatal("reader did not see the new device")
	}
	writer.Revoke(d.ID)
	if _, ok := reader.Lookup(token); ok {
		t.Fatal("reader still lets a revoked device in")
	}
}

func TestIssueRefusesNamesAndScopesThatAreNotOnes(t *testing.T) {
	s := OpenStore(t.TempDir())
	for _, c := range []struct {
		user, name string
		scopes     []string
	}{
		{"", "iPad", []string{ScopeOwner}},
		{"matt", "", []string{ScopeOwner}},
		{"matt", "iPad", nil},
		{"matt", "iPad", []string{"everything"}},
		{"matt", "iPad", []string{"../x:request"}},
		{"matt", strings.Repeat("x", 200), []string{ScopeOwner}},
	} {
		if _, _, err := s.Issue(c.user, c.name, "chiron", c.scopes); err == nil {
			t.Errorf("issued for %+v", c)
		}
		if _, _, err := s.Invite(c.user, c.scopes); err == nil && c.name != "" && len(c.name) < 100 {
			t.Errorf("invited for %+v", c)
		}
	}
}

func TestWhatAPrincipalMayReach(t *testing.T) {
	owner := Principal{Device: &Device{User: "matt", Scopes: []string{ScopeOwner}}}
	root := Principal{Root: true}
	member := Principal{Device: &Device{User: "Anna", Scopes: []string{"stylish:request"}}}
	cases := []struct {
		method, path string
		member       bool
	}{
		{"POST", "/dev/stylish/requests", true},
		{"GET", "/dev/stylish/requests", true},
		{"GET", "/dev/stylish/requests/req-1", true},
		{"POST", "/dev/stylish/requests/req-1/answer", true},
		{"GET", "/builds/stylish/latest", true},
		{"POST", "/apps/stylish/stylist/turns", true},
		{"GET", "/apps/stylish/stylist/turns/turn-1", true},
		{"GET", "/auth/me", true},
		{"DELETE", "/auth/me", true},
		// Another project, the book, the shell, and who else is let in.
		{"POST", "/dev/chiron/requests", false},
		{"GET", "/builds/chiron/latest", false},
		{"DELETE", "/dev/stylish/requests/req-1", false},
		{"GET", "/dev/stylish/requests/req-1/answer/x", false},
		{"GET", "/dev/stylish/../chiron/requests", false},
		{"POST", "/apps/chiron/stylist/turns", false},
		{"GET", "/apps/stylish/stylist/turns", false},
		{"DELETE", "/apps/stylish/stylist/turns/turn-1", false},
		{"POST", "/apps/stylish/stylist/turns/turn-1", false},
		{"GET", "/apps/stylish/stylist/turns/turn-1/x", false},
		{"GET", "/apps/stylish/other", false},
		{"GET", "/subjects", false},
		{"GET", "/ssh", false},
		{"POST", "/agent/pubkey", false},
		{"GET", "/oauth/approvals", false},
		{"POST", "/oauth/approvals", false},
		{"POST", "/auth/invites", false},
		{"GET", "/auth/devices", false},
		{"DELETE", "/auth/devices/abc", false},
		{"POST", "/auth/devices", false},
	}
	for _, c := range cases {
		if got := member.Allows(c.method, c.path); got != c.member {
			t.Errorf("member %s %s: %v want %v", c.method, c.path, got, c.member)
		}
		if !owner.Allows(c.method, c.path) || !root.Allows(c.method, c.path) {
			t.Errorf("owner or root refused %s %s", c.method, c.path)
		}
	}
	if (Principal{}).Allows("GET", "/auth/me") {
		t.Error("nobody was let in")
	}
	if owner.UserName() != "matt" || member.UserName() != "Anna" || root.UserName() != RootUser {
		t.Error("user names")
	}
	if !owner.Owner() || !root.Owner() || member.Owner() {
		t.Error("who is an owner")
	}
}

func TestGuardKnowsTheRootKeyADeviceAndAStranger(t *testing.T) {
	s := OpenStore(t.TempDir())
	ownerTok, _, _ := s.Issue("matt", "iPad", "chiron", []string{ScopeOwner})
	memberTok, md, _ := s.Issue("Anna", "iPhone", "stylish", []string{"stylish:request"})
	g := Guard{Key: "rootkey", Store: s}
	cases := []struct {
		name, bearer, method, path string
		want                       int
	}{
		{"root key", "rootkey", "GET", "/subjects", 0},
		{"owner device", ownerTok, "GET", "/subjects", 0},
		{"member in bounds", memberTok, "POST", "/dev/stylish/requests", 0},
		{"member out of bounds", memberTok, "GET", "/subjects", 403},
		{"stranger", "dev_" + strings.Repeat("0", 64), "GET", "/subjects", 401},
		{"nothing", "", "GET", "/subjects", 401},
		{"open path, nothing", "", "GET", "/ping", 0},
		{"enrolment is open", "", "POST", "/auth/enrol", 0},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, c.path, nil)
		if c.bearer != "" {
			r.Header.Set("Authorization", "Bearer "+c.bearer)
		}
		if _, got := g.Check(r); got != c.want {
			t.Errorf("%s: %d want %d", c.name, got, c.want)
		}
	}
	r := httptest.NewRequest("GET", "/auth/me", nil)
	r.Header.Set("Authorization", "Bearer "+memberTok)
	p, code := g.Check(r)
	if code != 0 || p.Device == nil || p.Device.ID != md.ID || p.Root {
		t.Fatalf("principal %+v code %d", p, code)
	}
	// A token in the URL is as refused as the key is.
	r = httptest.NewRequest("GET", "/subjects?token="+ownerTok, nil)
	if _, code := g.Check(r); code != 401 {
		t.Fatalf("token in the URL: %d", code)
	}
	// A guard with no store still knows the root key and nothing else.
	bare := Guard{Key: "rootkey"}
	r = httptest.NewRequest("GET", "/subjects", nil)
	r.Header.Set("Authorization", "Bearer "+ownerTok)
	if _, code := bare.Check(r); code != 401 {
		t.Fatalf("no store: %d", code)
	}
}

func TestPrincipalTravelsInTheContext(t *testing.T) {
	r := httptest.NewRequest("GET", "/x", nil)
	if p := PrincipalOf(r); !p.Root {
		t.Fatal("a request no guard saw is the open server's: root")
	}
	r = WithPrincipal(r, Principal{Device: &Device{User: "Anna"}})
	if p := PrincipalOf(r); p.Root || p.UserName() != "Anna" {
		t.Fatalf("got %+v", p)
	}
}
