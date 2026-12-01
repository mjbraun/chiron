package personal

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/mjbraun/personal-apps/sprite/auth"
)

// How long a code on the page waits for Matt, how long an authorization
// code is good for once issued, and how long an access token lives before
// the refresh token has to renew it.
const (
	pendingLife = 10 * time.Minute
	codeLife    = 5 * time.Minute
	accessLife  = time.Hour
)

// The authorization server for one person. Claude registers itself as a
// client, asks for access, and is shown a short code; Matt approves the
// code in an app of his on an owner's device, and Claude gets a
// bearer token for the scopes he granted.
type authServer struct {
	issuer string
	guard  auth.Guard
	scopes []string
	now    func() time.Time

	mu      sync.Mutex
	store   *store
	pending map[string]*pending
	codes   map[string]*issued
}

// A pending authorization: Claude is at the page, Matt has not answered.
type pending struct {
	ID          string
	Code        string
	ClientID    string
	ClientName  string
	RedirectURI string
	Challenge   string
	State       string
	Requested   []string
	CreatedAt   time.Time
	Decided     bool
	Approved    bool
	Granted     []string
}

// An authorization code handed to Claude, good once, soon.
type issued struct {
	ClientID    string
	ClientName  string
	RedirectURI string
	Challenge   string
	Scopes      []string
	Expires     time.Time
}

func newAuthServer(issuer string, guard auth.Guard, scopes []string, now func() time.Time) (*authServer, error) {
	if now == nil {
		now = time.Now
	}
	sorted := slices.Clone(scopes)
	sort.Strings(sorted)
	sorted = slices.Compact(sorted)
	return &authServer{issuer: issuer, guard: guard, scopes: sorted, now: now, pending: map[string]*pending{}, codes: map[string]*issued{}}, nil
}

func (a *authServer) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", a.metadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", a.resource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", a.resource)
	mux.HandleFunc("POST /oauth/register", a.register)
	mux.HandleFunc("GET /oauth/authorize", a.authorize)
	mux.HandleFunc("GET /oauth/authorize/{id}", a.poll)
	mux.HandleFunc("POST /oauth/token", a.token)
	mux.HandleFunc("POST /oauth/revoke", a.revoke)
	mux.HandleFunc("GET /oauth/approvals", a.keyed(a.approvals))
	mux.HandleFunc("POST /oauth/approvals", a.keyed(a.approve))
	mux.HandleFunc("GET /oauth/grants", a.keyed(a.grants))
	mux.HandleFunc("DELETE /oauth/grants/{id}", a.keyed(a.deleteGrant))
}

// keyed is for an owner: the root key or an owner's device may see and
// answer approvals and revoke grants. A member's device, let in for one
// project's requests, may not.
func (a *authServer) keyed(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch _, code := a.guard.Check(r); code {
		case 0:
			h(w, r)
		case http.StatusForbidden:
			http.Error(w, "this device is not let in here", code)
		default:
			http.Error(w, "unauthorized", code)
		}
	}
}

func (a *authServer) metadata(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                     a.issuer,
		"authorization_endpoint":                     a.issuer + "/oauth/authorize",
		"token_endpoint":                             a.issuer + "/oauth/token",
		"registration_endpoint":                      a.issuer + "/oauth/register",
		"revocation_endpoint":                        a.issuer + "/oauth/revoke",
		"response_types_supported":                   []string{"code"},
		"grant_types_supported":                      []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":           []string{"S256"},
		"token_endpoint_auth_methods_supported":      []string{"none"},
		"revocation_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                           a.scopes,
	})
}

// resourceMetadataURL is where a 401 points a client to learn who issues
// tokens here (RFC 9728).
func (a *authServer) resourceMetadataURL() string {
	return a.issuer + "/.well-known/oauth-protected-resource"
}

func (a *authServer) resource(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 a.issuer + "/mcp",
		"authorization_servers":    []string{a.issuer},
		"scopes_supported":         a.scopes,
		"bearer_methods_supported": []string{"header"},
	})
}

// register takes a client's own account of itself (RFC 7591). Anyone may
// register; registering buys only the right to ask.
func (a *authServer) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name         string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "the body is not JSON")
		return
	}
	if len(in.RedirectURIs) == 0 {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uris is required")
		return
	}
	for _, u := range in.RedirectURIs {
		p, err := url.Parse(u)
		if err != nil || p.Host == "" || !(p.Scheme == "https" || (p.Scheme == "http" && (p.Hostname() == "localhost" || p.Hostname() == "127.0.0.1"))) {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect URIs must be https, or http on localhost")
			return
		}
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "an unnamed client"
	}
	c := &Client{ID: token(16), Name: name, RedirectURIs: in.RedirectURIs, CreatedAt: a.now()}
	a.mu.Lock()
	a.store.clients[c.ID] = c
	err := a.store.save()
	a.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  c.ID,
		"client_id_issued_at":        c.CreatedAt.Unix(),
		"client_name":                c.Name,
		"redirect_uris":              c.RedirectURIs,
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	})
}

// authorize is where Claude sends Matt's browser. What cannot be trusted
// to the redirect URI (an unknown client, a URI the client did not
// register, no PKCE) is refused here; everything else goes back to the
// client through its URI, as the protocol wants. A good request becomes a
// code on a page that waits for a linked device to approve it.
func (a *authServer) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	a.mu.Lock()
	client := a.store.clients[q.Get("client_id")]
	a.mu.Unlock()
	if client == nil {
		http.Error(w, "unknown client", http.StatusBadRequest)
		return
	}
	redirect := q.Get("redirect_uri")
	if !slices.Contains(client.RedirectURIs, redirect) {
		http.Error(w, "redirect_uri is not one the client registered", http.StatusBadRequest)
		return
	}
	if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" {
		http.Error(w, "a PKCE S256 code_challenge is required", http.StatusBadRequest)
		return
	}
	back := func(params url.Values) {
		u, _ := url.Parse(redirect)
		if q.Get("state") != "" {
			params.Set("state", q.Get("state"))
		}
		u.RawQuery = params.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	}
	if q.Get("response_type") != "code" {
		http.Error(w, "response_type must be code", http.StatusBadRequest)
		return
	}
	requested := strings.Fields(q.Get("scope"))
	for _, s := range requested {
		if !slices.Contains(a.scopes, s) {
			back(url.Values{"error": {"invalid_scope"}, "error_description": {"unknown scope " + s}})
			return
		}
	}
	if len(requested) == 0 {
		requested = a.scopes
	}
	p := &pending{
		ID: token(16), Code: userCode(), ClientID: client.ID, ClientName: client.Name,
		RedirectURI: redirect, Challenge: q.Get("code_challenge"), State: q.Get("state"),
		Requested: requested, CreatedAt: a.now(),
	}
	a.mu.Lock()
	a.sweep()
	a.pending[p.ID] = p
	a.mu.Unlock()
	a.waitPage(w, p)
}

// poll is the page coming back every few seconds: still waiting, or the
// redirect that carries the answer to the client.
func (a *authServer) poll(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.sweep()
	p := a.pending[r.PathValue("id")]
	if p == nil {
		a.mu.Unlock()
		w.WriteHeader(http.StatusGone)
		page.Execute(w, pageData{Title: "This code has expired", Body: "Add the connector again to get a new one."})
		return
	}
	if !p.Decided {
		a.mu.Unlock()
		a.waitPage(w, p)
		return
	}
	delete(a.pending, p.ID)
	params := url.Values{}
	if p.State != "" {
		params.Set("state", p.State)
	}
	if p.Approved {
		code := token(32)
		a.codes[code] = &issued{ClientID: p.ClientID, ClientName: p.ClientName, RedirectURI: p.RedirectURI,
			Challenge: p.Challenge, Scopes: p.Granted, Expires: a.now().Add(codeLife)}
		params.Set("code", code)
	} else {
		params.Set("error", "access_denied")
	}
	a.mu.Unlock()
	u, _ := url.Parse(p.RedirectURI)
	u.RawQuery = params.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (a *authServer) waitPage(w http.ResponseWriter, p *pending) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	page.Execute(w, pageData{
		Title:   p.ClientName + " asks to use your apps",
		Code:    shown(p.Code),
		Scopes:  p.Requested,
		Body:    "Open Chiron on your iPad, iPhone or Mac: it shows this code under Request a change, with what " + p.ClientName + " asks for. Approve it there and this page carries on by itself.",
		Refresh: "/oauth/authorize/" + p.ID,
	})
}

type pageData struct {
	Title   string
	Code    string
	Scopes  []string
	Body    string
	Refresh string
}

var page = template.Must(template.New("page").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Refresh}}<meta http-equiv="refresh" content="3; url={{.Refresh}}">{{end}}
<title>{{.Title}}</title>
<style>
body{font-family:-apple-system,system-ui,sans-serif;max-width:32rem;margin:3rem auto;padding:0 1.5rem;color:#222;line-height:1.5}
.code{font-size:3rem;letter-spacing:.15em;font-weight:600;font-variant-numeric:tabular-nums;margin:1.5rem 0;text-align:center}
ul{color:#555}
</style></head>
<body><h1>{{.Title}}</h1>
{{if .Code}}<div class="code">{{.Code}}</div>{{end}}
{{if .Scopes}}<ul>{{range .Scopes}}<li><code>{{.}}</code></li>{{end}}</ul>{{end}}
<p>{{.Body}}</p>
</body></html>
`))

// approvals lists what waits on Matt, for the card on his device.
func (a *authServer) approvals(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.sweep()
	list := []map[string]any{}
	for _, p := range a.pending {
		if !p.Decided {
			list = append(list, map[string]any{"id": p.ID, "code": shown(p.Code), "client_name": p.ClientName,
				"scopes": p.Requested, "created_at": p.CreatedAt})
		}
	}
	a.mu.Unlock()
	sort.Slice(list, func(i, j int) bool {
		return list[i]["created_at"].(time.Time).Before(list[j]["created_at"].(time.Time))
	})
	writeJSON(w, http.StatusOK, map[string]any{"approvals": list})
}

// approve is Matt's answer, by the code he sees, with the scopes he grants
// (the read ones asked for, when he names none).
func (a *authServer) approve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code    string   `json:"code"`
		Approve bool     `json:"approve"`
		Scopes  []string `json:"scopes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		http.Error(w, "the body is not JSON", http.StatusBadRequest)
		return
	}
	code := typed(in.Code)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweep()
	var p *pending
	for _, c := range a.pending {
		if c.Code == code && !c.Decided {
			p = c
		}
	}
	if p == nil {
		http.Error(w, "no such code waiting", http.StatusNotFound)
		return
	}
	if in.Approve {
		var granted []string
		for _, s := range in.Scopes {
			if slices.Contains(a.scopes, s) && !slices.Contains(granted, s) {
				granted = append(granted, s)
			}
		}
		if len(in.Scopes) == 0 {
			for _, s := range p.Requested {
				if strings.HasSuffix(s, ":read") {
					granted = append(granted, s)
				}
			}
		}
		if len(granted) == 0 {
			http.Error(w, "no known scope granted", http.StatusBadRequest)
			return
		}
		sort.Strings(granted)
		p.Granted = granted
	}
	p.Decided, p.Approved = true, in.Approve
	writeJSON(w, http.StatusOK, map[string]any{"code": shown(p.Code), "approved": p.Approved, "scopes": p.Granted})
}

// token exchanges an authorization code for tokens, or a refresh token for
// new ones. Both are good once.
func (a *authServer) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "the body is not a form")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweep()
	var g *Grant
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		code := r.PostForm.Get("code")
		c := a.codes[code]
		delete(a.codes, code)
		if c == nil || c.ClientID != r.PostForm.Get("client_id") || c.RedirectURI != r.PostForm.Get("redirect_uri") {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "the code is not one issued to this client")
			return
		}
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(c.Challenge)) != 1 {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "the code_verifier does not match the challenge")
			return
		}
		g = &Grant{ID: token(8), ClientID: c.ClientID, ClientName: c.ClientName, Scopes: c.Scopes, CreatedAt: a.now()}
		a.store.grants[g.ID] = g
	case "refresh_token":
		g = a.grantBy(func(g *Grant) string { return g.RefreshHash }, r.PostForm.Get("refresh_token"))
		if g == nil {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "the refresh token is not one issued here")
			return
		}
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "grant_type must be authorization_code or refresh_token")
		return
	}
	access, refresh := token(32), token(32)
	g.AccessHash, g.RefreshHash = hashOf(access), hashOf(refresh)
	g.AccessExpires = a.now().Add(accessLife)
	if err := a.store.save(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer", "expires_in": int(accessLife.Seconds()),
		"refresh_token": refresh, "scope": strings.Join(g.Scopes, " "),
	})
}

// revoke takes back a grant by either of its tokens (RFC 7009). The reply
// is 200 whatever the token was; a wrong one tells nothing.
func (a *authServer) revoke(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "the body is not a form")
		return
	}
	t := r.PostForm.Get("token")
	a.mu.Lock()
	defer a.mu.Unlock()
	g := a.grantBy(func(g *Grant) string { return g.AccessHash }, t)
	if g == nil {
		g = a.grantBy(func(g *Grant) string { return g.RefreshHash }, t)
	}
	if g != nil {
		delete(a.store.grants, g.ID)
		if err := a.store.save(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (a *authServer) grants(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	list := make([]*Grant, 0, len(a.store.grants))
	for _, g := range a.store.grants {
		list = append(list, g)
	}
	a.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.Before(list[j].CreatedAt) })
	out := make([]map[string]any, 0, len(list))
	for _, g := range list {
		out = append(out, map[string]any{"id": g.ID, "client_name": g.ClientName, "scopes": g.Scopes,
			"created_at": g.CreatedAt, "last_used": g.LastUsed})
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": out})
}

func (a *authServer) deleteGrant(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := r.PathValue("id")
	if a.store.grants[id] == nil {
		http.Error(w, "no such grant", http.StatusNotFound)
		return
	}
	delete(a.store.grants, id)
	if err := a.store.save(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// verify is what the MCP endpoint asks of every bearer token.
func (a *authServer) verify(ctx context.Context, tok string, r *http.Request) (*sdkauth.TokenInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	g := a.grantBy(func(g *Grant) string { return g.AccessHash }, tok)
	if g == nil || !a.now().Before(g.AccessExpires) {
		return nil, sdkauth.ErrInvalidToken
	}
	// LastUsed is for the grants list on the device; a write a minute is
	// plenty for that.
	if now := a.now(); now.Sub(g.LastUsed) > time.Minute {
		g.LastUsed = now
		if err := a.store.save(); err != nil {
			log.Printf("personal: saving grants: %v", err)
		}
	}
	return &sdkauth.TokenInfo{Scopes: g.Scopes, Expiration: g.AccessExpires, UserID: "matt"}, nil
}

// grantBy finds the grant whose hash, as of returns it, is the token's.
func (a *authServer) grantBy(of func(*Grant) string, tok string) *Grant {
	if tok == "" {
		return nil
	}
	h := hashOf(tok)
	for _, g := range a.store.grants {
		if of(g) == h {
			return g
		}
	}
	return nil
}

// sweep forgets what nobody answered in time. Called with the lock held.
func (a *authServer) sweep() {
	now := a.now()
	for id, p := range a.pending {
		if now.Sub(p.CreatedAt) > pendingLife {
			delete(a.pending, id)
		}
	}
	for code, c := range a.codes {
		if !now.Before(c.Expires) {
			delete(a.codes, code)
		}
	}
}

// token is n random bytes, URL-safe.
func token(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashOf(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// The code a person reads off one screen and finds on another: six
// characters from an alphabet without the look-alikes.
const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func userCode() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b)
}

// shown is the code with its hyphen; typed is a code however a person
// wrote it, as the server keeps it.
func shown(code string) string { return code[:3] + "-" + code[3:] }

func typed(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// oauthError is the protocol's own error shape (RFC 6749 section 5.2).
func oauthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

var errNoStore = errors.New("personal: no state directory")
