package devagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mjbraun/chiron/server/devreq"
	"github.com/mjbraun/chiron/server/llm"
)

// A scripted stand-in for git, claude, make: records every call, answers
// from a table keyed by the command's first words.
type fakeExec struct {
	calls  []string
	answer map[string]string // "git log" -> output; "!make test" -> fails with that output
	stream []string          // claude's stream-json lines
	pause  time.Duration     // how long claude takes
	argv   [][]string        // every Stream call's arguments
}

func (f *fakeExec) key(name string, args []string) string {
	k := name
	if len(args) > 0 {
		k += " " + args[0]
	}
	if name == "git" && len(args) > 2 && args[0] == "-C" {
		k = "git " + args[2]
	}
	return k
}

func (f *fakeExec) Run(dir, name string, args ...string) (string, error) {
	f.calls = append(f.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	k := f.key(name, args)
	if out, ok := f.answer["!"+k]; ok {
		return out, fmt.Errorf("%s failed", k)
	}
	return f.answer[k], nil
}

func (f *fakeExec) Stream(dir, name string, args []string, onLine func(string)) error {
	f.calls = append(f.calls, name+" ...")
	f.argv = append(f.argv, args)
	time.Sleep(f.pause)
	for _, l := range f.stream {
		onLine(l)
	}
	return nil
}

func (f *fakeExec) did(prefix string) bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func agent(t *testing.T, x *fakeExec) (*Agent, *devreq.Store) {
	store := devreq.Open(t.TempDir())
	served := t.TempDir()
	return &Agent{Repo: "/repo", Work: "/work", Served: served, Store: store, Model: "claude-fable-5-1", Exec: x}, store
}

// The happy path: the agent works in a worktree off main, commits, the
// suite passes, main moves, the app changed so a build is made, and the
// request ends ready with the agent's summary and the build.
func TestARequestBecomesACommitAndABuild(t *testing.T) {
	x := &fakeExec{
		answer: map[string]string{
			"git log":        "abc123 A thicker pen\n",
			"git diff":       "ipad-app/Chiron/Palette.swift\nipad-app/ChironTests/PaletteTests.swift\n",
			"git rev-parse":  "abc123\n",
			"git status":     "",
			"make app-build": "build 20260920-1 ready 2026.9.20 (310)\n",
		},
		stream: []string{
			`{"type":"assistant","message":{"content":[{"type":"text","text":"Reading Palette.swift to find the pen width."}]}}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit"}]}}`,
			`{"type":"result","subtype":"success","result":"Widened the pen from 2.7 to 3.5 and covered it in PaletteTests."}`,
		},
	}
	a, store := agent(t, x)
	writeBuild(t, a.Served, `{"version":"2026.9.20","build":310,"token":"`+strings.Repeat("ab", 32)+`","status":"ready"}`)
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
	if got.Build == nil || got.Build.Number != 310 || got.Build.Version != "2026.9.20" {
		t.Errorf("build = %+v", got.Build)
	}
	if !x.did("git -C /repo worktree add") || !x.did("claude") || !x.did("make test") || !x.did("git -C /repo merge --ff-only req/"+r.ID) || !x.did("make app-build") {
		t.Errorf("calls: %v", x.calls)
	}
	if x.did("make deploy") {
		t.Error("nothing in the server changed; no deploy")
	}
	if !x.did("git -C /repo worktree remove") {
		t.Error("the worktree is cleared after success")
	}
	joined := strings.Join(got.Log, "\n")
	if !strings.Contains(joined, "Reading Palette.swift") {
		t.Errorf("the agent's own words are in the log: %v", got.Log)
	}
	if took, _ := a.Once(); took {
		t.Error("nothing left to take")
	}
}

// A server change is deployed and needs no app build.
func TestAServerChangeIsDeployed(t *testing.T) {
	x := &fakeExec{answer: map[string]string{
		"git log": "def456 Detail is shorter\n", "git diff": "server-go/roles/capture.go\n", "git rev-parse": "def456\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	a, store := agent(t, x)
	r, _ := store.Create("make detail shorter", nil, nil)
	a.Once()
	got, _ := store.Get(r.ID)
	if got.Status != devreq.Ready || !x.did("make deploy") || x.did("make app-build") || got.Build != nil {
		t.Errorf("status %s build %+v calls %v", got.Status, got.Build, x.calls)
	}
}

// Once main has the change, a deploy or build that does not finish is
// not the request's failure: it is merged, its worktree gone, and the
// next request that gets through that step carries it to ready.
func TestAMergedChangeIsCarriedByTheNextBuild(t *testing.T) {
	x := &fakeExec{answer: map[string]string{
		"git log": "abc A thicker pen\n", "git diff": "ipad-app/Chiron/Palette.swift\n", "git rev-parse": "abc\n",
		"!make app-build": "==> archive for iOS\n==> FAILED: archive\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	a, store := agent(t, x)
	first, _ := store.Create("the pen is too thin", nil, nil)
	a.Once()
	got, _ := store.Get(first.ID)
	if got.Status != devreq.Merged || got.Pending != "app-build" || got.Commit != "abc" || !strings.Contains(got.Reason, "FAILED: archive") {
		t.Fatalf("status %s pending %q commit %q reason %q", got.Status, got.Pending, got.Commit, got.Reason)
	}
	if !x.did("git -C /repo worktree remove") || !x.did("git -C /repo branch -D") {
		t.Errorf("main has the change; nothing to keep: %v", x.calls)
	}

	// A server change is deployed and builds no app: the first still waits.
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

	// The next app build carries it.
	x = &fakeExec{answer: map[string]string{
		"git log": "ghi A redder pen\n", "git diff": "ipad-app/Chiron/Palette.swift\n", "git rev-parse": "ghi\n",
		"make app-build": "build 20260920-2 ready 2026.9.20 (311)\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	a.Exec = x
	writeBuild(t, a.Served, `{"version":"2026.9.20","build":311,"token":"`+strings.Repeat("ab", 32)+`","status":"ready"}`)
	third, _ := store.Create("make the pen red", nil, nil)
	a.Once()
	got, _ = store.Get(first.ID)
	if got.Status != devreq.Ready || got.Pending != "" || got.Build == nil || got.Build.Number != 311 {
		t.Errorf("carried: %s pending %q build %+v", got.Status, got.Pending, got.Build)
	}
	if !strings.Contains(strings.Join(got.Log, "\n"), third.ID) {
		t.Errorf("the log says which build carried it: %v", got.Log)
	}

	// A deploy that fails after the merge waits for the next deploy.
	x = &fakeExec{answer: map[string]string{
		"git log": "jkl Even shorter\n", "git diff": "server-go/roles/capture.go\n", "git rev-parse": "jkl\n",
		"!make deploy": "cp: no space left\n",
	}, stream: []string{`{"type":"result","result":"done"}`}}
	a.Exec = x
	fourth, _ := store.Create("shorter still", nil, nil)
	a.Once()
	if got, _ = store.Get(fourth.ID); got.Status != devreq.Merged || got.Pending != "deploy" || x.did("make app-build") {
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

// The brief the agent works from names the request, the app's state,
// the screenshot and the rules.
func TestTheBriefCarriesWhatTheAgentNeeds(t *testing.T) {
	a, store := agent(t, &fakeExec{})
	r, _ := store.Create("the pen is too thin", json.RawMessage(`{"screen":"reading","unit":"u3"}`), []byte("PNG"))
	p := a.prompt(r)
	for _, want := range []string{"the pen is too thin", `"unit":"u3"`, r.Screenshot, "LESSONS.md", "Do not run the whole suite", "git commit", "push"} {
		if !strings.Contains(p, want) {
			t.Errorf("brief lacks %q:\n%s", want, p)
		}
	}
}

func writeBuild(t *testing.T, served, buildJSON string) {
	t.Helper()
	dir := served + "/builds/latest"
	if err := mkdirAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(dir+"/build.json", buildJSON); err != nil {
		t.Fatal(err)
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
	a.Work = t.TempDir()
	r, _ := store.Create("make the shelf nicer", nil, nil)
	if err := mkdirAll(a.Work + "/" + r.ID); err != nil {
		t.Fatal(err)
	}
	r.Status, r.Question = devreq.Waiting, "Denser rows, or covers?"
	store.Save(r)
	r, _ = store.Answer(r.ID, "Denser rows.")

	brief := a.prompt(r)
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

// The brief tells the agent how to ask.
func TestTheBriefSaysHowToAsk(t *testing.T) {
	a, store := agent(t, &fakeExec{})
	r, _ := store.Create("make it nicer", nil, nil)
	if p := a.prompt(r); !strings.Contains(p, "QUESTION:") {
		t.Errorf("brief lacks the way to ask:\n%s", p)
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
