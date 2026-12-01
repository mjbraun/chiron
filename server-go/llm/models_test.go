package llm

import (
	"context"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/mjbraun/personal-apps/sprite/claudecli"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

type fixedLatest struct{ model string }

func (f fixedLatest) list(ctx context.Context) ([]anthropic.ModelInfo, error) {
	return []anthropic.ModelInfo{{ID: f.model, CreatedAt: at("2026-11-09T18:30:00Z")}}, nil
}

// Both backends run every role on what Latest finds, when they have one.
func TestBackendsFollowLatest(t *testing.T) {
	l := &claudecli.Latest{List: fixedLatest{"claude-fable-9"}.list}
	cli := &ClaudeCLI{Latest: l}
	if got := cli.ModelFor("author"); got != "claude-fable-9" {
		t.Errorf("cli follows %q", got)
	}
	if st := cli.Status(); st.Connected && st.Model != "claude-fable-9" {
		t.Errorf("cli status names %q", st.Model)
	}
	argv := cli.Command("author", "s")
	if got := argv[len(argv)-1]; got != "claude-fable-9" {
		t.Errorf("cli command runs %q", got)
	}
	api := NewAnthropic("")
	api.Latest = l
	if got := api.ModelFor("author"); got != "claude-fable-9" {
		t.Errorf("api follows %q", got)
	}
	if st := api.Status(); st.Model != "claude-fable-9" {
		t.Errorf("api status names %q", st.Model)
	}
	pinned := NewAnthropic("claude-haiku-5-5")
	pinned.Latest = l
	if got := pinned.ModelFor("author"); got != "claude-haiku-5-5" {
		t.Errorf("a configured model wins, got %q", got)
	}
}
