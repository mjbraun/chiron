// Package personal is the MCP server on the sprite for every app of
// Matt's: one address Claude on the phone, the iPad and the Mac reaches
// through a connector, with an app's tools as a pack it registers, and
// Matt as the only person it issues tokens to (SPRITE-DEV-PLAN.md phase
// I).
package personal

import (
	"context"
	"github.com/mjbraun/personal-apps/sprite/auth"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/mjbraun/personal-apps/sprite/devagent"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A Pack is one app's tools. It names the scopes it understands and adds
// to a session the tools the token's scopes allow, so Claude sees exactly
// what it may use.
type Pack interface {
	Name() string
	Scopes() []string
	Register(s *sdk.Server, has func(scope string) bool)
}

type Config struct {
	// Issuer is the public URL the gate answers on, with no path.
	Issuer string
	// Key is the gate's shared key: it authorizes the device that approves
	// a code and manages grants.
	Key string
	// Devices are the devices let in with tokens of their own; an
	// owner's device approves as the key does. Nil knows the key alone.
	Devices *auth.Store
	// StateDir keeps the clients and the grants.
	StateDir string
	Packs    []Pack
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// Log takes one line per call a client makes; the standard logger when nil.
	Log *log.Logger
	// Awake holds the sprite awake while a client is talking: the sprite
	// pauses when no one is connected, and a paused sprite answers
	// Claude's handshake late enough that Claude gives it up. Nil holds
	// nothing, which is the case off the sprite.
	Awake devagent.Keeper
	// AwakeFor is how long a call keeps the sprite awake; ten minutes when
	// zero.
	AwakeFor time.Duration
}

type Server struct {
	cfg  Config
	auth *authServer
	mu   sync.Mutex
	// held is when the sprite's hold was last renewed.
	held time.Time
}

func New(cfg Config) (*Server, error) {
	if cfg.StateDir == "" {
		return nil, errNoStore
	}
	st, err := openStore(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	var scopes []string
	for _, p := range cfg.Packs {
		scopes = append(scopes, p.Scopes()...)
	}
	a, err := newAuthServer(cfg.Issuer, auth.Guard{Key: cfg.Key, Store: cfg.Devices}, scopes, cfg.Now)
	if err != nil {
		return nil, err
	}
	a.store = st
	return &Server{cfg: cfg, auth: a}, nil
}

// Handler serves the MCP endpoint at /mcp behind a bearer token, and the
// authorization server that issues the tokens.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.auth.routes(mux)
	mcp := sdk.NewStreamableHTTPHandler(s.serverFor, &sdk.StreamableHTTPOptions{
		Stateless: true,
		// The gate hands requests on over loopback with the public Host
		// they came with, which the SDK's rebinding check would read as
		// an attack. The gate is the public face; its Host is right.
		DisableLocalhostProtection: true,
	})
	require := sdkauth.RequireBearerToken(s.auth.verify, &sdkauth.RequireBearerTokenOptions{ResourceMetadataURL: s.auth.resourceMetadataURL()})
	mux.Handle("/mcp", require(mcp))
	return mux
}

// serverFor is the MCP server a request sees: the packs' tools, as far as
// the token's scopes reach.
func (s *Server) serverFor(r *http.Request) *sdk.Server {
	info := sdkauth.TokenInfoFromContext(r.Context())
	if info == nil {
		return nil
	}
	has := func(scope string) bool {
		for _, sc := range info.Scopes {
			if sc == scope {
				return true
			}
		}
		return false
	}
	srv := sdk.NewServer(&sdk.Implementation{Name: "personal", Title: "Matt's apps", Version: "1"}, &sdk.ServerOptions{
		Instructions: "Matt's own apps, on his sprite. Chiron is his bookshelf: primers and books written for him, pages he saved, and the comments he left. A change to one of the apps is asked for with request_change.",
	})
	for _, p := range s.cfg.Packs {
		p.Register(srv, has)
	}
	srv.AddReceivingMiddleware(logged(s.cfg.Log), s.kept)
	return srv
}

// The hold a client's calls keep on the sprite, renewed at most once a
// minute so a run of calls costs one request to the runtime.
const (
	awakeFor   = 10 * time.Minute
	awakeEvery = time.Minute
)

// kept renews the sprite's hold on the way in to every call.
func (s *Server) kept(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		s.stayAwake()
		return next(ctx, method, req)
	}
}

func (s *Server) stayAwake() {
	if s.cfg.Awake == nil {
		return
	}
	now := s.now()
	s.mu.Lock()
	due := s.held.IsZero() || now.Sub(s.held) >= awakeEvery
	if due {
		s.held = now
	}
	s.mu.Unlock()
	if !due {
		return
	}
	for_ := s.cfg.AwakeFor
	if for_ <= 0 {
		for_ = awakeFor
	}
	if err := s.cfg.Awake.Renew("mcp", for_); err != nil {
		s.log().Printf("personal: keeping the sprite awake: %v", err)
	}
}

func (s *Server) now() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now()
	}
	return time.Now()
}

func (s *Server) log() *log.Logger {
	if s.cfg.Log != nil {
		return s.cfg.Log
	}
	return log.Default()
}

// logged writes one line per call: the method (and the tool), how long it
// took, and the error if there was one, from the transport or the tool.
func logged(l *log.Logger) sdk.Middleware {
	if l == nil {
		l = log.Default()
	}
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			start := time.Now()
			res, err := next(ctx, method, req)
			what := method
			if c, ok := req.(*sdk.CallToolRequest); ok && c.Params != nil {
				what += " " + c.Params.Name
			}
			took := time.Since(start).Round(time.Millisecond)
			switch r, _ := res.(*sdk.CallToolResult); {
			case err != nil:
				l.Printf("personal: %s %s: %v", what, took, err)
			case r != nil && r.IsError:
				l.Printf("personal: %s %s: tool error: %s", what, took, clip(said(r), 200))
			default:
				if lt, ok := res.(*sdk.ListToolsResult); ok {
					what += " " + strconv.Itoa(len(lt.Tools)) + " tools"
				}
				l.Printf("personal: %s %s", what, took)
			}
			return res, err
		}
	}
}

// said is the text of a tool's answer, for the log.
func said(r *sdk.CallToolResult) string {
	var b []byte
	for _, c := range r.Content {
		if t, ok := c.(*sdk.TextContent); ok {
			b = append(b, t.Text...)
		}
	}
	return string(b)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// text is a tool's reply when it is words.
func text(s string) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: s}}}
}
