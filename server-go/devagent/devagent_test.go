package devagent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mjbraun/chiron/server/devreq"
	"github.com/mjbraun/chiron/server/llm"
)

// A scripted stand-in for git, claude, make, ssh: records every call,
// answers from a table keyed by the command's first words. A key in
// `series` answers each call in turn (the last entry again after that);
// a value beginning "!" fails with the rest as output.
type fakeExec struct {
	calls  []string
	answer map[string]string   // "git log" -> output; "!make test" -> fails with that output
	series map[string][]string // "ssh build" -> one answer per call
	seen   map[string]int
	stream []string // claude's stream-json lines
	pause  time.Duration
	argv   [][]string // every Stream call's arguments
	saved  []string   // every path Save wrote
}

func (f *fakeExec) key(name string, args []string) string {
	k := name
	if len(args) > 0 {
		k += " " + args[0]
	}
	if name == "git" && len(args) > 2 && args[0] == "-C" {
		k = "git " + args[2]
	}
	if name == "ssh" && len(args) > 1 {
		k = "ssh " + args[1]
		if args[1] == "fetch" && len(args) > 4 {
			k += " " + args[4]
		}
	}
	return k
}

func (f *fakeExec) lookup(k string) (string, error) {
	if f.seen == nil {
		f.seen = map[string]int{}
	}
	n := f.seen[k]
	f.seen[k]++
	var out string
	var ok bool
	if s, has := f.series[k]; has && len(s) > 0 {
		if n >= len(s) {
			n = len(s) - 1
		}
		out, ok = s[n], true
	} else if out, ok = f.answer["!"+k]; ok {
		out = "!" + out
	} else {
		out = f.answer[k]
	}
	if strings.HasPrefix(out, "!") {
		return out[1:], fmt.Errorf("%s failed", k)
	}
	return out, nil
}

func (f *fakeExec) Run(dir, name string, args ...string) (string, error) {
	f.calls = append(f.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	return f.lookup(f.key(name, args))
}

func (f *fakeExec) Stream(dir, name string, args []string, onLine func(string)) error {
	f.calls = append(f.calls, name+" ...")
	f.argv = append(f.argv, args)
	time.Sleep(f.pause)
	lines := f.stream
	if s, has := f.series["claude"]; has && len(s) > 0 {
		n := len(f.argv) - 1
		if n >= len(s) {
			n = len(s) - 1
		}
		lines = []string{s[n]}
	}
	for _, l := range lines {
		onLine(l)
	}
	return nil
}

func (f *fakeExec) Save(dir, path, name string, args ...string) error {
	f.calls = append(f.calls, "save "+filepath.Base(path))
	out, err := f.lookup("save " + filepath.Base(path))
	if err != nil {
		return err
	}
	f.saved = append(f.saved, path)
	return os.WriteFile(path, []byte(out), 0o644)
}

func (f *fakeExec) did(prefix string) bool { return f.index(prefix) >= 0 }

func (f *fakeExec) index(prefix string) int {
	for i, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return i
		}
	}
	return -1
}

const token = "abababababababababababababababababababababababababababababababab"

var chironProject = Project{
	Repo: "/repo", Test: "make test", Deploy: "make deploy",
	DeployPaths: []string{"server-go/", "corpus/", "corpus-v2/"},
	AppPaths:    []string{"ipad-app/"},
	Brief:       Brief{Name: "Chiron", ReadFirst: []string{"CLAUDE.md", "LESSONS.md"}, QuickCheck: "go test ./<package>, or node scripts/test-book-js.mjs for the page script"},
}

func agent(t *testing.T, x *fakeExec) (*Agent, *devreq.Store) {
	root := t.TempDir()
	a := &Agent{
		Projects:    map[string]Project{"chiron": chironProject},
		Work:        filepath.Join(root, "work"),
		RequestsDir: filepath.Join(root, "requests"),
		BuildsDir:   filepath.Join(root, "builds"),
		Mac:         "macbook",
		Model:       "claude-fable-5-1", Exec: x,
	}
	return a, a.Store("chiron")
}

// What the Mac answers for a build that went through.
func macAnswers(x *fakeExec, number int) {
	if x.answer == nil {
		x.answer = map[string]string{}
	}
	x.answer["ssh build"] = "==> build 20260920-120000-abc123 of chiron req/x (abc123, #310) into /Users/m/builds/chiron/20260920-120000-abc123\n==> done: 12M IPA\n20260920-120000-abc123\n"
	x.answer["ssh fetch build.json"] = fmt.Sprintf(`{"id":"20260920-120000-abc123","project":"chiron","token":"%s","status":"ready","version":"2026.9.20","build":%d,"files":["build.json","build.log","manifest.plist","Chiron.ipa","Chiron-mac.zip"]}`, token, number)
	for _, f := range []string{"build.json", "build.log", "manifest.plist", "Chiron.ipa", "Chiron-mac.zip"} {
		x.answer["save "+f] = "content of " + f
	}
}

// The happy path: the agent works in a worktree off main, commits, the
// suite passes on the sprite, the app changed so the Mac builds and
// tests the branch, main moves only then, the build comes over, and the
// request ends ready with the agent's summary and the build.
func TestARequestBecomesACommitAndABuild(t *testing.T) {
	x := &fakeExec{
		answer: map[string]string{
			"git log":       "abc123 A thicker pen\n",
			"git diff":      "ipad-app/Chiron/Palette.swift\nipad-app/ChironTests/PaletteTests.swift\n",
			"git rev-parse": "abc123\n",
			"git status":    "",
		},
		stream: []string{
			`{"type":"assistant","message":{"content":[{"type":"text","text":"Reading Palette.swift to find the pen width."}]}}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit"}]}}`,
			`{"type":"result","subtype":"success","result":"Widened the pen from 2.7 to 3.5 and covered it in PaletteTests."}`,
		},
	}
	macAnswers(x, 310)
	a, store := agent(t, x)
	r, _ := store.Create("the pen is too thin", json.RawMessage(`{"screen":"reading"}`), []byte("PNG"))

	took, err := a.Once()
	if err != nil || !took {
		t.Fatalf("once: %v %v", took, err)
	}
	got, _ := store.Get(r.ID)
	if got.Status != devreq.Ready {
		t.Fatalf("status %s, reason %q, log %v", got.Status, got.Reason, got.Log)
	}
	if got.Summary != "Widened the pen from 2.7 to 3.5 and covered it in PaletteTests." || got.Commit != "abc123" {
		t.Errorf("summary %q commit %q", got.Summary, got.Commit)
	}
	if got.Build == nil || got.Build.Number != 310 || got.Build.Version != "2026.9.20" || got.Build.Token != token {
		t.Errorf("build = %+v", got.Build)
	}
	wt := filepath.Join(a.Work, "chiron", r.ID)
	if !x.did("git -C /repo worktree add -B req/"+r.ID+" "+wt) || !x.did("claude") || !x.did("make test") {
		t.Errorf("calls: %v", x.calls)
	}
	// The Mac builds the branch, and main moves only after.
	push, build, merge := x.index("git -C /repo push -q -f macbook req/"+r.ID), x.index("ssh macbook build chiron req/"+r.ID), x.index("git -C /repo merge --ff-only req/"+r.ID)
	if push < 0 || build < 0 || merge < 0 || !(push < build && build < merge) {
		t.Errorf("the Mac verifies before the merge: push %d build %d merge %d in %v", push, build, merge, x.calls)
	}
	if x.did("make deploy") || x.did("make app-build") {
		t.Errorf("nothing in the server changed, and the agent builds through the Mac itself: %v", x.calls)
	}
	if !x.did("git -C /repo worktree remove") {
		t.Error("the worktree is cleared after success")
	}
	// The build's files are under the project at its token, and latest points at it.
	dir := filepath.Join(a.BuildsDir, "chiron", token)
	for _, f := range []string{"manifest.plist", "Chiron.ipa", "Chiron-mac.zip", "build.json", "build.log"} {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err != nil || string(b) != "content of "+f {
			t.Errorf("%s: %v %q", f, err, b)
		}
	}
	if link, err := os.Readlink(filepath.Join(a.BuildsDir, "chiron", "latest")); err != nil || link != token {
		t.Errorf("latest -> %q %v", link, err)
	}
	// The Mac's checkout follows main; the branch it built is not kept there.
	if !x.did("git -C /repo push -q macbook main") || !x.did("git -C /repo push -q macbook --delete req/"+r.ID) {
		t.Errorf("the Mac follows main: %v", x.calls)
	}
	joined := strings.Join(got.Log, "\n")
	if !strings.Contains(joined, "Reading Palette.swift") {
		t.Errorf("the agent's own words are in the log: %v", got.Log)
	}
	if took, _ := a.Once(); took {
		t.Error("nothing left to take")
	}
}

// A server change is deployed and needs no Mac at all.
func TestAServerChangeIsDeployed(t *testing.T) {
	x := &fakeExec{answer: map[string]string{
		"git log": "def456 Detail is shorter\n", "git diff": "server-go/roles/capture.go\n", "git rev-parse": "def456\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	a, store := agent(t, x)
	r, _ := store.Create("make detail shorter", nil, nil)
	a.Once()
	got, _ := store.Get(r.ID)
	if got.Status != devreq.Ready || !x.did("make deploy") || x.did("ssh") || got.Build != nil {
		t.Errorf("status %s build %+v calls %v", got.Status, got.Build, x.calls)
	}
	if !x.did("make test") {
		t.Errorf("the sprite's suite runs: %v", x.calls)
	}
}

// The Mac turned the branch down: Claude Code gets the Mac's report
// once, in the same worktree; a second red fails the request with the
// worktree kept and main untouched.
func TestAFailedMacBuildGoesBackToTheAgentOnce(t *testing.T) {
	failed := "==> build 20260920-120000-abc123 of chiron req/x (abc123, #310) into /b\n==> tests: scripts/sim-run.sh fast ChironTests\n==> FAILED: tests (see build.log)\n"
	x := &fakeExec{
		answer: map[string]string{
			"git log": "abc A thicker pen\n", "git diff": "ipad-app/Chiron/Palette.swift\n", "git rev-parse": "abc\n",
			"ssh fetch build.log": "FAILED PaletteTests/testWidth :: XCTAssertEqual failed: 2.7 is not 3.5\n==> FAILED: tests (see build.log)\n",
		},
		series: map[string][]string{
			"ssh build": {failed, "==> build 20260920-120100-def456 of chiron\n20260920-120100-def456\n"},
			"claude": {
				`{"type":"result","result":"Widened the pen."}`,
				`{"type":"result","result":"Fixed the test's expected width."}`,
			},
		},
	}
	macAnswers(x, 311)
	x.series["ssh build"] = []string{failed, "==> build 20260920-120100-def456 of chiron\n20260920-120100-def456\n"}
	a, store := agent(t, x)
	r, _ := store.Create("the pen is too thin", nil, nil)
	a.Once()
	got, _ := store.Get(r.ID)
	if got.Status != devreq.Ready || got.Build == nil || got.Build.Number != 311 {
		t.Fatalf("status %s reason %q build %+v log %v", got.Status, got.Reason, got.Build, got.Log)
	}
	if len(x.argv) != 2 {
		t.Fatalf("claude ran %d times", len(x.argv))
	}
	second := x.argv[1][1]
	if !strings.Contains(second, "XCTAssertEqual failed: 2.7 is not 3.5") || !strings.Contains(second, "turned it down") || !strings.Contains(second, "the pen is too thin") {
		t.Errorf("the retry brief carries the Mac's report and the request:\n%s", second)
	}
	if x.seen["make test"] != 2 {
		t.Errorf("the sprite's suite runs again after the fix: %d", x.seen["make test"])
	}
	if got.Summary != "Fixed the test's expected width." {
		t.Errorf("summary %q", got.Summary)
	}

	// Red twice: failed, worktree kept, main untouched.
	x = &fakeExec{
		answer: map[string]string{
			"git log": "abc A thicker pen\n", "git diff": "ipad-app/Chiron/Palette.swift\n",
			"ssh fetch build.log": "FAILED PaletteTests/testWidth :: still wrong\n",
		},
		series: map[string][]string{"ssh build": {failed}},
		stream: []string{`{"type":"result","result":"tried"}`},
	}
	a, store = agent(t, x)
	r, _ = store.Create("the pen is too thin", nil, nil)
	a.Once()
	got, _ = store.Get(r.ID)
	if got.Status != devreq.Failed || !strings.Contains(got.Reason, "still wrong") || !strings.Contains(got.Reason, "again") {
		t.Errorf("status %s reason %q", got.Status, got.Reason)
	}
	if x.did("git -C /repo merge") || x.did("git -C /repo worktree remove") || len(x.argv) != 2 {
		t.Errorf("no merge, worktree kept, two tries: %v", x.calls)
	}
}

// A Mac that cannot be reached is not the change's fault, and not a
// reason to merge an unverified app change either: the request fails
// with the reason, and the worktree keeps the work.
func TestAnUnreachableMacFailsTheRequestWithoutAMerge(t *testing.T) {
	x := &fakeExec{answer: map[string]string{
		"git log": "abc A thicker pen\n", "git diff": "ipad-app/Chiron/Palette.swift\n",
		"!git push": "ssh: connect to host 100.83.125.48 port 22: Operation timed out\nfatal: Could not read from remote repository.\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	a, store := agent(t, x)
	r, _ := store.Create("the pen is too thin", nil, nil)
	a.Once()
	got, _ := store.Get(r.ID)
	if got.Status != devreq.Failed || !strings.Contains(got.Reason, "build Mac") || x.did("git -C /repo merge") || x.did("git -C /repo worktree remove") {
		t.Errorf("status %s reason %q calls %v", got.Status, got.Reason, x.calls)
	}

	// With no Mac configured at all, an app change cannot be verified.
	x = &fakeExec{answer: map[string]string{"git log": "abc x\n", "git diff": "ipad-app/x.swift\n"}, stream: []string{`{"type":"result","result":"done"}`}}
	a, store = agent(t, x)
	a.Mac = ""
	r, _ = store.Create("anything in the app", nil, nil)
	a.Once()
	if got, _ := store.Get(r.ID); got.Status != devreq.Failed || !strings.Contains(got.Reason, "no build Mac") || x.did("git -C /repo merge") {
		t.Errorf("status %s reason %q", got.Status, got.Reason)
	}
}

// Once main has the change, a deploy or a fetch of the build that does
// not finish is not the request's failure: it is merged, its worktree
// gone, and the next request that gets through that step carries it.
func TestAMergedChangeIsCarriedByTheNextOneThrough(t *testing.T) {
	x := &fakeExec{answer: map[string]string{
		"git log": "abc A thicker pen\n", "git diff": "ipad-app/Chiron/Palette.swift\n", "git rev-parse": "abc\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	macAnswers(x, 310)
	x.answer["!save Chiron.ipa"] = "ssh: connection reset"
	a, store := agent(t, x)
	first, _ := store.Create("the pen is too thin", nil, nil)
	a.Once()
	got, _ := store.Get(first.ID)
	if got.Status != devreq.Merged || got.Pending != "app-build" || got.Commit != "abc" || !strings.Contains(got.Reason, "Chiron.ipa") {
		t.Fatalf("status %s pending %q commit %q reason %q", got.Status, got.Pending, got.Commit, got.Reason)
	}
	if !x.did("git -C /repo worktree remove") || !x.did("git -C /repo branch -D") {
		t.Errorf("main has the change; nothing to keep: %v", x.calls)
	}

	// A server change is deployed and brings no build: the first still waits.
	x = &fakeExec{answer: map[string]string{
		"git log": "def Shorter detail\n", "git diff": "server-go/roles/capture.go\n", "git rev-parse": "def\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	a.Exec = x
	second, _ := store.Create("make detail shorter", nil, nil)
	a.Once()
	if got, _ = store.Get(first.ID); got.Status != devreq.Merged {
		t.Errorf("a deploy does not build the app: %s", got.Status)
	}
	if got, _ = store.Get(second.ID); got.Status != devreq.Ready {
		t.Errorf("second: %s %q", got.Status, got.Reason)
	}

	// The next app build that comes over carries it.
	x = &fakeExec{answer: map[string]string{
		"git log": "ghi A redder pen\n", "git diff": "ipad-app/Chiron/Palette.swift\n", "git rev-parse": "ghi\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	macAnswers(x, 311)
	a.Exec = x
	third, _ := store.Create("make the pen red", nil, nil)
	a.Once()
	got, _ = store.Get(first.ID)
	if got.Status != devreq.Ready || got.Pending != "" || got.Build == nil || got.Build.Number != 311 {
		t.Errorf("carried: %s pending %q build %+v", got.Status, got.Pending, got.Build)
	}
	if !strings.Contains(strings.Join(got.Log, "\n"), third.ID) {
		t.Errorf("the log says which request carried it: %v", got.Log)
	}

	// A deploy that fails after the merge waits for the next deploy.
	x = &fakeExec{answer: map[string]string{
		"git log": "jkl Even shorter\n", "git diff": "server-go/roles/capture.go\n", "git rev-parse": "jkl\n",
		"!make deploy": "cp: no space left\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	a.Exec = x
	fourth, _ := store.Create("shorter still", nil, nil)
	a.Once()
	if got, _ = store.Get(fourth.ID); got.Status != devreq.Merged || got.Pending != "deploy" || x.did("ssh") {
		t.Errorf("deploy failure: %s pending %q", got.Status, got.Pending)
	}
}

// When the agent commits nothing, or the suite fails, the request fails
// with the reason and the worktree is kept for a person.
func TestFailuresAreSaidAndTheWorktreeKept(t *testing.T) {
	x := &fakeExec{answer: map[string]string{"git log": ""}, stream: []string{`{"type":"result","result":"I could not find the pen width."}`}}
	a, store := agent(t, x)
	r, _ := store.Create("the pen is too thin", nil, nil)
	a.Once()
	got, _ := store.Get(r.ID)
	if got.Status != devreq.Failed || !strings.Contains(got.Reason, "no change") || got.Summary != "I could not find the pen width." {
		t.Errorf("no-commit: %s %q %q", got.Status, got.Reason, got.Summary)
	}
	if x.did("git -C /repo worktree remove") || x.did("git -C /repo merge") {
		t.Error("kept, not merged")
	}

	x = &fakeExec{answer: map[string]string{"git log": "abc A change\n", "git diff": "server-go/x.go\n", "!make test": "--- FAIL: TestX\nFAIL\n"}, stream: []string{`{"type":"result","result":"done"}`}}
	a, store = agent(t, x)
	r, _ = store.Create("break something", nil, nil)
	a.Once()
	got, _ = store.Get(r.ID)
	if got.Status != devreq.Failed || !strings.Contains(got.Reason, "FAIL: TestX") || x.did("git -C /repo merge") {
		t.Errorf("test failure: %s %q calls %v", got.Status, got.Reason, x.calls)
	}
}

// A second project has its own queue, worktrees, repo, brief and build
// tree; the oldest request of either is taken first; a project with no
// tests on the sprite and no server skips both.
func TestASecondProjectIsServedFromItsOwnQueue(t *testing.T) {
	x := &fakeExec{answer: map[string]string{
		"git log": "s1 A sizes column\n", "git diff": "Stylish/Views/Sizes.swift\n", "git rev-parse": "s1\n",
	}, stream: []string{`{"type":"result","result":"Added the column."}`}}
	macAnswers(x, 12)
	x.answer["ssh fetch build.json"] = fmt.Sprintf(`{"id":"20260920-120000-abc123","project":"stylish","token":"%s","status":"ready","version":"2026.9.20","build":12,"files":["build.json","manifest.plist","Stylish.ipa","Stylish-mac.zip"]}`, token)
	x.answer["save Stylish.ipa"], x.answer["save Stylish-mac.zip"] = "ipa", "zip"
	a, chiron := agent(t, x)
	a.Projects["stylish"] = Project{
		Repo: "/stylish", AppPaths: []string{"Stylish/", "StylishCore/", "project.yml"},
		Brief: Brief{Name: "Stylish", ReadFirst: []string{"README.md"}},
	}
	stylish := a.Store("stylish")
	s, _ := stylish.Create("add a sizes column", nil, nil)
	time.Sleep(10 * time.Millisecond)
	c, _ := chiron.Create("the pen is too thin", nil, nil)

	a.Once()
	got, _ := stylish.Get(s.ID)
	if got.Status != devreq.Ready || got.Build == nil || got.Build.Number != 12 {
		t.Fatalf("stylish: %s %q %+v log %v", got.Status, got.Reason, got.Build, got.Log)
	}
	if later, _ := chiron.Get(c.ID); later.Status != devreq.Queued {
		t.Errorf("the older request went first; chiron's is still %s", later.Status)
	}
	wt := filepath.Join(a.Work, "stylish", s.ID)
	if !x.did("git -C /stylish worktree add -B req/"+s.ID+" "+wt) || !x.did("ssh macbook build stylish req/"+s.ID) {
		t.Errorf("stylish's repo and project name: %v", x.calls)
	}
	if x.did("make test") || x.did("make deploy") {
		t.Errorf("no tests on the sprite and no server for stylish: %v", x.calls)
	}
	if _, err := os.Stat(filepath.Join(a.BuildsDir, "stylish", token, "Stylish.ipa")); err != nil {
		t.Errorf("the build is under its project: %v", err)
	}
	brief := x.argv[0][1]
	if !strings.Contains(brief, "using Stylish on his iPad") || !strings.Contains(brief, "in the Stylish repo. Read README.md first") || strings.Contains(brief, "Chiron") || strings.Contains(brief, "whole suite") {
		t.Errorf("the brief is Stylish's own:\n%s", brief)
	}
}

// The brief the agent works from names the request, the app's state,
// the screenshot, the project and its rules.
func TestTheBriefCarriesWhatTheAgentNeeds(t *testing.T) {
	a, store := agent(t, &fakeExec{})
	r, _ := store.Create("the pen is too thin", json.RawMessage(`{"screen":"reading","unit":"u3"}`), []byte("PNG"))
	p := a.prompt(chironProject, store, r, "")
	for _, want := range []string{"the pen is too thin", `"unit":"u3"`, r.Screenshot, "CLAUDE.md and LESSONS.md", "Do not run the whole suite (make test)", "go test ./<package>", "git commit", "push", "build Mac", "QUESTION:", "ANSWER:"} {
		if !strings.Contains(p, want) {
			t.Errorf("brief lacks %q:\n%s", want, p)
		}
	}
}

// When the agent would be guessing, it asks: its final message is the
// question, the request waits for Matt with it, and the worktree stays
// for when the answer comes.
func TestAQuestionMakesTheRequestWait(t *testing.T) {
	x := &fakeExec{answer: map[string]string{"git log": ""}, stream: []string{
		`{"type":"result","result":"QUESTION: Nicer how: denser rows, or covers?"}`,
	}}
	a, store := agent(t, x)
	r, _ := store.Create("make the shelf nicer", nil, nil)
	a.Once()
	got, _ := store.Get(r.ID)
	if got.Status != devreq.Waiting || got.Question != "Nicer how: denser rows, or covers?" {
		t.Fatalf("status %s question %q reason %q", got.Status, got.Question, got.Reason)
	}
	if x.did("make test") || x.did("git -C /repo worktree remove") || x.did("git -C /repo merge") {
		t.Errorf("a question stops the run and keeps the worktree: %v", x.calls)
	}
	if !strings.Contains(got.Last, "Nicer how") {
		t.Errorf("the question is the last line: %q", got.Last)
	}
}

// A request that was a question is answered, not failed: the agent ends
// with "ANSWER: ", no change is made, the answer is what Matt reads, and
// the worktree, which holds nothing, goes.
func TestAnAnswerClosesTheRequestWithoutAChange(t *testing.T) {
	x := &fakeExec{answer: map[string]string{"git log": ""}, stream: []string{
		`{"type":"result","result":"ANSWER: Yes. Chiron follows the iPad's appearance; the switch at dusk is the system's own setting."}`,
	}}
	a, store := agent(t, x)
	r, _ := store.Create("do we support dark mode?", nil, nil)
	a.Once()
	got, _ := store.Get(r.ID)
	if got.Status != devreq.Answered || got.Reason != "" {
		t.Fatalf("status %s reason %q", got.Status, got.Reason)
	}
	if !strings.HasPrefix(got.Summary, "Yes. Chiron follows") {
		t.Errorf("the answer, without its marker, is the summary: %q", got.Summary)
	}
	if !x.did("git -C /repo worktree remove") || !x.did("git -C /repo branch -D") {
		t.Errorf("an empty worktree is not kept for a person: %v", x.calls)
	}
	if x.did("make test") || x.did("git -C /repo merge") {
		t.Errorf("nothing to test or merge: %v", x.calls)
	}
	if !strings.Contains(got.Last, "answered") {
		t.Errorf("the log says so: %q", got.Last)
	}
}

// An answered request goes back to the agent in the worktree it left,
// with the questions and answers so far in its brief.
func TestAnAnsweredRequestResumesWhereItStopped(t *testing.T) {
	x := &fakeExec{answer: map[string]string{"git log": "abc A denser shelf\n", "git diff": "README.md\n", "git rev-parse": "abc\n"},
		stream: []string{`{"type":"result","result":"Made the rows denser."}`}}
	a, store := agent(t, x)
	r, _ := store.Create("make the shelf nicer", nil, nil)
	if err := mkdirAll(filepath.Join(a.Work, "chiron", r.ID)); err != nil {
		t.Fatal(err)
	}
	r.Status, r.Question = devreq.Waiting, "Denser rows, or covers?"
	store.Save(r)
	r, _ = store.Answer(r.ID, "Denser rows.")

	brief := a.prompt(chironProject, store, r, "")
	for _, want := range []string{"Denser rows, or covers?", "Denser rows.", "already"} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, brief)
		}
	}
	a.Once()
	got, _ := store.Get(r.ID)
	if got.Status != devreq.Ready {
		t.Fatalf("status %s reason %q", got.Status, got.Reason)
	}
	if x.did("git -C /repo worktree add") {
		t.Errorf("the worktree it left is used again: %v", x.calls)
	}
}

type fixedModel string

func (m fixedModel) Model() string { return string(m) }

func modelFlag(argv []string) string {
	for i := 0; i < len(argv)-1; i++ {
		if argv[i] == "--model" {
			return argv[i+1]
		}
	}
	return ""
}

// With no model named, Claude Code runs on the newest Fable the finder
// knows of; with no finder either, on the one the build knew.
func TestClaudeCodeRunsOnTheNewestFable(t *testing.T) {
	for _, tc := range []struct {
		models Models
		want   string
	}{
		{fixedModel("claude-fable-9"), "claude-fable-9"},
		{nil, llm.BookModel},
	} {
		x := &fakeExec{
			answer: map[string]string{"git log": "abc123 x\n", "git rev-parse": "abc123\n"},
			stream: []string{`{"type":"result","subtype":"success","result":"Done."}`},
		}
		a, store := agent(t, x)
		a.Model, a.Models = "", tc.models
		store.Create("anything", json.RawMessage(`{}`), nil)
		if _, err := a.Once(); err != nil {
			t.Fatal(err)
		}
		if len(x.argv) != 1 || modelFlag(x.argv[0]) != tc.want {
			t.Errorf("claude ran with %v, want --model %s", x.argv, tc.want)
		}
	}
	x := &fakeExec{
		answer: map[string]string{"git log": "abc123 x\n", "git rev-parse": "abc123\n"},
		stream: []string{`{"type":"result","subtype":"success","result":"Done."}`},
	}
	a, store := agent(t, x)
	a.Models = fixedModel("claude-fable-9")
	store.Create("anything", json.RawMessage(`{}`), nil)
	a.Once()
	if len(x.argv) != 1 || modelFlag(x.argv[0]) != "claude-fable-5-1" {
		t.Errorf("a named model wins over the finder: %v", x.argv)
	}
}
