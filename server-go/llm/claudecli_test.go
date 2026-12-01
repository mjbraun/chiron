package llm

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The case that matters is `--tools ""`. With the built-in tools enabled the
// model can spend its single allowed turn on a tool call; the CLI then exits
// non-zero with subtype error_max_turns and the generated work is discarded.
// That failure is intermittent and surfaces as a bare "exit 1", so it is
// exactly the kind of thing that comes back silently.
func TestCommandDisablesTools(t *testing.T) {
	c := &ClaudeCLI{}
	argv := c.Command("grader", "SYSTEM")
	flags := map[string]string{}
	for i := 0; i < len(argv)-1; i++ {
		if strings.HasPrefix(argv[i], "--") {
			flags[argv[i]] = argv[i+1]
		}
	}
	if v, ok := flags["--tools"]; !ok || v != "" {
		t.Error("tools are not disabled - a tool turn will exit error_max_turns and discard the grade")
	}
	if flags["--max-turns"] != "1" {
		t.Error("max-turns should stay 1 once tools are off")
	}
	if flags["--output-format"] != "json" {
		t.Error("Structured parses the json envelope")
	}
	if argv[0] != "claude" || argv[1] != "-p" {
		t.Errorf("must invoke the CLI headless, got %v", argv[:2])
	}
	if flags["--append-system-prompt"] != "SYSTEM" {
		t.Error("system prompt must reach the CLI")
	}
	// The prompt goes to the CLI on stdin, so -p stands alone: a prompt
	// that is an argument is capped at 128 KB by the kernel, and a
	// captured course is longer.
	if strings.HasPrefix(argv[2], "--") == false {
		t.Errorf("-p is followed by %q; the prompt must not be an argument", argv[2])
	}
}

// A captured course runs past 128 KB, the most the kernel allows one
// argument; the prompt reaches the CLI whole on its stdin.
func TestAPromptLargerThanAnArgumentReachesTheCLIOnStdin(t *testing.T) {
	prompt := strings.Repeat("the audit cycle and the scope statement ", 5000)
	if len(prompt) < 131072 {
		t.Fatalf("test prompt is %d bytes, not past the kernel's argument limit", len(prompt))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := run(ctx, []string{"cat"}, prompt, cliEnv(""))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != prompt {
		t.Errorf("the child read %d of %d bytes", len(out), len(prompt))
	}
}

// Every role runs on the one model the book is written with, unless the
// config names another.
func TestEveryRoleRunsOnTheBooksModel(t *testing.T) {
	c := &ClaudeCLI{}
	for _, role := range []string{"grader", "planner", "author", "something new"} {
		argv := c.Command(role, "s")
		if got := argv[len(argv)-1]; got != BookModel {
			t.Errorf("%s uses %q, want %s", role, got, BookModel)
		}
	}
	if st := c.Status(); st.Connected && st.Model != BookModel {
		t.Errorf("status names %q", st.Model)
	}
	pinned := &ClaudeCLI{Model: "haiku"}
	argv := pinned.Command("author", "s")
	if got := argv[len(argv)-1]; got != "haiku" {
		t.Errorf("an explicit model must override the default, got %q", got)
	}
}

// The build knows the newest Fable of its day; Latest looks for a newer one.
func TestTheDirectAPIDefaultsToTheBooksModel(t *testing.T) {
	if BookModel != "claude-fable-5-2" {
		t.Errorf("the build's model is %q, want claude-fable-5-2", BookModel)
	}
	if DefaultAnthropicModel != BookModel || DefaultVisionModel != BookModel {
		t.Errorf("defaults: text %q, vision %q", DefaultAnthropicModel, DefaultVisionModel)
	}
	api := NewAnthropic("")
	if got := api.ModelFor("author"); got != BookModel {
		t.Errorf("with nothing to ask the API runs on %q", got)
	}
}

func TestUnmarshalLooseHandlesFencedJSON(t *testing.T) {
	var out struct {
		Verdict string `json:"verdict"`
	}
	for _, in := range []string{
		`{"verdict":"pass"}`,
		"```json\n{\"verdict\":\"pass\"}\n```",
		"Here you go:\n{\"verdict\":\"pass\"}\nHope that helps.",
	} {
		out.Verdict = ""
		if err := unmarshalLoose(in, &out); err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if out.Verdict != "pass" {
			t.Errorf("%q -> %q", in, out.Verdict)
		}
	}
	if err := unmarshalLoose("no json here", &out); err == nil {
		t.Error("prose with no object must error rather than silently succeed")
	}
}

// The planner emits the whole syllabus in one call: every unit with its
// concepts, prereqs, notes and sources, plus the misconception bank. On
// 2026-09-05 three book builds in a row hit the 5-minute deadline at exactly
// that step, and the CLI reports nothing but "timed out (planner)". The
// planner's budget has to match the author's, which also writes a chapter's
// worth of output in one call.
func TestPlannerTimeoutCoversASyllabus(t *testing.T) {
	if got, want := roleTimeouts["planner"], roleTimeouts["author"]; got < want {
		t.Errorf("planner timeout %v is shorter than the author's %v; a syllabus is one call and needs the same room", got, want)
	}
}

// A CLI process killed at the deadline may leave a child holding its
// output pipe; the call must still return promptly rather than wait for
// that child. Four author calls once took 108 minutes to time out at 30.
func TestRunReturnsAtTheDeadlineDespiteAChildOnThePipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := run(ctx, []string{"sh", "-c", "sleep 30 & exec sleep 30"}, "", cliEnv(""))
	if err == nil {
		t.Fatal("a killed call returned no error")
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("run returned after %v; the child's pipe held it", took)
	}
}

func TestCLICallsRunWithoutTheUpdaterInTheirOwnConfigDir(t *testing.T) {
	dir := t.TempDir() + "/claude"
	env := strings.Join(cliEnv(dir), "\n")
	for _, want := range []string{"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "CLAUDE_CONFIG_DIR=" + dir} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %s", want)
		}
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("config dir not made: %v", err)
	}
	if strings.Contains(strings.Join(cliEnv(""), "\n"), "CLAUDE_CONFIG_DIR") {
		t.Error("no dir asked for, yet one set")
	}
}

// The deadline kills the CLI's children too: a background process the
// CLI left behind does not outlive the call.
func TestRunKillsTheWholeProcessGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, _ = run(ctx, []string{"sh", "-c", "sleep 31.7 & exec sleep 31.7"}, "", cliEnv(""))
	time.Sleep(200 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "sleep 31.7").Output(); len(strings.TrimSpace(string(out))) > 0 {
		exec.Command("pkill", "-f", "sleep 31.7").Run()
		t.Fatalf("a child survived the deadline: pids %s", out)
	}
}

// Left to itself the CLI thinks at high effort with no bound, and on an
// authoring prompt of 80 KB that ran past thirty minutes without a word
// of text, every time. Each call names its effort and the environment
// caps the thinking budget; both can be turned from the environment.
func TestCallsNameTheirEffortAndCapThinking(t *testing.T) {
	c := &ClaudeCLI{}
	argv := c.Command("author", "SYSTEM")
	got := ""
	for i := 0; i < len(argv)-1; i++ {
		if argv[i] == "--effort" {
			got = argv[i+1]
		}
	}
	if got != "medium" {
		t.Errorf("author effort = %q, want medium by default", got)
	}
	t.Setenv("CHIRON_CLI_EFFORT", "low")
	argv = c.Command("author", "SYSTEM")
	if !strings.Contains(strings.Join(argv, " "), "--effort low") {
		t.Errorf("CHIRON_CLI_EFFORT not honoured: %v", argv)
	}
	env := strings.Join(cliEnv(""), "\n")
	if !strings.Contains(env, "MAX_THINKING_TOKENS=4000") {
		t.Errorf("thinking not capped: %s", env)
	}
	t.Setenv("CHIRON_THINKING_TOKENS", "1024")
	if !strings.Contains(strings.Join(cliEnv(""), "\n"), "MAX_THINKING_TOKENS=1024") {
		t.Error("CHIRON_THINKING_TOKENS not honoured")
	}
}

// Each call writes the CLI's own debug log to a file of its own under the
// config dir, the one record of what the CLI and the API did when a call
// is killed at its deadline; without a config dir there is nowhere for
// it and the flag is left out.
func TestCallsKeepADebugFileUnderTheConfigDir(t *testing.T) {
	c := &ClaudeCLI{ConfigDir: t.TempDir()}
	argv := c.Command("author", "SYSTEM")
	file := ""
	for i := 0; i < len(argv)-1; i++ {
		if argv[i] == "--debug-file" {
			file = argv[i+1]
		}
	}
	if !strings.HasPrefix(file, c.ConfigDir+"/debug/author-") || !strings.HasSuffix(file, ".log") {
		t.Errorf("debug file = %q", file)
	}
	if strings.Contains(strings.Join((&ClaudeCLI{}).Command("author", "S"), " "), "--debug-file") {
		t.Error("a debug file with no config dir to hold it")
	}
}

// The CLI gives the API two minutes to send a first byte, then aborts
// and retries; when the API queues a large request for longer than
// that, every attempt is thrown away and the call only ends at our
// deadline. Once the stream is open it also aborts after three minutes
// with no bytes, which a long think on an authoring prompt exceeds; the
// CLI then retries once, falls back to a non-streaming request, and
// hands back an empty result. The server's calls wait longer for the
// first byte, for a quiet stream, and for the whole request.
func TestCallsWaitLongerForTheFirstByte(t *testing.T) {
	env := strings.Join(cliEnv(""), "\n")
	for _, want := range []string{"CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS=480000", "API_TIMEOUT_MS=1500000",
		"CLAUDE_BYTE_STREAM_IDLE_TIMEOUT_MS=1500000", "CLAUDE_STREAM_IDLE_TIMEOUT_MS=1500000"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %s", want)
		}
	}
	if roleTimeouts["author"] < 40*time.Minute {
		t.Errorf("author deadline %v leaves no room for one long first wait and the reply", roleTimeouts["author"])
	}
}

// The stylist's research runs on text that came from a device and reads
// the web: web search is its only tool, the system prompt is the caller's
// whole, and nothing of the server's own environment goes with it.
func TestResearchSearchesTheWebAndNothingElse(t *testing.T) {
	c := &ClaudeCLI{Model: "m"}
	argv := c.ResearchCommand("SYSTEM")
	flags := map[string]string{}
	for i := 0; i < len(argv)-1; i++ {
		if strings.HasPrefix(argv[i], "--") {
			flags[argv[i]] = argv[i+1]
		}
	}
	if flags["--tools"] != "WebSearch" || flags["--allowedTools"] != "WebSearch" {
		t.Errorf("tools = %q, allowed = %q", flags["--tools"], flags["--allowedTools"])
	}
	if flags["--system-prompt"] != "SYSTEM" {
		t.Errorf("system prompt = %q", flags["--system-prompt"])
	}
	if _, ok := flags["--append-system-prompt"]; ok {
		t.Error("the coding agent's own prompt is still in front")
	}
	if !slicesContains(argv, "--strict-mcp-config") {
		t.Error("the user's MCP servers would come along")
	}

	t.Setenv("CHIRON_AUTH_TOKEN", "rootkey")
	t.Setenv("CHIRON_SPRITE_TOKEN", "x")
	for _, kv := range researchEnv("") {
		if strings.HasPrefix(kv, "CHIRON_") {
			t.Errorf("the research would run with %s", strings.SplitN(kv, "=", 2)[0])
		}
	}
}

func slicesContains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
