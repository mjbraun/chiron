// chiron-dev-agent drains the apps' change requests on the sprite
// (SPRITE-DEV-PLAN.md phases G and H): a sprite-env service that takes
// one request at a time, from whichever project's queue has the oldest,
// and sees it through to a commit, a build on the Mac, a deploy.
//
//	chiron-dev-agent -config ~/chiron/server/config.yaml -served ~/chiron [-mac macbook] [-once]
package main

import (
	"flag"
	"github.com/mjbraun/personal-apps/sprite/claudecli"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mjbraun/personal-apps/sprite/devagent"
)

func main() {
	home, _ := os.UserHomeDir()
	config := flag.String("config", filepath.Join(home, "chiron", "server", "config.yaml"), "the server's config, whose projects: this agent serves")
	work := flag.String("work", filepath.Join(home, "src", "work"), "where request worktrees go, a directory per project")
	served := flag.String("served", filepath.Join(home, "chiron"), "the deployed tree (state/requests/<project>, builds/<project>)")
	mac := flag.String("mac", "macbook", "the ssh host the build Mac answers as; empty for no Mac")
	model := flag.String("model", "", "the model Claude Code works with (the newest Fable when empty)")
	every := flag.Duration("every", 10*time.Second, "how often to look for a request")
	once := flag.Bool("once", false, "take one request, or none, and exit")
	spriteAPI := flag.String("sprite-api", "/.sprite/api.sock", "the sprite runtime's API, which holds the sprite awake")
	flag.Parse()

	projects, err := devagent.LoadProjects(*config)
	if err != nil {
		log.Fatalf("chiron-dev-agent: %v", err)
	}
	a := &devagent.Agent{
		Projects: projects, Work: *work,
		RequestsDir: filepath.Join(*served, "state", "requests"),
		BuildsDir:   filepath.Join(*served, "builds"),
		Mac:         *mac,
		Model:       *model, Models: claudecli.NewLatest(), Exec: devagent.Shell{},
	}
	// On a sprite the runtime's API holds it awake while a request runs.
	if _, err := os.Stat(*spriteAPI); err == nil {
		a.Awake = devagent.SpriteTasks{Socket: *spriteAPI}
	}
	os.MkdirAll(*work, 0o755)
	on := a.Model
	if on == "" {
		on = "the newest Fable"
	}
	log.Printf("chiron-dev-agent: projects %s, requests in %s, builds in %s, Mac %q, %s",
		strings.Join(devagent.ProjectNames(projects), ", "), a.RequestsDir, a.BuildsDir, a.Mac, on)
	for {
		took, err := a.Once()
		if err != nil {
			log.Printf("requests: %v", err)
		}
		if *once {
			return
		}
		if !took {
			time.Sleep(*every)
		}
	}
}
