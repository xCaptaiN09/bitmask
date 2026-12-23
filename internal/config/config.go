package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

const (
	// DefaultEffort is the default session reasoning effort.
	DefaultEffort = "medium"

	defaultAnthropicModel = "claude-sonnet-5-5"
	defaultOpenAIModel    = "gpt-5.6"
)

// Config holds process startup configuration. Session-scoped changes such as
// /effort never mutate persisted global config.
type Config struct {
	Provider               string
	BaseURL                string
	APIKey                 string
	APIKeyEnv              string
	Model                  string
	Mode                   session.Mode
	Effort                 string
	MaxTokens              int
	SessionsDir            string
	WorkDir                string
	AutoApprove            bool
	UseRollingCacheControl bool
	EnablePromptCacheKey   *bool
	EnableStreamOptions    *bool
}

// LoadFromEnv returns Config seeded with defaults and environment variables.
func LoadFromEnv() Config {
	wd, _ := os.Getwd()
	if wd != "" {
		if abs, err := filepath.Abs(wd); err == nil {
			wd = filepath.Clean(abs)
		}
	}

	prov := strings.ToLower(strings.TrimSpace(os.Getenv("BITMASK_PROVIDER")))
	if prov == "" {
		switch {
		case strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")) != "":
			prov = "anthropic"
		case strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != "":
			prov = "openai"
		default:
			prov = "anthropic"
		}
	}

	model := strings.TrimSpace(os.Getenv("BITMASK_MODEL"))
	if model == "" {
		model = DefaultModel(prov)
	}

	mode := session.Mode(strings.ToLower(strings.TrimSpace(os.Getenv("BITMASK_MODE"))))
	if mode != session.ModeFrontier && mode != session.ModeGuided {
		mode = session.ModeGuided
	}

	effort := strings.ToLower(strings.TrimSpace(os.Getenv("BITMASK_EFFORT")))
	if _, err := ValidateEffort(effort); err != nil {
		effort = DefaultEffort
	}

	sessionsDir := strings.TrimSpace(os.Getenv("BITMASK_SESSIONS_DIR"))
	if sessionsDir == "" {
		sessionsDir = session.DefaultSessionsDir()
	}

	return Config{
		Provider:               prov,
		BaseURL:                strings.TrimSpace(os.Getenv("BITMASK_BASE_URL")),
		APIKey:                 strings.TrimSpace(os.Getenv("BITMASK_API_KEY")),
		Model:                  model,
		Mode:                   mode,
		Effort:                 effort,
		SessionsDir:            sessionsDir,
		WorkDir:                wd,
		UseRollingCacheControl: envBool("BITMASK_ROLLING_CACHE"),
	}
}

// DefaultModel returns the default model ID for providerName.
func DefaultModel(providerName string) string {
	switch strings.ToLower(strings.TrimSpace(providerName)) {
	case "openai":
		return defaultOpenAIModel
	default:
		return defaultAnthropicModel
	}
}

// ValidateEffort checks that effort is one of low, medium, high, or max.
func ValidateEffort(effort string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(effort))
	switch e {
	case "low", "medium", "high", "max":
		return e, nil
	default:
		return "", fmt.Errorf("invalid effort %q (expected low, medium, high, or max)", effort)
	}
}

// ValidateMode checks that mode is frontier or guided.
func ValidateMode(mode string) (session.Mode, error) {
	m := session.Mode(strings.ToLower(strings.TrimSpace(mode)))
	switch m {
	case session.ModeFrontier, session.ModeGuided:
		return m, nil
	default:
		return "", fmt.Errorf("invalid mode %q (expected frontier or guided)", mode)
	}
}

// BuildProvider constructs the configured SSE provider client with decoupled auth.
func BuildProvider(cfg Config) (provider.Provider, error) {
	provName := strings.ToLower(strings.TrimSpace(cfg.Provider))
	switch provName {
	case "anthropic":
		var auth provider.AuthProvider
		switch {
		case cfg.APIKey != "":
			auth = provider.NewAnthropicAPIKeyAuth(cfg.APIKey)
		case cfg.APIKeyEnv != "":
			auth = provider.NewAnthropicEnvAuth(cfg.APIKeyEnv)
		default:
			auth = provider.NewAnthropicEnvAuth("ANTHROPIC_API_KEY")
		}
		return provider.NewAnthropicClient(provider.AnthropicConfig{
			BaseURL:                cfg.BaseURL,
			Auth:                   auth,
			UseRollingCacheControl: cfg.UseRollingCacheControl,
		}), nil

	case "openai":
		var auth provider.AuthProvider
		switch {
		case cfg.APIKey != "":
			auth = provider.NewBearerAPIKeyAuth(cfg.APIKey)
		case cfg.APIKeyEnv != "":
			auth = provider.NewBearerEnvAuth(cfg.APIKeyEnv)
		case cfg.BaseURL != "" && strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) == "":
			auth = provider.NoAuth{}
		default:
			auth = provider.NewBearerEnvAuth("OPENAI_API_KEY")
		}
		return provider.NewOpenAIChatClient(provider.OpenAIConfig{
			BaseURL:              cfg.BaseURL,
			Auth:                 auth,
			EnablePromptCacheKey: cfg.EnablePromptCacheKey,
			EnableStreamOptions:  cfg.EnableStreamOptions,
		}), nil

	default:
		return nil, fmt.Errorf("unsupported provider %q (expected anthropic or openai)", cfg.Provider)
	}
}

func envBool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
