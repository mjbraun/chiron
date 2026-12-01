package personal

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mjbraun/chiron/server/bookclient"
)

// A book server with a shelf, a chapter and the requests route, keeping
// the last request it saw.
type fakeBook struct {
	last struct {
		method, path, auth string
		body               map[string]any
	}
}

func (f *fakeBook) serve(w http.ResponseWriter, r *http.Request) {
	f.last.method, f.last.path, f.last.auth = r.Method, r.URL.RequestURI(), r.Header.Get("Authorization")
	f.last.body = nil
	json.NewDecoder(r.Body).Decode(&f.last.body)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/subjects":
		json.NewEncoder(w).Encode(map[string]any{"active": "ai", "subjects": []map[string]any{
			{"id": "ai", "title": "How AI Works", "kind": "book", "units_total": 14, "units_cleared": 3},
			{"id": "primer-why", "title": "Why?", "kind": "primer", "status": "ready"},
		}})
	case strings.HasPrefix(r.URL.Path, "/chapter/"):
		json.NewEncoder(w).Encode(map[string]any{"chapter": map[string]any{"unit": "u2", "title": "Tokens", "html": "<p>A <em>token</em> is a piece.</p>"}})
	case strings.HasPrefix(r.URL.Path, "/annotations/"):
		json.NewEncoder(w).Encode(map[string]any{"marks": []map[string]any{{"kind": "comment", "start": 2, "end": 7, "text": "token", "question": "Say more."}}})
	case r.URL.Path == "/primer/capture":
		json.NewEncoder(w).Encode(map[string]any{"subject": "primer-new", "status": "planning", "reply_md": "Which part?"})
	case strings.HasPrefix(r.URL.Path, "/shared/") && strings.HasSuffix(r.URL.Path, "/dev/requests"):
		json.NewEncoder(w).Encode(map[string]any{"id": "r9", "status": "queued", "text": f.last.body["text"]})
	default:
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{"detail": "no such route"})
	}
}

// bearer adds the token to every request the SDK's client makes.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

func newChironHarness(t *testing.T) (*harness, *fakeBook) {
	t.Helper()
	f := &fakeBook{}
	books := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(books.Close)
	book := &bookclient.Client{URL: books.URL, Shared: books.URL + "/shared", Key: "bookkey", HTTP: books.Client()}
	h := newHarness(t, ChironPack{Book: book}, RequestsPack{Book: book, Projects: []string{"chiron", "stylish"}})
	return h, f
}

func (h *harness) session(t *testing.T, token string) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	transport := &sdk.StreamableClientTransport{Endpoint: h.srv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{token: token, next: http.DefaultTransport}}, DisableStandaloneSSE: true}
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func toolNames(t *testing.T, cs *sdk.ClientSession) string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return strings.Join(names, " ")
}

func call(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

func TestScopesChooseTheTools(t *testing.T) {
	h, _ := newChironHarness(t)
	if s := strings.Join(toStrings(h.jsonOf(h.do2("GET", "/.well-known/oauth-authorization-server"))["scopes_supported"]), " "); s != "chiron:read chiron:write stylish:write" {
		t.Errorf("scopes %q", s)
	}
	reader := h.session(t, h.token("chiron:read")["access_token"].(string))
	if got := toolNames(t, reader); got != "chiron_comments chiron_read chiron_shelf" {
		t.Errorf("reader's tools %q", got)
	}
	writer := h.session(t, h.token("chiron:read", "chiron:write")["access_token"].(string))
	if got := toolNames(t, writer); got != "chiron_capture chiron_comments chiron_read chiron_shelf request_change" {
		t.Errorf("writer's tools %q", got)
	}
	stylist := h.session(t, h.token("stylish:write")["access_token"].(string))
	if got := toolNames(t, stylist); got != "request_change" {
		t.Errorf("stylist's tools %q", got)
	}
}

func (h *harness) do2(method, path string) string {
	_, body := h.do(method, path, "", "", "")
	return body
}

func TestTheShelfInClaude(t *testing.T) {
	h, f := newChironHarness(t)
	cs := h.session(t, h.token("chiron:read", "chiron:write")["access_token"].(string))

	out, isErr := call(t, cs, "chiron_shelf", nil)
	if isErr || !strings.Contains(out, "- ai (book, 3/14 units, open now): How AI Works") || !strings.Contains(out, "- primer-why (primer, ready): Why?") {
		t.Errorf("shelf: %v\n%s", isErr, out)
	}
	if f.last.auth != "Bearer bookkey" {
		t.Errorf("the book server was asked with %q", f.last.auth)
	}
	out, isErr = call(t, cs, "chiron_read", map[string]any{"id": "ai", "unit": "u2"})
	if isErr || out != "# Tokens\n\nA token is a piece.\n" || f.last.path != "/chapter/ai?unit=u2" {
		t.Errorf("read: %v %q %s", isErr, out, f.last.path)
	}
	out, isErr = call(t, cs, "chiron_comments", map[string]any{"id": "ai"})
	if isErr || !strings.Contains(out, "> token\n\nSay more.") {
		t.Errorf("comments: %v %q", isErr, out)
	}
	out, isErr = call(t, cs, "chiron_capture", map[string]any{"text": "a passage", "prompt": "why", "scale": "summary"})
	if isErr || !strings.Contains(out, `"subject": "primer-new"`) || f.last.body["source_app"] != "Claude" || f.last.body["scale"] != "summary" {
		t.Errorf("capture: %v %q %v", isErr, out, f.last.body)
	}
	out, isErr = call(t, cs, "request_change", map[string]any{"project": "chiron", "text": "make the wrench blue"})
	if isErr || f.last.path != "/shared/chiron/dev/requests" || f.last.body["text"] != "make the wrench blue" || !strings.Contains(out, `"status": "queued"`) {
		t.Errorf("request: %v %q %s %v", isErr, out, f.last.path, f.last.body)
	}
	before := f.last.path
	out, isErr = call(t, cs, "request_change", map[string]any{"project": "stylish", "text": "anything"})
	if !isErr || !strings.Contains(out, "may not request changes to \"stylish\"") || f.last.path != before {
		t.Errorf("request beyond the scopes: %v %q %s", isErr, out, f.last.path)
	}
}

// Each call Claude makes is one line in the log: what was asked, how long
// it took, and what went wrong, so a reply like "I can't see Chiron" can
// be checked against what the server actually did.
func TestCallsAreLogged(t *testing.T) {
	h, _ := newChironHarness(t)
	cs := h.session(t, h.token("chiron:read", "chiron:write")["access_token"].(string))
	toolNames(t, cs)
	call(t, cs, "chiron_shelf", nil)
	call(t, cs, "request_change", map[string]any{"project": "stylish", "text": "anything"})
	got := h.logged.String()
	if !regexp.MustCompile(`personal: tools/call chiron_shelf [0-9.]+[µm]?s\n`).MatchString(got) {
		t.Errorf("shelf call not logged:\n%s", got)
	}
	if !strings.Contains(got, "tools/call request_change") || !strings.Contains(got, "tool error: ") || !strings.Contains(got, "may not request changes") {
		t.Errorf("failed call not logged with its reason:\n%s", got)
	}
	if !strings.Contains(got, "personal: tools/list 5 tools ") {
		t.Errorf("tools/list not logged:\n%s", got)
	}
}

// Claude's handshake is one POST carrying initialize; the answer has to
// arrive and the stream has to close at once, or the client waits on it
// and gives the server up.
func TestInitializeAnswersAtOnce(t *testing.T) {
	h, _ := newChironHarness(t)
	tok := h.token("chiron:read")["access_token"].(string)
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"claude","version":"1"}}}`
	req, _ := http.NewRequest("POST", h.srv.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	start := time.Now()
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	took := time.Since(start)
	if err != nil || took > 2*time.Second || !strings.Contains(string(b), `"serverInfo"`) {
		t.Errorf("initialize: %v after %s, %d %s\n%s", err, took, resp.StatusCode, resp.Header.Get("Content-Type"), b)
	}
}

// A client's calls hold the sprite awake: the sprite pauses when no one
// is connected, and a paused sprite answers Claude's handshake late
// enough that Claude gives it up. One renewal a minute covers a run of
// calls; the hold runs out on its own ten minutes after the last.
func TestCallsHoldTheSpriteAwake(t *testing.T) {
	h, _ := newChironHarness(t)
	cs := h.session(t, h.token("chiron:read")["access_token"].(string))
	call(t, cs, "chiron_shelf", nil)
	call(t, cs, "chiron_shelf", nil)
	if got := strings.Join(h.keeper.asked, ";"); got != "renew mcp 10m0s" {
		t.Errorf("after a handshake and two calls in a moment: %q", got)
	}
	h.clock.t = h.clock.t.Add(2 * time.Minute)
	call(t, cs, "chiron_shelf", nil)
	if got := strings.Join(h.keeper.asked, ";"); got != "renew mcp 10m0s;renew mcp 10m0s" {
		t.Errorf("two minutes on: %q", got)
	}
}
