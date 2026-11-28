package gate

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/mjbraun/chiron/server/auth"
)

// echoListener stands in for sshd: whatever arrives on a connection comes
// straight back.
func echoListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	return ln.Addr().String()
}

func newGate(t *testing.T, upstream string) *httptest.Server {
	t.Helper()
	up, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(Config{Key: "k1", Upstream: up, SSHAddr: echoListener(t)}))
	t.Cleanup(srv.Close)
	return srv
}

func wsURL(srv *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + path
}

func TestSSHRefusesWithoutKey(t *testing.T) {
	srv := newGate(t, "http://127.0.0.1:1")
	// The key in the URL is refused too: it would land in the proxy's log.
	for _, auth := range []string{"", "Bearer wrong", "?token=k1"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		opts := &websocket.DialOptions{HTTPHeader: http.Header{}}
		u := wsURL(srv, "/ssh")
		switch {
		case strings.HasPrefix(auth, "?"):
			u += auth
		case auth != "":
			opts.HTTPHeader.Set("Authorization", auth)
		}
		_, resp, err := websocket.Dial(ctx, u, opts)
		if err == nil {
			t.Fatalf("auth %q: dial succeeded", auth)
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("auth %q: want 401, got %v", auth, resp)
		}
	}
}

func TestSSHPipesBytesToTarget(t *testing.T) {
	srv := newGate(t, "http://127.0.0.1:1")
	{
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		opts := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer k1"}}}
		c, _, err := websocket.Dial(ctx, wsURL(srv, "/ssh"), opts)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		conn := websocket.NetConn(ctx, c, websocket.MessageBinary)
		// Two writes, so framing on the way through is exercised.
		if _, err := conn.Write([]byte("SSH-2.0-test\r\n")); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write([]byte("more\n")); err != nil {
			t.Fatal(err)
		}
		r := bufio.NewReader(conn)
		for _, want := range []string{"SSH-2.0-test\r\n", "more\n"} {
			got, err := r.ReadString('\n')
			if err != nil || got != want {
				t.Fatalf("got %q, %v; want %q", got, err, want)
			}
		}
		conn.Close()
	}
}

func TestSSHClosesWhenTargetCloses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.Write([]byte("bye\n"))
			c.Close()
		}
	}()
	up, _ := url.Parse("http://127.0.0.1:1")
	srv := httptest.NewServer(Handler(Config{Key: "k1", Upstream: up, SSHAddr: ln.Addr().String()}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, wsURL(srv, "/ssh"), &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer k1"}}})
	if err != nil {
		t.Fatal(err)
	}
	conn := websocket.NetConn(ctx, c, websocket.MessageBinary)
	all, err := io.ReadAll(conn)
	if string(all) != "bye\n" {
		t.Fatalf("got %q, %v", all, err)
	}
}

func TestOtherPathsProxyToUpstream(t *testing.T) {
	var gotPath, gotAuth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTeapot)
		io.WriteString(w, `{"ok":true}`)
	}))
	defer up.Close()
	srv := newGate(t, up.URL)

	req, _ := http.NewRequest("GET", srv.URL+"/subjects?x=1", nil)
	req.Header.Set("Authorization", "Bearer k1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusTeapot || string(body) != `{"ok":true}` {
		t.Fatalf("got %d %q", resp.StatusCode, body)
	}
	if gotPath != "/subjects?x=1" || gotAuth != "Bearer k1" {
		t.Fatalf("upstream saw %q %q", gotPath, gotAuth)
	}
	if resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("content type not passed through: %v", resp.Header)
	}
}

func TestUpstreamDownIsBadGateway(t *testing.T) {
	srv := newGate(t, "http://127.0.0.1:1")
	resp, err := http.Get(srv.URL + "/ping")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestSSHWithoutUpgradeIsRejected(t *testing.T) {
	srv := newGate(t, "http://127.0.0.1:1")
	resp, err := http.Get(srv.URL + "/ssh?token=k1")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("plain GET on /ssh got %d", resp.StatusCode)
	}
}

// The MCP server and its authorization server answer under /mcp, /oauth
// and /.well-known; the book keeps everything else.
// getWithKey fetches a URL as a client with the shared key does; the gate
// lets the MCP routes through to their own server's check regardless.
func getWithKey(t *testing.T, u string) []byte {
	t.Helper()
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("Authorization", "Bearer k1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return b
}

func TestMCPRoutesGoToTheMCPServer(t *testing.T) {
	book := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "book "+r.URL.Path) }))
	t.Cleanup(book.Close)
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "mcp "+r.URL.Path+" "+r.Host) }))
	t.Cleanup(mcp.Close)
	bookURL, _ := url.Parse(book.URL)
	mcpURL, _ := url.Parse(mcp.URL)
	srv := httptest.NewServer(Handler(Config{Key: "k1", Upstream: bookURL, MCP: mcpURL, SSHAddr: echoListener(t)}))
	t.Cleanup(srv.Close)
	gateHost := strings.TrimPrefix(srv.URL, "http://")
	for path, want := range map[string]string{
		"/ping":                 "book /ping",
		"/builds/chiron/latest": "book /builds/chiron/latest",
		"/mcp":                  "mcp /mcp " + gateHost,
		"/oauth/authorize":      "mcp /oauth/authorize " + gateHost,
		"/oauth/authorize/abc":  "mcp /oauth/authorize/abc " + gateHost,
		"/.well-known/oauth-authorization-server":   "mcp /.well-known/oauth-authorization-server " + gateHost,
		"/.well-known/oauth-protected-resource/mcp": "mcp /.well-known/oauth-protected-resource/mcp " + gateHost,
	} {
		b := getWithKey(t, srv.URL+path)
		if string(b) != want {
			t.Errorf("%s: got %q, want %q", path, b, want)
		}
	}

	// With no MCP server configured the book answers for everything, as
	// before there was one.
	plain := httptest.NewServer(Handler(Config{Key: "k1", Upstream: bookURL, SSHAddr: echoListener(t)}))
	t.Cleanup(plain.Close)
	b := getWithKey(t, plain.URL+"/mcp")
	if string(b) != "book /mcp" {
		t.Errorf("without an MCP server: %q", b)
	}
}

func TestMCPRequestsAreLogged(t *testing.T) {
	book := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "book") }))
	t.Cleanup(book.Close)
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="x"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	t.Cleanup(mcp.Close)
	bookURL, _ := url.Parse(book.URL)
	mcpURL, _ := url.Parse(mcp.URL)
	var logged bytes.Buffer
	srv := httptest.NewServer(Handler(Config{Key: "k1", Upstream: bookURL, MCP: mcpURL, SSHAddr: echoListener(t),
		Log: log.New(&logged, "", 0)}))
	t.Cleanup(srv.Close)

	resp, err := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, err := http.Get(srv.URL + "/ping"); err != nil {
		t.Fatal(err)
	}
	// What a client asked of the MCP server and what it got, so a connector
	// that refuses the server can be followed; the book's own traffic is
	// the book's business.
	if got := logged.String(); !strings.Contains(got, "POST /mcp 401") {
		t.Errorf("log:\n%s", got)
	}
	if strings.Contains(logged.String(), "/ping") {
		t.Errorf("the book's requests are logged:\n%s", logged.String())
	}
}

func TestBookNeedsTheKey(t *testing.T) {
	var gotPath string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusTeapot)
	}))
	defer up.Close()
	srv := newGate(t, up.URL)
	token := strings.Repeat("ab", 32)

	cases := []struct {
		name, path, auth string
		want             int
	}{
		{"no key", "/subjects", "", http.StatusUnauthorized},
		{"wrong key", "/subjects", "Bearer k2", http.StatusUnauthorized},
		{"key in the URL", "/subjects?token=k1", "", http.StatusUnauthorized},
		{"the key", "/subjects", "Bearer k1", http.StatusTeapot},
		{"ping is open", "/ping", "", http.StatusTeapot},
		{"an installer's file is open", "/builds/chiron/" + token + "/manifest.plist", "", http.StatusTeapot},
		{"the install page is open", "/builds/stylish/" + token + "/install", "", http.StatusTeapot},
		{"the rest of builds is not", "/builds/chiron/latest", "", http.StatusUnauthorized},
	}
	for _, c := range cases {
		gotPath = ""
		req, _ := http.NewRequest("GET", srv.URL+c.path, nil)
		if c.auth != "" {
			req.Header.Set("Authorization", c.auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s: got %d %q want %d", c.name, resp.StatusCode, body, c.want)
		}
		// A refused request never reaches the book.
		if c.want == http.StatusUnauthorized && gotPath != "" {
			t.Errorf("%s: upstream saw %q", c.name, gotPath)
		}
		if c.want == http.StatusUnauthorized && !strings.Contains(string(body), "unauthorized") {
			t.Errorf("%s: body %q", c.name, body)
		}
	}
}

// A device's own token opens the gate for what its scopes reach: an
// owner's the book and the tunnel, a member's its project's requests.
func TestDevicesComeThroughTheGateByTheirScopes(t *testing.T) {
	book := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "book "+r.URL.Path) }))
	t.Cleanup(book.Close)
	bookURL, _ := url.Parse(book.URL)
	devices := auth.OpenStore(t.TempDir())
	owner, _, _ := devices.Issue("matt", "iPad", "chiron", []string{auth.ScopeOwner})
	member, md, _ := devices.Issue("Anna", "iPhone", "stylish", []string{auth.RequestScope("stylish")})
	srv := httptest.NewServer(Handler(Config{Key: "k1", Devices: devices, Upstream: bookURL, SSHAddr: echoListener(t)}))
	t.Cleanup(srv.Close)

	status := func(method, path, bearer string) int {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, c := range []struct {
		name, method, path, bearer string
		want                       int
	}{
		{"owner, the book", "GET", "/subjects", owner, 200},
		{"member, their requests", "POST", "/dev/stylish/requests", member, 200},
		{"member, the book", "GET", "/subjects", member, 403},
		{"member, the tunnel", "GET", "/ssh", member, 403},
		{"stranger, the tunnel", "GET", "/ssh", "dev_" + strings.Repeat("0", 64), 401},
		{"an invite is traded with no key", "POST", "/auth/enrol", "", 200},
	} {
		if got := status(c.method, c.path, c.bearer); got != c.want {
			t.Errorf("%s: %d want %d", c.name, got, c.want)
		}
	}
	// The owner gets as far as the WebSocket handshake, which a plain GET is not.
	if got := status("GET", "/ssh", owner); got == 401 || got == 403 {
		t.Errorf("owner at the tunnel: %d", got)
	}
	devices.Revoke(md.ID)
	if got := status("POST", "/dev/stylish/requests", member); got != 401 {
		t.Errorf("a revoked device: %d", got)
	}
}
