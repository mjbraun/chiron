package llm

import (
	"context"
	"errors"
	"github.com/mjbraun/personal-apps/sprite/claudecli"
	"os"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// claudecli.BuildModel is what every role runs on, grading, planning and authoring
// alike, through the Claude Code CLI or the API, unless the config names
// another: the newest Fable the build knew. Latest (models.go) asks the
// API for a newer one, so the author follows the line's releases.

// DefaultAnthropicModel is what the server runs on when it talks to the API
// directly rather than through the Claude Code CLI.
const DefaultAnthropicModel = claudecli.BuildModel

// DefaultVisionModel reads handwriting when the server talks to the API.
const DefaultVisionModel = claudecli.BuildModel

// Anthropic is the direct-API backend, used when the server runs somewhere with
// a key rather than a Claude Code login.
type Anthropic struct {
	// Model, when set, is what every role runs on; otherwise Latest's
	// answer, or claudecli.BuildModel without one.
	Model  string
	Latest *claudecli.Latest
	client *anthropic.Client
	err    string
}

type roleLimit struct {
	maxTokens int64
	effort    anthropic.OutputConfigEffort
}

// max_tokens caps thinking and response text together, so these sit well above
// the JSON payloads themselves.
var anthropicLimits = map[string]roleLimit{
	"grader":  {4000, anthropic.OutputConfigEffortMedium},
	"planner": {6000, anthropic.OutputConfigEffortMedium},
	"author":  {16000, anthropic.OutputConfigEffortHigh},
	// A copyediting pass over a whole draft can flag dozens of passages.
	"editor": {16000, anthropic.OutputConfigEffortMedium},
}

func NewAnthropic(model string) *Anthropic {
	a := &Anthropic{Model: model}
	if os.Getenv("ANTHROPIC_API_KEY") == "" && os.Getenv("ANTHROPIC_AUTH_TOKEN") == "" {
		a.err = "no credentials: set ANTHROPIC_API_KEY"
		return a
	}
	c := anthropic.NewClient(option.WithMaxRetries(2))
	a.client = &c
	return a
}

// ModelFor names the model every role runs on here.
func (a *Anthropic) ModelFor(role string) string {
	if a.Model != "" {
		return a.Model
	}
	return a.Latest.Model()
}

func (a *Anthropic) Status() Status {
	return Status{
		Connected: a.client != nil,
		Upstream:  "anthropic",
		Model:     a.ModelFor(""),
		Error:     a.err,
	}
}

func (a *Anthropic) Structured(role, system, user string, schema map[string]any,
	schemaName string, out any) error {
	if a.client == nil {
		return Errorf("anthropic: %s", a.err)
	}
	limits, ok := anthropicLimits[role]
	if !ok {
		limits = anthropicLimits["planner"]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	msg, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(a.ModelFor(role)),
		MaxTokens: limits.maxTokens,
		System:    []anthropic.TextBlockParam{{Text: system}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(user)),
		},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: limits.effort,
			Format: anthropic.JSONOutputFormatParam{Schema: strictSchema(schema)},
		},
	})
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			return Errorf("anthropic: %s", apiErr.Error())
		}
		return Errorf("anthropic: %v", err)
	}
	if msg.StopReason == anthropic.StopReasonRefusal {
		return Errorf("anthropic: request refused by safety classifiers")
	}
	for _, block := range msg.Content {
		if text := block.Text; text != "" {
			return unmarshalLoose(text, out)
		}
	}
	return Errorf("anthropic: empty response")
}
