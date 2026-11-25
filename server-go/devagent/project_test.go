package devagent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The projects come from the server's own config file, so the agent and
// the server cannot disagree about which there are.
func TestProjectsComeFromTheServerConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(path, []byte(`
subjects: []
projects:
  chiron:
    repo: /home/sprite/src/chiron
    test: make test
    deploy: make deploy
    deploy_paths: [server-go/, corpus/]
    app_paths: [ipad-app/]
    brief:
      name: Chiron
      read_first: [CLAUDE.md, LESSONS.md]
      quick_check: go test ./<package>
  stylish:
    repo: /home/sprite/src/stylish
    app_paths: [Stylish/, StylishCore/, project.yml]
    brief:
      name: Stylish
      read_first: [README.md]
`), 0o644)
	ps, err := LoadProjects(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := ProjectNames(ps); strings.Join(got, ",") != "chiron,stylish" {
		t.Errorf("names %v", got)
	}
	c := ps["chiron"]
	if c.Repo != "/home/sprite/src/chiron" || c.Test != "make test" || c.Deploy != "make deploy" || len(c.DeployPaths) != 2 || c.Brief.Name != "Chiron" || len(c.Brief.ReadFirst) != 2 {
		t.Errorf("chiron = %+v", c)
	}
	s := ps["stylish"]
	if s.Test != "" || s.Deploy != "" || s.Brief.Name != "Stylish" || len(s.AppPaths) != 3 {
		t.Errorf("stylish = %+v", s)
	}

	// A config without projects, or with a bad one, is refused plainly.
	for name, body := range map[string]string{
		"none":         "subjects: []\n",
		"no repo":      "projects:\n  x:\n    brief: {name: X}\n",
		"no name":      "projects:\n  x:\n    repo: /r\n",
		"bad name":     "projects:\n  ../x:\n    repo: /r\n    brief: {name: X}\n",
		"latest":       "projects:\n  latest:\n    repo: /r\n    brief: {name: X}\n",
		"paths no cmd": "projects:\n  x:\n    repo: /r\n    deploy_paths: [a/]\n    brief: {name: X}\n",
	} {
		os.WriteFile(path, []byte(body), 0o644)
		if _, err := LoadProjects(path); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A configured command runs as a name and arguments, never through a shell.
func TestACommandIsWordsNotAShell(t *testing.T) {
	name, args := words("  scripts/sim-run.sh fast ChironTests ")
	if name != "scripts/sim-run.sh" || strings.Join(args, " ") != "fast ChironTests" {
		t.Errorf("%q %v", name, args)
	}
	if name, args := words(""); name != "" || args != nil {
		t.Errorf("empty: %q %v", name, args)
	}
}
