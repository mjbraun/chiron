package llm

import (
	"context"
	"encoding/json"
	"github.com/mjbraun/personal-apps/sprite/claudecli"
	"log"
	"os/exec"
	"strings"
	"time"
)

// ClaudeCLI runs the tutor roles through headless `claude -p`, authenticated by
// the user's Claude Code login - subscription billing, no API key on the box.
//
// There is no token-level schema enforcement here: the JSON contract is
// prompt-enforced, extracted, and retried once.
type ClaudeCLI struct {
	// Model, when set, is what every role runs on; otherwise Latest's
	// answer, or claudecli.BuildModel without one.
	Model  string
	Latest *claudecli.Latest
	// ConfigDir, when set, is CLAUDE_CONFIG_DIR for every call: a
	// directory of the server's own, so the user's hooks (which on the
	// sprite call its control plane on every prompt) and any stale
	// credentials there never run under a call. Auth is the token in the
	// environment.
	ConfigDir string
}

// The planner writes a whole syllabus in one call (every unit's concepts,
// prereqs, notes and sources, plus the misconception bank), so it gets a
// long budget: at five minutes a reference-depth book timed out at that
// step three times running. The author's depth variants are longer still:
// a deeper-math file for a 35 KB chapter, written at the CLI's ~33 tokens
// a second with three units in flight, ran past fifteen minutes three
// times on the first sourced book.
var roleTimeouts = map[string]time.Duration{
	"grader":  5 * time.Minute,
	"planner": 40 * time.Minute,
	"author":  40 * time.Minute,
	"editor":  15 * time.Minute,
}

func (c *ClaudeCLI) available() bool {
	// Presence of the binary, not of credentials: the login lives in a file on
	// Linux but in the Keychain on macOS, so probing storage reports "not
	// logged in" on a machine where it works. A real auth failure surfaces
	// through the CLI's own output, which says more than a guess would.
	_, err := exec.LookPath("claude")
	return err == nil
}

func (c *ClaudeCLI) ModelFor(role string) string {
	if c.Model != "" {
		return c.Model
	}
	return c.Latest.Model()
}

func (c *ClaudeCLI) Status() Status {
	if !c.available() {
		return Status{Connected: false, Upstream: "claude-cli", Error: "`claude` not on PATH"}
	}
	return Status{Connected: true, Upstream: "claude-cli", Model: c.ModelFor("")}
}

// Command builds the argv. Exported so the contract below can be tested without
// spending a model call. The prompt is not in it: it goes to the CLI on
// stdin, because the kernel caps one argument at 128 KB and a prompt that
// carries a captured course is longer (exec fails with "argument list too
// long" and nothing is written).
func (c *ClaudeCLI) Command(role, system string) []string {
	argv := []string{
		"claude", "-p",
		"--append-system-prompt", system,
		"--output-format", "json",
		// These roles are pure text generation. With the built-in tools
		// enabled the model can spend its single allowed turn on a tool call;
		// the CLI then exits non-zero as error_max_turns and the generated work
		// is discarded. It also prepends ~17k tokens of tool schemas to every
		// call, which is most of what made grading slow (~55s/item -> ~7s).
		"--tools", "",
		"--max-turns", "1",
		// Left to itself the CLI thinks at high effort with no bound, and
		// on an authoring prompt of 80 KB that ran past thirty minutes
		// without a word of text, every time; at low effort the same call
		// finished in 82 seconds. Medium unless the environment says.
		"--effort", claudecli.Effort(),
		"--model", c.ModelFor(role),
	}
	if c.ConfigDir != "" {
		// The CLI's own debug log, per call: on a timeout its tail is the
		// record of what the CLI and the API were doing.
		argv = append(argv, "--debug-file", claudecli.DebugFile(c.ConfigDir, role))
	}
	return argv
}

func (c *ClaudeCLI) Structured(role, system, user string, schema map[string]any,
	schemaName string, out any) error {
	if !c.available() {
		return Errorf("claude-cli: `claude` not on PATH")
	}
	schemaJSON, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	prompt := user + "\n\nRespond with ONLY a single JSON object matching this JSON Schema - " +
		"no prose, no code fences, no tool use:\n" + string(schemaJSON)

	timeout, ok := roleTimeouts[role]
	if !ok {
		timeout = 4 * time.Minute
	}
	lastErr := "unknown"
	for attempt := range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		// The prompt carries learner and corpus text, and on the sprite some of
		// it arrives from a client. It is written to the CLI's stdin, and the
		// argv goes to exec directly, never through a shell, so there is
		// nothing to inject into: no word splitting, no globbing, no
		// metacharacters. Building a command string and handing it to `sh -c`
		// is what would make this dangerous.
		argv := c.Command(role, system)
		started := time.Now()
		stdout, err := claudecli.Run(ctx, argv, prompt, claudecli.Env(c.ConfigDir))
		cancel()
		took := time.Since(started).Round(time.Second)

		if ctx.Err() == context.DeadlineExceeded {
			log.Printf("claude-cli %s: %d KB prompt, timed out after %v: %v\n%s", role, len(prompt)/1024, took, err, claudecli.DebugTail(argv))
			return Errorf("claude-cli: timed out (%s) after %v", role, took)
		}
		log.Printf("claude-cli %s: %d KB prompt, %d KB reply in %v", role, len(prompt)/1024, len(stdout)/1024, took)
		claudecli.Forget(argv)
		if err != nil {
			// With --output-format json the CLI reports the cause on stdout,
			// so stderr alone leaves a bare "exit 1".
			detail := strings.TrimSpace(string(stdout))
			if ee, isExit := err.(*exec.ExitError); isExit && len(ee.Stderr) > 0 {
				detail = strings.TrimSpace(string(ee.Stderr))
			}
			lastErr = claudecli.Tail(detail, 400)
			if lastErr == "" {
				lastErr = err.Error()
			}
			continue
		}
		var envelope struct {
			Result string `json:"result"`
		}
		if err := json.Unmarshal(stdout, &envelope); err != nil {
			lastErr = "unreadable envelope: " + err.Error()
			continue
		}
		if err := unmarshalLoose(envelope.Result, out); err != nil {
			lastErr = "unparseable output: " + err.Error()
			if attempt == 0 {
				prompt += "\n\nYour previous reply was not a valid bare JSON object. " +
					"Return ONLY the JSON object."
			}
			continue
		}
		return nil
	}
	return Errorf("claude-cli: %s", lastErr)
}
