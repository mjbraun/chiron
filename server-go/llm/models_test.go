package llm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// The book is written on the Fable line; a Mythos or Opus released later
// is not it, and a Fable released earlier is not the newest.
func TestNewestPicksTheNewestFable(t *testing.T) {
	models := []anthropic.ModelInfo{
		{ID: "claude-mythos-5-2", CreatedAt: at("2026-11-09T18:30:00Z")},
		{ID: "claude-fable-5-1", CreatedAt: at("2026-08-28T00:00:00Z")},
		{ID: "claude-opus-5-5", CreatedAt: at("2026-09-21T16:24:00Z")},
		{ID: "claude-fable-5-2", CreatedAt: at("2026-11-09T18:30:00Z")},
		{ID: "claude-fable-5", CreatedAt: at("2026-06-07T00:00:00Z")},
	}
	if got := newest(models); got != "claude-fable-5-2" {
		t.Errorf("newest = %q, want claude-fable-5-2", got)
	}
	if got := newest(models[:1]); got != "" {
		t.Errorf("no Fable in the list should give nothing, got %q", got)
	}
	// Same release moment: the higher version wins, so a point release
	// listed beside its predecessor is not a coin toss.
	tie := []anthropic.ModelInfo{
		{ID: "claude-fable-5-2", CreatedAt: at("2026-11-09T18:30:00Z")},
		{ID: "claude-fable-5-10", CreatedAt: at("2026-11-09T18:30:00Z")},
	}
	if got := newest(tie); got != "claude-fable-5-10" {
		t.Errorf("tie = %q, want claude-fable-5-10", got)
	}
}

// Latest asks the API once per interval, keeps the answer, and when the
// API cannot be reached stays on the model it last knew of (the build's
// own at first) while trying again sooner.
func TestLatestKeepsItsAnswerAndFallsBack(t *testing.T) {
	now := at("2026-11-10T12:00:00Z")
	calls := 0
	var fail error
	answer := []anthropic.ModelInfo{{ID: "claude-fable-5-2", CreatedAt: at("2026-11-09T18:30:00Z")}}
	l := &Latest{
		List: func(ctx context.Context) ([]anthropic.ModelInfo, error) {
			calls++
			if fail != nil {
				return nil, fail
			}
			return answer, nil
		},
		Every: time.Hour, Retry: 10 * time.Minute,
		now: func() time.Time { return now },
	}
	fail = errors.New("api down")
	if got := l.Model(); got != BookModel {
		t.Errorf("with the API down the build's model stands, got %q", got)
	}
	if calls != 1 {
		t.Fatalf("one check expected, %d made", calls)
	}
	now = now.Add(5 * time.Minute)
	l.Model()
	if calls != 1 {
		t.Errorf("a failed check is not retried inside its retry interval, %d checks", calls)
	}
	fail = nil
	now = now.Add(10 * time.Minute)
	if got := l.Model(); got != "claude-fable-5-2" {
		t.Errorf("after the retry interval the API is asked again, got %q", got)
	}
	if calls != 2 {
		t.Fatalf("two checks expected, %d made", calls)
	}
	now = now.Add(30 * time.Minute)
	l.Model()
	if calls != 2 {
		t.Errorf("a good answer is kept for its interval, %d checks", calls)
	}
	// The API goes away again: the last answer stands, not the build's.
	fail = errors.New("api down")
	now = now.Add(time.Hour)
	if got := l.Model(); got != "claude-fable-5-2" || calls != 3 {
		t.Errorf("after a failed recheck the last answer stands, got %q after %d checks", got, calls)
	}
	// A list with no Fable in it is not an answer either.
	fail = nil
	answer = []anthropic.ModelInfo{{ID: "claude-opus-5-5"}}
	now = now.Add(time.Hour)
	if got := l.Model(); got != "claude-fable-5-2" {
		t.Errorf("a list without the family keeps the last answer, got %q", got)
	}
	// Nothing asked is nothing checked: a nil Latest is the build's model.
	var none *Latest
	if got := none.Model(); got != BookModel {
		t.Errorf("nil Latest = %q, want %q", got, BookModel)
	}
}

// Without credentials there is nothing to ask, and tests never reach
// the network.
func TestNewLatestNeedsCredentials(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	if NewLatest() != nil {
		t.Error("no credentials should mean no finder")
	}
}

type fixedLatest struct{ model string }

func (f fixedLatest) list(ctx context.Context) ([]anthropic.ModelInfo, error) {
	return []anthropic.ModelInfo{{ID: f.model, CreatedAt: at("2026-11-09T18:30:00Z")}}, nil
}

// Both backends run every role on what Latest finds, when they have one.
func TestBackendsFollowLatest(t *testing.T) {
	l := &Latest{List: fixedLatest{"claude-fable-9"}.list}
	cli := &ClaudeCLI{Latest: l}
	if got := cli.ModelFor("author"); got != "claude-fable-9" {
		t.Errorf("cli follows %q", got)
	}
	if st := cli.Status(); st.Connected && st.Model != "claude-fable-9" {
		t.Errorf("cli status names %q", st.Model)
	}
	argv := cli.Command("author", "p", "s")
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
