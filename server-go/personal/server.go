// Package personal is the MCP server on the sprite for every app of
// Matt's: one address Claude on the phone, the iPad and the Mac reaches
// through a connector, with an app's tools as a pack it registers, and
// Matt as the only person it issues tokens to (SPRITE-DEV-PLAN.md phase
// I).
package personal

import (
	"net/http"
	"time"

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
	// StateDir keeps the clients and the grants.
	StateDir string
	Packs    []Pack
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

type Server struct {
	cfg  Config
	auth *authServer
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
	a, err := newAuthServer(cfg.Issuer, cfg.Key, scopes, cfg.Now)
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
	return srv
}

// text is a tool's reply when it is words.
func text(s string) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: s}}}
}
