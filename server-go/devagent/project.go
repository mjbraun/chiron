package devagent

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Project is one app whose change requests this sprite takes
// (SPRITE-DEV-PLAN.md phase H): where its checkout is, what proves a
// change on the sprite and on the build Mac, and what its brief says.
// The server reads the same entries to know which projects it serves.
type Project struct {
	// Repo is the checkout main lives in, on the sprite.
	Repo string `yaml:"repo"`
	// Test runs in the worktree on the sprite before anything else;
	// empty when every test the project has needs a Mac.
	Test string `yaml:"test"`
	// Deploy runs in Repo after the merge when a changed path starts with
	// one of DeployPaths; empty for a project with no server.
	Deploy      string   `yaml:"deploy"`
	DeployPaths []string `yaml:"deploy_paths"`
	// AppPaths are the paths whose change means the app is to be built
	// on the Mac, which verifies the change before it is merged.
	AppPaths []string `yaml:"app_paths"`
	Brief    Brief    `yaml:"brief"`
}

// Brief is what the agent's prompt says about a project.
type Brief struct {
	// Name is how the project is called to the agent and to Matt.
	Name string `yaml:"name"`
	// ReadFirst names the files the agent reads before it starts.
	ReadFirst []string `yaml:"read_first"`
	// QuickCheck says what to run for a quick check of the part touched,
	// short of the whole suite.
	QuickCheck string `yaml:"quick_check"`
}

// LoadProjects reads the projects from the server's config file: the
// agent and the server agree on them by reading the same file.
func LoadProjects(configPath string) (map[string]Project, error) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}
	var c struct {
		Projects map[string]Project `yaml:"projects"`
	}
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	if len(c.Projects) == 0 {
		return nil, fmt.Errorf("%s names no projects", configPath)
	}
	for name, p := range c.Projects {
		if err := p.check(name); err != nil {
			return nil, err
		}
	}
	return c.Projects, nil
}

func (p Project) check(name string) error {
	if !ValidProjectName(name) {
		return fmt.Errorf("project %q: a name is letters, digits, dots, hyphens and underscores", name)
	}
	if p.Repo == "" {
		return fmt.Errorf("project %s: repo is where its checkout is", name)
	}
	if p.Brief.Name == "" {
		return fmt.Errorf("project %s: brief.name is what it is called", name)
	}
	if p.Deploy == "" && len(p.DeployPaths) > 0 {
		return fmt.Errorf("project %s: deploy_paths without a deploy command", name)
	}
	return nil
}

// ValidProjectName says whether a name can be a path segment and a word in
// a route: the same rule the build Mac's runner applies.
func ValidProjectName(name string) bool {
	if name == "" || name == "latest" {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case i > 0 && (r == '.' || r == '-' || r == '_'):
		default:
			return false
		}
	}
	return true
}

// ProjectNames is the projects in a fixed order.
func ProjectNames(projects map[string]Project) []string {
	names := make([]string, 0, len(projects))
	for n := range projects {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// words splits a configured command on spaces: a name and its
// arguments, run directly, never through a shell.
func words(command string) (string, []string) {
	f := strings.Fields(command)
	if len(f) == 0 {
		return "", nil
	}
	return f[0], f[1:]
}
