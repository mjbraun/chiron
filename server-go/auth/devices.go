package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Devices. The shared key is the sprite's root credential: it stays on
// the sprite and with the tools Matt runs from a shell. An app never
// keeps it. Each device holds a token of its own, issued here for one
// user with a set of scopes, so a device is let in for what its user may
// do and is turned away alone when it is lost.
//
// A device gets its token one of two ways: it trades an invite, a code
// good once and briefly that an owner's device or the chiron CLI makes
// (the code is what a setup QR carries, never a credential that lasts);
// or it is issued one directly by whoever holds the root key.

// ScopeOwner is everything the root key opens: the book, the shell, who
// else is let in. RequestScope is a project's change requests and its
// builds, and nothing else on the sprite.
const ScopeOwner = "owner"

func RequestScope(project string) string { return project + requestSuffix }

const requestSuffix = ":request"

// RootUser is who the holder of the root key is in a record.
const RootUser = "owner"

// InviteLife is how long an invite can be traded for a token: long
// enough to walk a code to another device, short enough that a
// photograph of it is worth nothing later.
const InviteLife = 15 * time.Minute

const tokenPrefix = "dev_"

// IsDeviceToken tells a device's token from the root key by its shape.
func IsDeviceToken(s string) bool { return strings.HasPrefix(s, tokenPrefix) }

var (
	ErrBadInvite = errors.New("the invite is unknown, used or expired")
	ErrNoDevice  = errors.New("no such device")
)

// Device is one enrolled device. The token itself is not kept, only its
// SHA-256: the token is 32 random bytes, so the hash gives nothing back.
type Device struct {
	ID        string    `json:"id"`
	User      string    `json:"user"`
	Name      string    `json:"name"`
	App       string    `json:"app,omitempty"`
	Scopes    []string  `json:"scopes"`
	CreatedAt time.Time `json:"created_at"`
	Hash      string    `json:"token_sha256,omitempty"`
}

type invite struct {
	Hash    string    `json:"code_sha256"`
	User    string    `json:"user"`
	Scopes  []string  `json:"scopes"`
	Expires time.Time `json:"expires"`
}

type contents struct {
	Devices []Device `json:"devices"`
	Invites []invite `json:"invites"`
}

// Store is the devices and the invites still open, in one file under a
// directory. The book server writes it; the gate and the MCP server open
// the same directory and read, seeing a change at the next request.
type Store struct {
	dir string
	now func() time.Time

	mu     sync.Mutex
	seen   os.FileInfo
	cached contents
	byHash map[string]int
}

func OpenStore(dir string) *Store {
	return &Store{dir: dir, now: time.Now}
}

func (s *Store) path() string { return filepath.Join(s.dir, "devices.json") }

// load reads the file again only when it is not the one read last: every
// write replaces the file, so a new one is a new inode.
func (s *Store) load() error {
	info, err := os.Stat(s.path())
	if os.IsNotExist(err) {
		s.seen, s.cached, s.byHash = nil, contents{}, map[string]int{}
		return nil
	}
	if err != nil {
		return err
	}
	if s.seen != nil && os.SameFile(s.seen, info) && s.seen.ModTime().Equal(info.ModTime()) && s.seen.Size() == info.Size() {
		return nil
	}
	data, err := os.ReadFile(s.path())
	if err != nil {
		return err
	}
	var c contents
	if err := json.Unmarshal(data, &c); err != nil {
		return fmt.Errorf("%s: %w", s.path(), err)
	}
	s.seen, s.cached = info, c
	s.byHash = make(map[string]int, len(c.Devices))
	for i, d := range c.Devices {
		s.byHash[d.Hash] = i
	}
	return nil
}

func (s *Store) save(c contents) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp-%d", s.path(), os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path()); err != nil {
		return err
	}
	s.seen = nil
	return s.load()
}

// change loads what is stored, lets f alter a copy, and stores it.
func (s *Store) change(f func(c *contents) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	c := contents{Devices: append([]Device(nil), s.cached.Devices...)}
	// An invite past its time is dropped whenever anything is written.
	for _, in := range s.cached.Invites {
		if s.now().Before(in.Expires) {
			c.Invites = append(c.Invites, in)
		}
	}
	if err := f(&c); err != nil {
		return err
	}
	return s.save(c)
}

// Invite makes a code that one device can trade for a token of user's
// with these scopes, within InviteLife.
func (s *Store) Invite(user string, scopes []string) (code string, expires time.Time, err error) {
	user = strings.TrimSpace(user)
	if err := checkName("user", user); err != nil {
		return "", time.Time{}, err
	}
	if err := checkScopes(scopes); err != nil {
		return "", time.Time{}, err
	}
	code = secret(16)
	expires = s.now().Add(InviteLife).UTC()
	err = s.change(func(c *contents) error {
		c.Invites = append(c.Invites, invite{Hash: hash(code), User: user, Scopes: scopes, Expires: expires})
		return nil
	})
	return code, expires, err
}

// Enrol trades an invite for a device's token. The invite is spent
// whether or not the device's own name passes.
func (s *Store) Enrol(code, name, app string) (string, Device, error) {
	var found *invite
	h := hash(strings.TrimSpace(code))
	err := s.change(func(c *contents) error {
		for i, in := range c.Invites {
			if in.Hash == h {
				found = &in
				c.Invites = append(c.Invites[:i:i], c.Invites[i+1:]...)
				return nil
			}
		}
		return ErrBadInvite
	})
	if err != nil {
		return "", Device{}, err
	}
	return s.Issue(found.User, name, app, found.Scopes)
}

// Issue gives a device a token outright: what the holder of the root key
// may do, and what Enrol does once an invite checks out.
func (s *Store) Issue(user, name, app string, scopes []string) (string, Device, error) {
	user, name, app = strings.TrimSpace(user), strings.TrimSpace(name), strings.TrimSpace(app)
	if err := checkName("user", user); err != nil {
		return "", Device{}, err
	}
	if err := checkName("device name", name); err != nil {
		return "", Device{}, err
	}
	if app != "" && !ProjectName(app) {
		return "", Device{}, fmt.Errorf("app %q is not a project's name", app)
	}
	if err := checkScopes(scopes); err != nil {
		return "", Device{}, err
	}
	token := tokenPrefix + secret(32)
	d := Device{ID: secret(8), User: user, Name: name, App: app, Scopes: scopes, CreatedAt: s.now().UTC(), Hash: hash(token)}
	err := s.change(func(c *contents) error {
		c.Devices = append(c.Devices, d)
		return nil
	})
	if err != nil {
		return "", Device{}, err
	}
	d.Hash = ""
	return token, d, nil
}

// Devices is every enrolled device, oldest first, without its hash.
func (s *Store) Devices() ([]Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	out := make([]Device, len(s.cached.Devices))
	for i, d := range s.cached.Devices {
		d.Hash = ""
		out[i] = d
	}
	return out, nil
}

// Revoke takes a device's token back.
func (s *Store) Revoke(id string) error {
	return s.change(func(c *contents) error {
		for i, d := range c.Devices {
			if d.ID == id {
				c.Devices = append(c.Devices[:i:i], c.Devices[i+1:]...)
				return nil
			}
		}
		return ErrNoDevice
	})
}

// Lookup is the device a token belongs to. A store that cannot be read
// lets nobody in.
func (s *Store) Lookup(token string) (Device, bool) {
	if !IsDeviceToken(token) {
		return Device{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return Device{}, false
	}
	i, ok := s.byHash[hash(token)]
	if !ok {
		return Device{}, false
	}
	d := s.cached.Devices[i]
	d.Hash = ""
	return d, true
}

func secret(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func checkName(what, v string) error {
	if v == "" || utf8.RuneCountInString(v) > 64 {
		return fmt.Errorf("%s must be 1 to 64 characters", what)
	}
	for _, r := range v {
		if !unicode.IsPrint(r) {
			return fmt.Errorf("%s must be printable", what)
		}
	}
	return nil
}

func checkScopes(scopes []string) error {
	if len(scopes) == 0 {
		return errors.New("a device has at least one scope")
	}
	for _, sc := range scopes {
		if sc == ScopeOwner {
			continue
		}
		if p, ok := strings.CutSuffix(sc, requestSuffix); !ok || !ProjectName(p) {
			return fmt.Errorf("no scope %q: owner, or <project>:request", sc)
		}
	}
	return nil
}

// Principal is who a request comes from: the holder of the root key, a
// device, or (the zero value) nobody.
type Principal struct {
	Root   bool
	Device *Device
}

// Owner says whether the principal may do everything.
func (p Principal) Owner() bool {
	if p.Root {
		return true
	}
	if p.Device == nil {
		return false
	}
	for _, sc := range p.Device.Scopes {
		if sc == ScopeOwner {
			return true
		}
	}
	return false
}

func (p Principal) UserName() string {
	switch {
	case p.Device != nil:
		return p.Device.User
	case p.Root:
		return RootUser
	}
	return ""
}

// Allows says whether the principal may make this request. An owner may
// make any. A device with a project's request scope reaches that
// project's requests, its latest build and its stylist; every device reaches its own
// record, to read it and to give its token up. Nothing else: a route
// added later is closed to a member until it is named here.
func (p Principal) Allows(method, path string) bool {
	if p.Owner() {
		return true
	}
	if p.Device == nil {
		return false
	}
	if path == "/auth/me" {
		return method == http.MethodGet || method == http.MethodDelete
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for _, sc := range p.Device.Scopes {
		project, ok := strings.CutSuffix(sc, requestSuffix)
		if !ok || len(parts) < 3 || parts[1] != project {
			continue
		}
		get, post := method == http.MethodGet, method == http.MethodPost
		switch {
		case parts[0] == "builds":
			if len(parts) == 3 && parts[2] == "latest" && get {
				return true
			}
		case parts[0] == "apps":
			if len(parts) < 4 || parts[2] != "stylist" || parts[3] != "turns" {
				continue
			}
			if len(parts) == 4 && post || len(parts) == 5 && get {
				return true
			}
		case parts[0] != "dev" || parts[2] != "requests":
		case len(parts) == 3:
			if get || post {
				return true
			}
		case !ProjectName(parts[3]):
		case len(parts) == 4:
			if get {
				return true
			}
		case len(parts) == 5 && parts[4] == "answer":
			if post {
				return true
			}
		}
	}
	return false
}

// Guard is the check at a front door: the root key, and the devices.
// With no Store only the root key is known.
type Guard struct {
	Key   string
	Store *Store
}

// Identify is who the request's bearer credential belongs to. Only the
// Authorization header is read.
func (g Guard) Identify(r *http.Request) (Principal, bool) {
	if g.Key != "" && Authorized(r, g.Key) {
		return Principal{Root: true}, true
	}
	if g.Store == nil {
		return Principal{}, false
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return Principal{}, false
	}
	d, ok := g.Store.Lookup(token)
	if !ok {
		return Principal{}, false
	}
	return Principal{Device: &d}, true
}

// Check answers 0 when the request may go on, 401 when nobody known is
// asking, 403 when somebody is and may not. An open path goes on as
// nobody.
func (g Guard) Check(r *http.Request) (Principal, int) {
	if Open(r.URL.Path) {
		return Principal{}, 0
	}
	p, ok := g.Identify(r)
	if !ok {
		return Principal{}, http.StatusUnauthorized
	}
	if !p.Allows(r.Method, r.URL.Path) {
		return p, http.StatusForbidden
	}
	return p, 0
}

type principalKey struct{}

// WithPrincipal carries who is asking to the handlers.
func WithPrincipal(r *http.Request, p Principal) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), principalKey{}, p))
}

// PrincipalOf is who is asking. A request no guard looked at is on a
// server run open (the flight LAN, a test), where the one user is root.
func PrincipalOf(r *http.Request) Principal {
	if p, ok := r.Context().Value(principalKey{}).(Principal); ok {
		return p
	}
	return Principal{Root: true}
}
