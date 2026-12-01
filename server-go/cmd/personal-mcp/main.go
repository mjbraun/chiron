// Command personal-mcp is the MCP server for Matt's apps on the sprite,
// behind the gate: Claude on any of his devices reaches his bookshelf and
// files change requests through it (SPRITE-DEV-PLAN.md phase I). It is
// its own authorization server; Matt approves a client's code in an app
// that holds the gate's key.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mjbraun/chiron/server/bookclient"
	"github.com/mjbraun/chiron/server/personal"
	"github.com/mjbraun/personal-apps/sprite/auth"
	"github.com/mjbraun/personal-apps/sprite/devagent"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8083", "listen address, on loopback behind the gate")
	issuer := flag.String("issuer", "", "the public URL the gate answers on, with no path")
	book := flag.String("book", "http://127.0.0.1:8081", "the book server")
	shared := flag.String("shared", "http://127.0.0.1:8082", "the sprite's shared server, which takes the apps' change requests")
	apps := flag.String("apps", "", "the sprite's apps.yaml, for the apps a change can be requested of")
	state := flag.String("state", "", "where clients and grants are kept")
	authDir := flag.String("auth", "", "where the shared server keeps the devices it has let in; empty knows the key alone")
	spriteAPI := flag.String("sprite-api", "/.sprite/api.sock", "the sprite runtime's API, which holds the sprite awake while a client is talking")
	flag.Parse()
	if *issuer == "" || *state == "" {
		log.Fatal("-issuer and -state are required")
	}
	// The gate's key: the book server takes it, and so does the device
	// that approves a code.
	key := strings.TrimSpace(os.Getenv("CHIRON_AUTH_TOKEN"))
	if key == "" {
		log.Fatal("CHIRON_AUTH_TOKEN is required")
	}
	var projects []string
	if *apps != "" {
		ps, err := devagent.LoadApps(*apps)
		if err != nil {
			log.Fatalf("apps: %v", err)
		}
		projects = devagent.ProjectNames(ps)
	}
	client := &bookclient.Client{URL: strings.TrimRight(*book, "/"), Shared: strings.TrimRight(*shared, "/"), Key: key, HTTP: &http.Client{Timeout: 5 * time.Minute}, Patience: 10 * time.Second,
		Log: func(format string, args ...any) { log.Printf("book: "+format, args...) }}
	cfg := personal.Config{
		Issuer: strings.TrimRight(*issuer, "/"), Key: key, StateDir: *state,
		Packs: []personal.Pack{personal.ChironPack{Book: client}, personal.RequestsPack{Book: client, Projects: projects}},
	}
	if *authDir != "" {
		cfg.Devices = auth.OpenStore(*authDir)
	}
	// On a sprite the runtime's API holds it awake while a client is
	// talking; nothing else keeps it from pausing between Claude's calls.
	if _, err := os.Stat(*spriteAPI); err == nil {
		cfg.Awake = devagent.SpriteTasks{Socket: *spriteAPI}
	}
	srv, err := personal.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: *listen, Handler: srv.Handler(), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		log.Printf("personal-mcp on %s as %s: projects %s", *listen, *issuer, strings.Join(projects, ", "))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server.Shutdown(ctx)
}
