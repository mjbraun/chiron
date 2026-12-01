package llm

import (
	"os"

	"github.com/mjbraun/personal-apps/sprite/claudecli"
)

// FactoryConfig is the slice of config.yaml the factory needs.
type FactoryConfig struct {
	Provider       string     `yaml:"provider"`
	AnthropicModel string     `yaml:"anthropic_model"`
	ClaudeCLIModel string     `yaml:"claude_cli_model"`
	Upstreams      []Upstream `yaml:"upstreams"`
	LLM            Config     `yaml:"llm"`
	// CLIConfigDir is the Claude CLI's own configuration directory for the
	// server's calls, kept apart from the user's (whose hooks and stale
	// credentials would otherwise run under every call).
	CLIConfigDir string `yaml:"-"`
}

// New picks a backend: "anthropic" for the direct API, "claude-cli" for
// headless Claude Code on a subscription, anything else for the
// OpenAI-compatible chain (LM Studio, the offline flight path).
//
// CHIRON_PROVIDER overrides the configured provider so a test or an authoring
// run can choose an engine without editing the config the server boots from.
func New(cfg FactoryConfig) Chain {
	provider := cfg.Provider
	if env := os.Getenv("CHIRON_PROVIDER"); env != "" {
		provider = env
	}
	switch provider {
	case "anthropic":
		a := NewAnthropic(cfg.AnthropicModel)
		a.Latest = claudecli.NewLatest()
		return a
	case "claude-cli":
		// An empty model means the newest of the book's family for every
		// role, claudecli.BuildModel when the API cannot say.
		return &ClaudeCLI{Model: cfg.ClaudeCLIModel, ConfigDir: cfg.CLIConfigDir, Latest: claudecli.NewLatest()}
	default:
		return NewOpenAIChain(cfg.Upstreams, cfg.LLM)
	}
}
