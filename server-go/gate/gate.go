// Package gate is the front door on the sprite's one public port. It owns
// :8080, tunnels SSH over a WebSocket at /ssh, hands /mcp and the OAuth
// routes to the MCP server, and reverse-proxies every other request to
// the book server, each with the shared key. It carries no book logic, so a bad book deploy never
// takes the way in down with it, and it changes rarely.
package gate

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/coder/websocket"

	"github.com/mjbraun/chiron/server/auth"
)

type Config struct {
	// Key is the shared client key, the same one the book server checks.
	// It opens the tunnel; sshd then demands an SSH key of its own.
	Key string
	// Devices are the devices let in with tokens of their own, as the
	// book server keeps them; nil knows the key alone.
	Devices *auth.Store
	// Upstream is the book server, on loopback.
	Upstream *url.URL
	// MCP is the MCP server for Matt's apps, on loopback; it answers /mcp,
	// /oauth/ and /.well-known/. Nil sends those to the book too.
	MCP *url.URL
	// SSHAddr is where sshd listens, on loopback.
	SSHAddr string
	// Log takes one line per request the MCP server answers, so a
	// connector that will not take the server can be followed from here.
	// Nil is the standard logger.
	Log *log.Logger
}

// The largest frame a client may send. io.Copy on the far side writes in
// 32 KiB pieces, so the default 32 KiB limit sat exactly on the edge.
const readLimit = 1 << 20

func Handler(cfg Config) http.Handler {
	mux := http.NewServeMux()
	guard := auth.Guard{Key: cfg.Key, Store: cfg.Devices}
	mux.Handle("/ssh", keyed(guard, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tunnel(w, r, cfg.SSHAddr)
	})))
	proxy := httputil.NewSingleHostReverseProxy(cfg.Upstream)
	proxy.ErrorLog = log.Default()
	mux.Handle("/", keyed(guard, proxy))
	if cfg.MCP != nil {
		mcp := httputil.NewSingleHostReverseProxy(cfg.MCP)
		mcp.ErrorLog = log.Default()
		l := cfg.Log
		if l == nil {
			l = log.Default()
		}
		for _, p := range []string{"/mcp", "/oauth/", "/.well-known/"} {
			mux.Handle(p, logged(l, mcp))
		}
	}
	return mux
}

// keyed lets a request through only for the root key or a device whose
// scopes reach it, by the book's own rule, so the book is closed here
// even if its own copy of the key is ever missing, and the tunnel is an
// owner's alone. The answer has the book's shape.
func keyed(guard auth.Guard, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, code := guard.Check(r); code != 0 {
			detail := "unauthorized"
			if code == http.StatusForbidden {
				detail = "this device is not let in here"
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			io.WriteString(w, `{"detail":"`+detail+`"}`+"\n")
			return
		}
		h.ServeHTTP(w, r)
	})
}

// logged writes what was asked and what was answered, once the answer is
// done. The body is not read: a token lives in it.
func logged(l *log.Logger, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		h.ServeHTTP(sw, r)
		// The sprite's proxy names the caller in Sprite-Client-IP; the
		// remote address is the proxy's own connection, which tells
		// whether one connection carried several requests.
		l.Printf("gate: mcp %s %s %d %s from %s via %s %q", r.Method, r.URL.RequestURI(), sw.status,
			time.Since(start).Round(time.Millisecond), r.Header.Get("Sprite-Client-IP"), r.RemoteAddr, r.UserAgent())
	})
}

// statusWriter remembers the status for the log. Unwrap lets the proxy
// flush through it for a streamed answer.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// tunnel pipes a WebSocket to sshd until either side closes. The target is
// fixed by configuration; nothing in the request chooses where bytes go.
func tunnel(w http.ResponseWriter, r *http.Request, target string) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// The clients are chiron-dev and the iPad app, not browsers, so
		// there is no origin to check.
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		// Accept has already written the 4xx.
		return
	}
	ws.SetReadLimit(readLimit)

	sshConn, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		log.Printf("gate: sshd at %s: %v", target, err)
		ws.Close(websocket.StatusInternalError, "sshd unreachable")
		return
	}
	defer sshConn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	wsConn := websocket.NetConn(ctx, ws, websocket.MessageBinary)

	done := make(chan struct{}, 2)
	go func() { io.Copy(sshConn, wsConn); done <- struct{}{} }()
	go func() { io.Copy(wsConn, sshConn); done <- struct{}{} }()
	<-done
	// One direction ended; closing both sides unblocks the other copy.
	sshConn.Close()
	ws.Close(websocket.StatusNormalClosure, "")
}
