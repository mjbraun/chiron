package personal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/mjbraun/personal-apps/sprite/auth"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A pack with one tool, for the authorization flow.
type demoPack struct{}

func (demoPack) Name() string     { return "demo" }
func (demoPack) Scopes() []string { return []string{"demo:read", "demo:write"} }
func (demoPack) Register(s *sdk.Server, has func(string) bool) {
	if has("demo:read") {
		sdk.AddTool(s, &sdk.Tool{Name: "demo_hello", Description: "says hello"},
			func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
				return text("hello"), nil, nil
			})
	}
}

// clock is a test's idea of now, moved by hand. It starts years ahead of
// the real one: the SDK's bearer check reads a token's expiry against the
// real clock, and must not find it past.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type harness struct {
	t      *testing.T
	srv    *httptest.Server
	dir    string
	clock  *clock
	key    string
	client *http.Client
	logged bytes.Buffer
	keeper *fakeKeeper
	// devices are the devices let in beside the key; nil is none.
	devices *auth.Store
}

func newHarness(t *testing.T, packs ...Pack) *harness {
	t.Helper()
	h := &harness{t: t, dir: t.TempDir(), clock: &clock{t: time.Date(2031, 1, 5, 12, 0, 0, 0, time.UTC)}, key: "gatekey", keeper: &fakeKeeper{}}
	h.start(packs...)
	return h
}

// start serves a server over the harness's state dir; called again, it is
// the same server coming back up.
func (h *harness) start(packs ...Pack) {
	if h.srv != nil {
		h.srv.Close()
	}
	if len(packs) == 0 {
		packs = []Pack{demoPack{}}
	}
	s, err := New(Config{Issuer: "https://books.example", Key: h.key, Devices: h.devices, StateDir: h.dir, Packs: packs, Now: h.clock.now,
		Log: log.New(&h.logged, "", 0), Awake: h.keeper})
	if err != nil {
		h.t.Fatal(err)
	}
	h.srv = httptest.NewServer(s.Handler())
	h.t.Cleanup(h.srv.Close)
	h.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (h *harness) do(method, path, auth, contentType string, body string) (*http.Response, string) {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func (h *harness) jsonOf(body string) map[string]any {
	h.t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		h.t.Fatalf("not JSON: %v\n%s", err, body)
	}
	return m
}

func (h *harness) register(name string) string {
	h.t.Helper()
	resp, body := h.do("POST", "/oauth/register", "", "application/json",
		`{"client_name":"`+name+`","redirect_uris":["https://claude.ai/api/mcp/auth_callback"],"token_endpoint_auth_method":"none"}`)
	if resp.StatusCode != http.StatusCreated {
		h.t.Fatalf("register: %d %s", resp.StatusCode, body)
	}
	return h.jsonOf(body)["client_id"].(string)
}

// The code is read from its own element: the refresh link above it
// carries the pending id, base64url, which now and then has three code
// characters, a hyphen and three more in it.
var codeOnPage = regexp.MustCompile(`<div class="code">([A-Z2-9]{3}-[A-Z2-9]{3})</div>`)
var pollOnPage = regexp.MustCompile(`/oauth/authorize/([A-Za-z0-9_-]+)`)

const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"

func challenge() string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// authorize starts the flow and returns the page's user code and poll path.
func (h *harness) authorize(clientID, scope string) (code, poll string) {
	h.t.Helper()
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"https://claude.ai/api/mcp/auth_callback"},
		"code_challenge": {challenge()}, "code_challenge_method": {"S256"}, "state": {"xyz"}, "resource": {"https://books.example/mcp"}}
	if scope != "" {
		q.Set("scope", scope)
	}
	resp, body := h.do("GET", "/oauth/authorize?"+q.Encode(), "", "", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		h.t.Fatalf("authorize: %d %s\n%s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	if c := codeOnPage.FindStringSubmatch(body); c != nil {
		code = c[1]
	}
	m := pollOnPage.FindStringSubmatch(body)
	if code == "" || m == nil {
		h.t.Fatalf("page has no code or poll link:\n%s", body)
	}
	return code, m[1]
}

func (h *harness) approve(code string, approve bool, scopes ...string) (*http.Response, string) {
	h.t.Helper()
	b, _ := json.Marshal(map[string]any{"code": code, "approve": approve, "scopes": scopes})
	return h.do("POST", "/oauth/approvals", h.key, "application/json", string(b))
}

// token runs the whole flow for a client and returns the token reply.
func (h *harness) token(scopes ...string) map[string]any {
	h.t.Helper()
	clientID := h.register("Claude")
	code, poll := h.authorize(clientID, strings.Join(scopes, " "))
	if resp, body := h.approve(code, true, scopes...); resp.StatusCode != http.StatusOK {
		h.t.Fatalf("approve: %d %s", resp.StatusCode, body)
	}
	resp, _ := h.do("GET", "/oauth/authorize/"+poll, "", "", "")
	loc, err := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || err != nil || loc.Query().Get("code") == "" {
		h.t.Fatalf("after approval: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "client_id": {clientID},
		"redirect_uri": {"https://claude.ai/api/mcp/auth_callback"}, "code_verifier": {verifier}}
	resp, body := h.do("POST", "/oauth/token", "", "application/x-www-form-urlencoded", form.Encode())
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("token: %d %s", resp.StatusCode, body)
	}
	return h.jsonOf(body)
}

func TestMetadata(t *testing.T) {
	h := newHarness(t)
	resp, body := h.do("GET", "/.well-known/oauth-authorization-server", "", "", "")
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	m := h.jsonOf(body)
	if m["issuer"] != "https://books.example" || m["authorization_endpoint"] != "https://books.example/oauth/authorize" ||
		m["token_endpoint"] != "https://books.example/oauth/token" || m["registration_endpoint"] != "https://books.example/oauth/register" ||
		m["revocation_endpoint"] != "https://books.example/oauth/revoke" {
		t.Errorf("metadata %v", m)
	}
	if s := strings.Join(toStrings(m["scopes_supported"]), " "); s != "demo:read demo:write" {
		t.Errorf("scopes %q", s)
	}
	if s := strings.Join(toStrings(m["code_challenge_methods_supported"]), " "); s != "S256" {
		t.Errorf("pkce %q", s)
	}
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		resp, body = h.do("GET", path, "", "", "")
		m = h.jsonOf(body)
		if resp.StatusCode != 200 || m["resource"] != "https://books.example/mcp" || strings.Join(toStrings(m["authorization_servers"]), " ") != "https://books.example" {
			t.Errorf("%s: %d %v", path, resp.StatusCode, m)
		}
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestAuthorizeRefusesWhatItCannotRedirect(t *testing.T) {
	h := newHarness(t)
	clientID := h.register("Claude")
	for name, q := range map[string]url.Values{
		"unknown client":     {"response_type": {"code"}, "client_id": {"nobody"}, "redirect_uri": {"https://claude.ai/api/mcp/auth_callback"}, "code_challenge": {challenge()}, "code_challenge_method": {"S256"}},
		"foreign redirect":   {"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"https://evil.example/cb"}, "code_challenge": {challenge()}, "code_challenge_method": {"S256"}},
		"no pkce":            {"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"https://claude.ai/api/mcp/auth_callback"}},
		"plain pkce":         {"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"https://claude.ai/api/mcp/auth_callback"}, "code_challenge": {"abc"}, "code_challenge_method": {"plain"}},
		"not a code request": {"response_type": {"token"}, "client_id": {clientID}, "redirect_uri": {"https://claude.ai/api/mcp/auth_callback"}, "code_challenge": {challenge()}, "code_challenge_method": {"S256"}},
	} {
		resp, _ := h.do("GET", "/oauth/authorize?"+q.Encode(), "", "", "")
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"https://claude.ai/api/mcp/auth_callback"},
		"code_challenge": {challenge()}, "code_challenge_method": {"S256"}, "state": {"s1"}, "scope": {"demo:read nope:all"}}
	resp, _ := h.do("GET", "/oauth/authorize?"+q.Encode(), "", "", "")
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || loc.Query().Get("error") != "invalid_scope" || loc.Query().Get("state") != "s1" {
		t.Errorf("unknown scope: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestApprovalOnALinkedDevice(t *testing.T) {
	h := newHarness(t)
	clientID := h.register("Claude")
	code, poll := h.authorize(clientID, "demo:read demo:write")

	// The approvals are the device's to see, with the gate's key.
	if resp, _ := h.do("GET", "/oauth/approvals", "", "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("approvals without key: %d", resp.StatusCode)
	}
	if resp, _ := h.do("GET", "/oauth/approvals", "wrong", "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("approvals with the wrong key: %d", resp.StatusCode)
	}
	_, body := h.do("GET", "/oauth/approvals", h.key, "", "")
	list := h.jsonOf(body)["approvals"].([]any)
	if len(list) != 1 {
		t.Fatalf("approvals %s", body)
	}
	a := list[0].(map[string]any)
	if a["code"] != code || a["client_name"] != "Claude" || strings.Join(toStrings(a["scopes"]), " ") != "demo:read demo:write" {
		t.Errorf("approval %v", a)
	}

	// Until then the page waits.
	resp, body := h.do("GET", "/oauth/authorize/"+poll, "", "", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, code) || !strings.Contains(body, `http-equiv="refresh"`) {
		t.Errorf("waiting page: %d\n%s", resp.StatusCode, body)
	}

	// The code as a person types it, with less than was asked.
	if resp, _ := h.approve("nothing", true, "demo:read"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("approve an unknown code: %d", resp.StatusCode)
	}
	if resp, _ := h.do("POST", "/oauth/approvals", "", "application/json", `{"code":"`+code+`","approve":true}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("approve without key: %d", resp.StatusCode)
	}
	typed := strings.ToLower(strings.ReplaceAll(code, "-", ""))
	if resp, body := h.approve(typed, true, "demo:read", "not:known"); resp.StatusCode != http.StatusOK {
		t.Fatalf("approve: %d %s", resp.StatusCode, body)
	}
	if _, body := h.do("GET", "/oauth/approvals", h.key, "", ""); len(h.jsonOf(body)["approvals"].([]any)) != 0 {
		t.Errorf("approval still listed: %s", body)
	}
	resp, _ = h.do("GET", "/oauth/authorize/"+poll, "", "", "")
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || loc.Host != "claude.ai" || loc.Query().Get("state") != "xyz" || loc.Query().Get("code") == "" {
		t.Fatalf("approved: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	authCode := loc.Query().Get("code")

	// The code buys a token once, for the verifier it was challenged with.
	form := url.Values{"grant_type": {"authorization_code"}, "code": {authCode}, "client_id": {clientID},
		"redirect_uri": {"https://claude.ai/api/mcp/auth_callback"}, "code_verifier": {verifier}}
	resp, body = h.do("POST", "/oauth/token", "", "application/x-www-form-urlencoded", form.Encode())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token: %d %s", resp.StatusCode, body)
	}
	tok := h.jsonOf(body)
	if tok["token_type"] != "Bearer" || tok["scope"] != "demo:read" || tok["access_token"] == "" || tok["refresh_token"] == "" || tok["expires_in"].(float64) <= 0 {
		t.Errorf("token %v", tok)
	}
	if resp, _ = h.do("POST", "/oauth/token", "", "application/x-www-form-urlencoded", form.Encode()); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("code used twice: %d", resp.StatusCode)
	}

	// A grant with those scopes, listed for the device.
	_, body = h.do("GET", "/oauth/grants", h.key, "", "")
	grants := h.jsonOf(body)["grants"].([]any)
	if len(grants) != 1 || grants[0].(map[string]any)["client_name"] != "Claude" || strings.Join(toStrings(grants[0].(map[string]any)["scopes"]), " ") != "demo:read" {
		t.Errorf("grants %s", body)
	}
}

// A code tried with the wrong verifier is burnt: whoever has the code and
// not the verifier gets one guess, and the real client starts over.
func TestAWrongVerifierBurnsTheCode(t *testing.T) {
	h := newHarness(t)
	clientID := h.register("Claude")
	code, poll := h.authorize(clientID, "demo:read")
	h.approve(code, true, "demo:read")
	resp, _ := h.do("GET", "/oauth/authorize/"+poll, "", "", "")
	loc, _ := url.Parse(resp.Header.Get("Location"))
	form := url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "client_id": {clientID},
		"redirect_uri": {"https://claude.ai/api/mcp/auth_callback"}, "code_verifier": {"not-the-verifier"}}
	resp, body := h.do("POST", "/oauth/token", "", "application/x-www-form-urlencoded", form.Encode())
	if resp.StatusCode != http.StatusBadRequest || h.jsonOf(body)["error"] != "invalid_grant" {
		t.Errorf("wrong verifier: %d %s", resp.StatusCode, body)
	}
	form.Set("code_verifier", verifier)
	if resp, _ = h.do("POST", "/oauth/token", "", "application/x-www-form-urlencoded", form.Encode()); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("burnt code taken: %d", resp.StatusCode)
	}
	if _, body := h.do("GET", "/oauth/grants", h.key, "", ""); len(h.jsonOf(body)["grants"].([]any)) != 0 {
		t.Errorf("a grant from a burnt code: %s", body)
	}
}

func TestDenialSendsClaudeAway(t *testing.T) {
	h := newHarness(t)
	code, poll := h.authorize(h.register("Claude"), "demo:read")
	if resp, body := h.approve(code, false); resp.StatusCode != http.StatusOK {
		t.Fatalf("deny: %d %s", resp.StatusCode, body)
	}
	resp, _ := h.do("GET", "/oauth/authorize/"+poll, "", "", "")
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || loc.Query().Get("error") != "access_denied" || loc.Query().Get("state") != "xyz" {
		t.Errorf("denied: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	// Nothing to approve any more, and the code is gone.
	if resp, _ := h.approve(code, true, "demo:read"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("approve after denial: %d", resp.StatusCode)
	}
}

func TestAnUnansweredCodeExpires(t *testing.T) {
	h := newHarness(t)
	code, poll := h.authorize(h.register("Claude"), "demo:read")
	h.clock.t = h.clock.t.Add(11 * time.Minute)
	if resp, _ := h.do("GET", "/oauth/authorize/"+poll, "", "", ""); resp.StatusCode != http.StatusGone {
		t.Errorf("stale page: %d", resp.StatusCode)
	}
	if resp, _ := h.approve(code, true, "demo:read"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("stale approve: %d", resp.StatusCode)
	}
	if _, body := h.do("GET", "/oauth/approvals", h.key, "", ""); len(h.jsonOf(body)["approvals"].([]any)) != 0 {
		t.Errorf("stale listed: %s", body)
	}
}

func TestTokensGuardTheServer(t *testing.T) {
	h := newHarness(t)
	tok := h.token("demo:read")
	access := tok["access_token"].(string)

	resp, _ := h.do("POST", "/mcp", "", "application/json", `{}`)
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "resource_metadata=") {
		t.Errorf("no token: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	if resp, _ = h.do("POST", "/mcp", "nope", "application/json", `{}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("bad token: %d", resp.StatusCode)
	}
	if resp, _ = h.do("POST", "/mcp", access, "application/json", `{}`); resp.StatusCode == http.StatusUnauthorized {
		t.Errorf("good token refused")
	}

	// The same state, read back by a server starting over.
	h.start()
	if resp, _ = h.do("POST", "/mcp", access, "application/json", `{}`); resp.StatusCode == http.StatusUnauthorized {
		t.Errorf("token forgotten over a restart")
	}

	// Access tokens age out; the refresh token renews them, once each.
	h.clock.t = h.clock.t.Add(2 * time.Hour)
	if resp, _ = h.do("POST", "/mcp", access, "application/json", `{}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("expired token taken: %d", resp.StatusCode)
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)}, "client_id": {"whoever"}}
	resp, body := h.do("POST", "/oauth/token", "", "application/x-www-form-urlencoded", form.Encode())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh: %d %s", resp.StatusCode, body)
	}
	fresh := h.jsonOf(body)
	if fresh["access_token"] == access || fresh["refresh_token"] == tok["refresh_token"] || fresh["scope"] != "demo:read" {
		t.Errorf("refresh did not rotate: %v", fresh)
	}
	if resp, _ = h.do("POST", "/oauth/token", "", "application/x-www-form-urlencoded", form.Encode()); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("old refresh token taken: %d", resp.StatusCode)
	}
	access = fresh["access_token"].(string)
	if resp, _ = h.do("POST", "/mcp", access, "application/json", `{}`); resp.StatusCode == http.StatusUnauthorized {
		t.Errorf("fresh token refused")
	}

	// Revoked by the client, or by Matt from the device.
	second := h.token("demo:read", "demo:write")
	resp, _ = h.do("POST", "/oauth/revoke", "", "application/x-www-form-urlencoded", url.Values{"token": {access}}.Encode())
	if resp.StatusCode != http.StatusOK {
		t.Errorf("revoke: %d", resp.StatusCode)
	}
	if resp, _ = h.do("POST", "/mcp", access, "application/json", `{}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("revoked token taken: %d", resp.StatusCode)
	}
	_, body = h.do("GET", "/oauth/grants", h.key, "", "")
	grants := h.jsonOf(body)["grants"].([]any)
	if len(grants) != 1 {
		t.Fatalf("grants after revoke: %s", body)
	}
	id := grants[0].(map[string]any)["id"].(string)
	if resp, _ = h.do("DELETE", "/oauth/grants/"+id, "", "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("delete without key: %d", resp.StatusCode)
	}
	if resp, _ = h.do("DELETE", "/oauth/grants/"+id, h.key, "", ""); resp.StatusCode != http.StatusNoContent {
		t.Errorf("delete: %d", resp.StatusCode)
	}
	if resp, _ = h.do("POST", "/mcp", second["access_token"].(string), "application/json", `{}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("deleted grant's token taken: %d", resp.StatusCode)
	}
	if _, body = h.do("GET", "/oauth/grants", h.key, "", ""); len(h.jsonOf(body)["grants"].([]any)) != 0 {
		t.Errorf("grants left: %s", body)
	}
}

// fakeKeeper is the sprite runtime's task API as the tests see it: what
// was asked, in order.
type fakeKeeper struct {
	mu    sync.Mutex
	asked []string
}

func (k *fakeKeeper) note(s string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.asked = append(k.asked, s)
	return nil
}

func (k *fakeKeeper) Hold(name string, d time.Duration) error {
	return k.note("hold " + name + " " + d.String())
}
func (k *fakeKeeper) Renew(name string, d time.Duration) error {
	return k.note("renew " + name + " " + d.String())
}
func (k *fakeKeeper) Release(name string) error { return k.note("release " + name) }

// An owner's device answers approvals and manages grants with its own
// token; a member's device, let in for one project's requests, does not.
func TestAnOwnersDeviceApprovesAndAMembersDoesNot(t *testing.T) {
	h := &harness{t: t, dir: t.TempDir(), clock: &clock{t: time.Date(2031, 1, 5, 12, 0, 0, 0, time.UTC)}, key: "gatekey", keeper: &fakeKeeper{}}
	h.devices = auth.OpenStore(t.TempDir())
	h.start()
	owner, _, _ := h.devices.Issue("matt", "iPad", "chiron", []string{auth.ScopeOwner})
	member, _, _ := h.devices.Issue("Anna", "iPhone", "stylish", []string{auth.RequestScope("stylish")})
	for _, c := range []struct {
		name, method, path, bearer string
		want                       int
	}{
		{"owner lists approvals", "GET", "/oauth/approvals", owner, 200},
		{"owner lists grants", "GET", "/oauth/grants", owner, 200},
		{"member lists approvals", "GET", "/oauth/approvals", member, 403},
		{"member answers one", "POST", "/oauth/approvals", member, 403},
		{"member lists grants", "GET", "/oauth/grants", member, 403},
		{"member revokes one", "DELETE", "/oauth/grants/x", member, 403},
		{"stranger", "GET", "/oauth/grants", "dev_nobody", 401},
	} {
		if resp, _ := h.do(c.method, c.path, c.bearer, "", ""); resp.StatusCode != c.want {
			t.Errorf("%s: %d want %d", c.name, resp.StatusCode, c.want)
		}
	}
}
