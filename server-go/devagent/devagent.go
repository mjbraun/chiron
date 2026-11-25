// Package devagent is the development agent on the sprite
// (SPRITE-DEV-PLAN.md phases G and H): it takes change requests from the
// queues of every project it serves, one at a time, has Claude Code make
// the change in a worktree off main, runs the project's tests on the
// sprite, has the build Mac build and test the app when the app changed,
// moves main, deploys the server if it changed, brings the build over,
// and writes every step back on the request for the app to show.
package devagent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mjbraun/chiron/server/devreq"
	"github.com/mjbraun/chiron/server/llm"
)

// Exec runs commands: the real one shells out, a test scripts answers.
type Exec interface {
	Run(dir, name string, args ...string) (string, error)
	Stream(dir, name string, args []string, onLine func(string)) error
	Save(dir, path, name string, args ...string) error
}

type Agent struct {
	// Projects are the apps whose requests this agent takes.
	Projects map[string]Project
	// Work is where worktrees go (<Work>/<project>/<id>); RequestsDir
	// and BuildsDir are the roots the server reads, a directory per
	// project under each.
	Work, RequestsDir, BuildsDir string
	// Mac is the ssh host the build Mac answers as, whose runner takes
	// build and fetch for a project; empty means no Mac, and an app
	// change cannot be verified or built.
	Mac string
	// Model, when set, is what Claude Code runs on; otherwise what
	// Models finds (the newest Fable), or the build's own model.
	Model  string
	Models Models
	Exec   Exec
	// Awake holds the sprite awake while a request is worked; nil holds
	// nothing. RenewEvery is how often the hold is renewed (five minutes
	// when zero).
	Awake      Keeper
	RenewEvery time.Duration

	stores map[string]*devreq.Store
}

// Models finds the model to run on; llm.Latest is one.
type Models interface {
	Model() string
}

func (a *Agent) model() string {
	if a.Model != "" {
		return a.Model
	}
	if a.Models != nil {
		return a.Models.Model()
	}
	return llm.BookModel
}

// Store is a project's request queue, under RequestsDir.
func (a *Agent) Store(project string) *devreq.Store {
	if a.stores == nil {
		a.stores = map[string]*devreq.Store{}
	}
	if s, ok := a.stores[project]; ok {
		return s
	}
	s := devreq.Open(filepath.Join(a.RequestsDir, project))
	a.stores[project] = s
	return s
}

// Once takes the oldest queued request of any project and sees it
// through. It reports whether there was one; a request's own failure is
// recorded on it, not returned.
func (a *Agent) Once() (bool, error) {
	var (
		oldest  *devreq.Request
		project string
	)
	for _, name := range ProjectNames(a.Projects) {
		r, err := a.Store(name).NextQueued()
		if err != nil {
			return false, fmt.Errorf("%s: %w", name, err)
		}
		if r != nil && (oldest == nil || r.CreatedAt.Before(oldest.CreatedAt)) {
			oldest, project = r, name
		}
	}
	if oldest == nil {
		return false, nil
	}
	a.handle(project, oldest)
	return true, nil
}

// A build the Mac made of a request's branch, as its build.json says.
type macBuild struct {
	ID      string   `json:"id"`
	Token   string   `json:"token"`
	Status  string   `json:"status"`
	Reason  string   `json:"reason"`
	Version string   `json:"version"`
	Number  int      `json:"build"`
	Files   []string `json:"files"`
}

func (b *macBuild) build() *devreq.Build {
	return &devreq.Build{Version: b.Version, Number: b.Number, Token: b.Token}
}

func (a *Agent) handle(project string, r *devreq.Request) {
	p := a.Projects[project]
	store := a.Store(project)
	say := func(format string, args ...any) {
		r.Say(fmt.Sprintf(format, args...))
		store.Save(r)
	}
	fail := func(reason string) {
		r.Status = devreq.Failed
		r.Reason = reason
		say("failed: %s", firstLine(reason))
	}
	defer a.keepAwake(project, r.ID)()
	branch := "req/" + r.ID
	wt := filepath.Join(a.Work, project, r.ID)
	git := func(dir string, args ...string) (string, error) {
		return a.Exec.Run(dir, "git", append([]string{"-C", dir}, args...)...)
	}

	r.Status = devreq.Working
	store.Save(r)
	// A request that stopped to ask comes back to the worktree it left.
	if _, err := os.Stat(wt); err == nil {
		say("back on %s with the answer", branch)
	} else {
		os.MkdirAll(filepath.Dir(wt), 0o755)
		if out, err := git(p.Repo, "worktree", "add", "-B", branch, wt, "main"); err != nil {
			fail("worktree: " + out)
			return
		}
		say("working on %s", branch)
	}

	// Claude Code, its words as they come; the result is its summary.
	claude := func(brief string) error {
		return a.Exec.Stream(wt, "claude", []string{
			"-p", brief, "--model", a.model(), "--dangerously-skip-permissions",
			"--output-format", "stream-json", "--verbose",
		}, func(line string) {
			var ev struct {
				Type    string `json:"type"`
				Result  string `json:"result"`
				Message struct {
					Content []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"message"`
			}
			if json.Unmarshal([]byte(line), &ev) != nil {
				return
			}
			switch ev.Type {
			case "assistant":
				for _, c := range ev.Message.Content {
					if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
						say("%s", clip(strings.TrimSpace(c.Text), 400))
					}
				}
			case "result":
				r.Summary = strings.TrimSpace(ev.Result)
				store.Save(r)
			}
		})
	}
	if err := claude(a.prompt(p, store, r, "")); err != nil {
		fail("claude: " + err.Error())
		return
	}
	// It stopped to ask: the request waits on Matt, worktree and all.
	if q := question(r.Summary); q != "" {
		r.Status = devreq.Waiting
		r.Question = q
		say("asking: %s", clip(q, 400))
		return
	}

	// Whatever it left uncommitted is committed on its behalf.
	commitLeftovers := func() {
		if out, _ := git(wt, "status", "--porcelain"); strings.TrimSpace(out) != "" {
			git(wt, "add", "-A")
			git(wt, "commit", "-q", "-m", "Request "+r.ID+": work the agent left uncommitted")
		}
	}
	commitLeftovers()
	commits, _ := git(wt, "log", "--oneline", "main.."+branch)
	if strings.TrimSpace(commits) == "" {
		// A question answered is the request done; a worktree with
		// nothing in it is not kept for a person.
		if ans := answer(r.Summary); ans != "" {
			r.Status = devreq.Answered
			r.Summary = ans
			git(p.Repo, "worktree", "remove", "--force", wt)
			git(p.Repo, "branch", "-D", branch)
			say("answered, with no change to make")
			return
		}
		fail("the agent made no change")
		return
	}
	say("%d commit(s)", len(strings.Split(strings.TrimSpace(commits), "\n")))
	changed, _ := git(wt, "diff", "--name-only", "main.."+branch)

	// The sprite's own tests, when the project has any that run here.
	spriteTests := func() (string, bool) {
		if p.Test == "" {
			return "", true
		}
		r.Status = devreq.Testing
		say("running the suite")
		name, args := words(p.Test)
		if out, err := a.Exec.Run(wt, name, args...); err != nil {
			return out, false
		}
		return "", true
	}
	if out, ok := spriteTests(); !ok {
		fail("the suite failed:\n" + tail(out, 30))
		return
	}

	// The app changed: the Mac builds and tests the branch before it is
	// merged, since the sprite cannot compile it. Red comes back to
	// Claude Code once, with the Mac's words; red again fails the
	// request with the worktree kept.
	var built *macBuild
	if touches(changed, p.AppPaths...) {
		if a.Mac == "" {
			fail("the app changed and no build Mac is configured to verify it")
			return
		}
		r.Status = devreq.Building
		for attempt := 1; ; attempt++ {
			say("building %s on the Mac", branch)
			b, report, err := a.macBuild(p, project, branch)
			if err != nil {
				fail(err.Error())
				return
			}
			if b != nil {
				built = b
				say("the Mac built %s (%d)", b.Version, b.Number)
				break
			}
			if attempt == 2 {
				fail("the build failed again:\n" + report)
				return
			}
			say("the build failed; back to the agent with the Mac's report")
			r.Status = devreq.Working
			if err := claude(a.prompt(p, store, r, report)); err != nil {
				fail("claude: " + err.Error())
				return
			}
			commitLeftovers()
			if out, ok := spriteTests(); !ok {
				fail("the suite failed after the fix:\n" + tail(out, 30))
				return
			}
			changed, _ = git(wt, "diff", "--name-only", "main.."+branch)
			r.Status = devreq.Building
		}
	}

	if out, err := git(p.Repo, "merge", "--ff-only", branch); err != nil {
		fail("main would not fast-forward: " + out)
		return
	}
	head, _ := git(p.Repo, "rev-parse", "--short", "HEAD")
	r.Commit = strings.TrimSpace(head)
	say("main is now %s", r.Commit)

	// Main has the change; the worktree has done its work.
	git(p.Repo, "worktree", "remove", "--force", wt)
	git(p.Repo, "branch", "-D", branch)

	// From here a step that does not finish is not the change's failure:
	// the request is merged, waiting on that step, and the next request
	// that gets through it carries this one along.
	merged := func(pending, reason string) {
		r.Status = devreq.Merged
		r.Pending = pending
		r.Reason = reason
		say("merged; the %s is pending: %s", pending, firstLine(reason))
	}
	r.Status = devreq.Building
	if p.Deploy != "" && touches(changed, p.DeployPaths...) {
		say("deploying the server")
		name, args := words(p.Deploy)
		if out, err := a.Exec.Run(p.Repo, name, args...); err != nil {
			merged(devreq.PendingDeploy, "deploy failed:\n"+tail(out, 30))
			return
		}
		a.carry(store, devreq.PendingDeploy, r.ID, nil)
	}
	if built != nil {
		say("bringing the build over")
		if err := a.fetchBuild(p, project, built); err != nil {
			merged(devreq.PendingAppBuild, "the build could not be fetched from the Mac: "+err.Error())
			return
		}
		// The Mac's checkout follows main, and the branch it built is
		// not kept there.
		git(p.Repo, "push", "-q", a.Mac, "main")
		git(p.Repo, "push", "-q", a.Mac, "--delete", branch)
		r.Build = built.build()
		a.carry(store, devreq.PendingAppBuild, r.ID, r.Build)
	}

	r.Status = devreq.Ready
	say("ready")
}

// macBuild has the Mac build a branch of a project: the branch is pushed
// to its checkout, built by the runner's build verb, and the build's
// own record read back. A build that failed returns no build and the
// Mac's report; an error is the Mac not answering at all.
func (a *Agent) macBuild(p Project, project, branch string) (*macBuild, string, error) {
	if out, err := a.Exec.Run(p.Repo, "git", "-C", p.Repo, "push", "-q", "-f", a.Mac, branch); err != nil {
		return nil, "", fmt.Errorf("the build Mac could not be reached to push %s: %s", branch, firstLine(strings.TrimSpace(out)))
	}
	out, err := a.Exec.Run(p.Repo, "ssh", a.Mac, "build", project, branch)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	id := strings.TrimSpace(lines[len(lines)-1])
	if err != nil || id == "" || strings.HasPrefix(id, "==>") {
		// The runner prints the build id last; a failure ends on its
		// FAILED line instead, and the log has the rest.
		report := tail(out, 30)
		if idLine := buildIDFrom(out); idLine != "" {
			if log, err := a.Exec.Run(p.Repo, "ssh", a.Mac, "fetch", project, idLine, "build.log"); err == nil && strings.TrimSpace(log) != "" {
				report = tail(log, 40)
			}
		}
		return nil, report, nil
	}
	record, err := a.Exec.Run(p.Repo, "ssh", a.Mac, "fetch", project, id, "build.json")
	if err != nil {
		return nil, "", fmt.Errorf("the build Mac made %s but its record could not be read: %s", id, firstLine(record))
	}
	var b macBuild
	if err := json.Unmarshal([]byte(record), &b); err != nil || b.Token == "" {
		return nil, "", fmt.Errorf("the build Mac's record of %s is not readable", id)
	}
	if b.Status != "ready" {
		report := b.Reason
		if log, err := a.Exec.Run(p.Repo, "ssh", a.Mac, "fetch", project, id, "build.log"); err == nil && strings.TrimSpace(log) != "" {
			report = tail(log, 40)
		}
		return nil, report, nil
	}
	return &b, "", nil
}

// buildIDFrom finds the build id in the runner's first line
// ("==> build <id> of ..."), for fetching the log of a failed build.
func buildIDFrom(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) >= 3 && f[0] == "==>" && f[1] == "build" {
			return f[2]
		}
	}
	return ""
}

// fetchBuild brings a build's files over from the Mac into
// BuildsDir/<project>/<token>/ and makes it the project's latest.
func (a *Agent) fetchBuild(p Project, project string, b *macBuild) error {
	root := filepath.Join(a.BuildsDir, project)
	dir := filepath.Join(root, b.Token)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range b.Files {
		if f != filepath.Base(f) || f == "" {
			return fmt.Errorf("a build file is a plain name, not %q", f)
		}
		if err := a.Exec.Save(p.Repo, filepath.Join(dir, f), "ssh", a.Mac, "fetch", project, b.ID, f); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
	}
	latest := filepath.Join(root, "latest")
	os.Remove(latest)
	return os.Symlink(b.Token, latest)
}

// carry marks ready every merged request of a project waiting on the
// step that just got through for request by: main carried their
// changes into it.
func (a *Agent) carry(store *devreq.Store, pending, by string, b *devreq.Build) {
	all, err := store.List()
	if err != nil {
		return
	}
	for _, m := range all {
		if m.Status != devreq.Merged || m.Pending != pending {
			continue
		}
		m.Status = devreq.Ready
		m.Pending = ""
		m.Reason = ""
		if b != nil {
			m.Build = b
		}
		m.Say(fmt.Sprintf("carried by %s; ready", by))
		store.Save(m)
	}
}

// prompt is the brief Claude Code works from: the request, where the
// reader was, the rules of the repo in short, and, when the Mac turned
// the branch down, what it said.
func (a *Agent) prompt(p Project, store *devreq.Store, r *devreq.Request, macReport string) string {
	var b strings.Builder
	name := p.Brief.Name
	fmt.Fprintf(&b, "Matt, using %s on his iPad, asked for this change to it:\n\n%s\n\n", name, r.Text)
	if len(r.State) > 0 {
		fmt.Fprintf(&b, "The app's state when he asked (the debug harness's view): %s\n\n", string(r.State))
	}
	if path := store.ScreenshotPath(r); path != "" {
		fmt.Fprintf(&b, "A screenshot of what he was looking at is at %s; read it.\n\n", path)
	}
	if len(r.Thread) > 0 {
		b.WriteString("You stopped on this request before to ask Matt something; your work so far is already in this worktree. What you asked and what he answered:\n\n")
		for _, e := range r.Thread {
			fmt.Fprintf(&b, "You asked: %s\nMatt answered: %s\n\n", e.Question, e.Answer)
		}
	}
	if macReport != "" {
		fmt.Fprintf(&b, "Your change is committed in this worktree, and the build Mac built and tested the branch and turned it down. Its report, which the sprite cannot reproduce since it has no Xcode:\n\n%s\n\nFix what it reports, commit, and end with your summary as before. This is the one retry.\n\n", macReport)
	}
	fmt.Fprintf(&b, "You are in a git worktree on a branch off main, in the %s repo.", name)
	if len(p.Brief.ReadFirst) > 0 {
		fmt.Fprintf(&b, " Read %s first.", strings.Join(p.Brief.ReadFirst, " and "))
	}
	b.WriteString(" Rules:\n- TDD: a failing test first, then the smallest change that passes it. Never delete a failing test.\n")
	if p.Brief.QuickCheck != "" {
		fmt.Fprintf(&b, "- For a quick check of what you touched: %s. ", p.Brief.QuickCheck)
	} else {
		b.WriteString("- ")
	}
	if p.Test != "" {
		fmt.Fprintf(&b, "Do not run the whole suite (%s): the runner does that after you, and on this machine it takes a long time. ", p.Test)
	}
	b.WriteString("This machine has no Xcode: the app is built and its tests run on the build Mac before your change is merged, so keep app changes compilable and covered.\n")
	b.WriteString(`- Before your final message, commit your work with git commit and a message saying what changed and why, in the voice of the log. A request whose work is left uncommitted is committed on your behalf under a poorer message. Never push; never deploy: the runner does both once the tests are green.
- Never use em or en dashes, only hyphens. No attribution lines in commits.
- If the request is unsafe, make no change and say why in your final message.
`)
	fmt.Fprintf(&b, "- If the request is a question, or asks for what %s already does, answer it and change nothing: make your final message the answer, beginning \"ANSWER: \". Matt reads it on the iPad as the request's outcome.\n", name)
	b.WriteString(`- If it is unclear enough that you would be guessing at what Matt wants, ask him instead: stop, and make your final message only the question, beginning "QUESTION: ". He answers on the iPad and the request comes back to you here. Ask only what the repo cannot tell you, and put everything he needs to answer in the one question.
When done, your final message is a short summary of what you changed and why, for Matt to read on the iPad.`)
	return b.String()
}

// question is what the agent asked, when its final message is a
// question for Matt, and "" otherwise.
func question(summary string) string {
	s := strings.TrimSpace(summary)
	if !strings.HasPrefix(s, "QUESTION:") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(s, "QUESTION:"))
}

// answer is what the agent's final message says when the request was a
// question it answered without a change, and "" otherwise.
func answer(summary string) string {
	s := strings.TrimSpace(summary)
	if !strings.HasPrefix(s, "ANSWER:") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(s, "ANSWER:"))
}

func touches(changed string, prefixes ...string) bool {
	for _, f := range strings.Split(changed, "\n") {
		for _, p := range prefixes {
			if p != "" && strings.HasPrefix(strings.TrimSpace(f), p) {
				return true
			}
		}
	}
	return false
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Small file helpers the tests share.
func mkdirAll(dir string) error      { return os.MkdirAll(dir, 0o755) }
func writeFile(path, s string) error { return os.WriteFile(path, []byte(s), 0o644) }
