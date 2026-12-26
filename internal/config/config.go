package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	bitmaskauth "github.com/xCaptaiN09/bitmask/internal/auth"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

const (
	// DefaultEffort is the default session reasoning effort.
	DefaultEffort = "medium"

	defaultAnthropicModel = "claude-sonnet-5-5"
	defaultOpenAIModel    = "gpt-5.6"
)

// Config holds process startup configuration. Session-scoped changes persist
// to the last-used state (last.json), never to the /setup defaults (config.json).
type Config struct {
	ConfigPath             string
	ConfigExists           bool
	LastPath               string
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
	Checkpoints            bool
	Sandbox                string
	Redact                 bool
	VerifyCommand          string
	Diagnostics            string
	Keepalive              bool
	Accent                 string
	Permissions            string
	ShowThinking           bool
}

// LoadFromEnv loads config with precedence: env vars > config file > defaults.
func LoadFromEnv() Config {
	cfg, _ := Load(DefaultConfigPath())
	return cfg
}

// Load reads config from path, overlays env vars, and applies built-in defaults.
func Load(configPath string) (Config, error) {
	if strings.TrimSpace(configPath) == "" {
		configPath = DefaultConfigPath()
	}
	wd, _ := os.Getwd()
	if wd != "" {
		if abs, err := filepath.Abs(wd); err == nil {
			wd = filepath.Clean(abs)
		}
	}

	fc, exists, loadErr := LoadFile(configPath)
	lastPath := DefaultLastPath()
	last, _, _ := LoadLast(lastPath) // corrupt/missing last state never blocks startup

	envProv := strings.ToLower(strings.TrimSpace(os.Getenv("BITMASK_PROVIDER")))
	fileProv := strings.ToLower(strings.TrimSpace(fc.Provider))
	prov := envProv
	var lastPreset *ProviderPreset
	if prov == "" && strings.TrimSpace(last.Provider) != "" {
		lastPreset = PresetByID(last.Provider)
		if lastPreset != nil {
			prov = lastPreset.Provider
		} else {
			prov = strings.ToLower(strings.TrimSpace(last.Provider))
		}
	}
	if prov == "" {
		prov = fileProv
	}
	if prov == "" {
		switch {
		case strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")) != "":
			prov = "anthropic"
		case strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != "":
			prov = "openai"
		case strings.TrimSpace(os.Getenv("GEMINI_API_KEY")) != "":
			prov = "gemini"
		default:
			if s, err := bitmaskauth.Load(); err == nil {
				if _, ok := s.Get("codex"); ok {
					prov = "codex"
				} else if _, ok := s.Get("antigravity"); ok {
					prov = "antigravity"
				}
			}
			if prov == "" {
				prov = "anthropic"
			}
		}
	}

	// Only inherit provider-specific fields from config.json when the active
	// provider matches the file's provider so keys/models/URLs never leak across providers.
	sameFileProv := fileProv == "" || prov == fileProv

	baseURL := strings.TrimSpace(os.Getenv("BITMASK_BASE_URL"))
	if baseURL == "" {
		switch {
		case lastPreset != nil && !lastPreset.NeedsURL:
			baseURL = lastPreset.BaseURL
		case lastPreset != nil && lastPreset.NeedsURL && fileProv == lastPreset.Provider:
			baseURL = strings.TrimSpace(fc.BaseURL) // custom relay keeps the saved endpoint
		case sameFileProv:
			baseURL = strings.TrimSpace(fc.BaseURL)
		}
	}

	apiKey := strings.TrimSpace(os.Getenv("BITMASK_API_KEY"))
	apiKeyEnv := ""
	if sameFileProv {
		apiKeyEnv = strings.TrimSpace(fc.APIKeyEnv)
		if apiKey == "" {
			apiKey = strings.TrimSpace(fc.APIKey)
		}
	}
	if apiKeyEnv == "" && lastPreset != nil && lastPreset.EnvVar != "" {
		apiKeyEnv = lastPreset.EnvVar
	}

	presetID := PresetIDFor(Config{Provider: prov, BaseURL: baseURL})
	model := strings.TrimSpace(os.Getenv("BITMASK_MODEL"))
	if model == "" {
		model = strings.TrimSpace(last.Models[presetID])
	}
	if model == "" && sameFileProv {
		model = strings.TrimSpace(fc.Model)
	}
	if model == "" && lastPreset != nil && lastPreset.DefaultModel != "" {
		model = lastPreset.DefaultModel
	}
	if model == "" {
		model = DefaultModel(prov)
	}

	rawMode := strings.ToLower(strings.TrimSpace(os.Getenv("BITMASK_MODE")))
	if rawMode == "" {
		rawMode = strings.ToLower(strings.TrimSpace(last.Mode))
	}
	if rawMode == "" {
		rawMode = strings.ToLower(strings.TrimSpace(fc.Mode))
	}
	mode := session.Mode(rawMode)
	if mode != session.ModeFrontier && mode != session.ModeGuided {
		mode = session.ModeGuided
	}

	effort := strings.ToLower(strings.TrimSpace(os.Getenv("BITMASK_EFFORT")))
	if effort == "" {
		effort = strings.ToLower(strings.TrimSpace(last.Efforts[presetID]))
	}
	if effort == "" {
		effort = strings.ToLower(strings.TrimSpace(fc.Effort))
	}
	if _, err := ValidateEffort(effort); err != nil {
		effort = DefaultEffort
	}

	sessionsDir := strings.TrimSpace(os.Getenv("BITMASK_SESSIONS_DIR"))
	if sessionsDir == "" {
		sessionsDir = session.DefaultSessionsDir()
	}

	rolling := sameFileProv && fc.UseRollingCacheControl
	if strings.TrimSpace(os.Getenv("BITMASK_ROLLING_CACHE")) != "" {
		rolling = envBool("BITMASK_ROLLING_CACHE")
	}

	checkpoints := true
	if fc.Checkpoints != nil {
		checkpoints = *fc.Checkpoints
	}
	if v := strings.TrimSpace(os.Getenv("BITMASK_CHECKPOINTS")); v != "" {
		checkpoints = envBool("BITMASK_CHECKPOINTS")
	}
	sandboxMode := strings.ToLower(strings.TrimSpace(last.Sandbox))
	if sandboxMode == "" {
		sandboxMode = strings.ToLower(strings.TrimSpace(fc.Sandbox))
	}
	if v := strings.TrimSpace(os.Getenv("BITMASK_SANDBOX")); v != "" {
		sandboxMode = strings.ToLower(v)
	}
	if sandboxMode == "" {
		sandboxMode = "off"
	}
	redactOn := true
	if fc.Redact != nil {
		redactOn = *fc.Redact
	}
	if v := strings.TrimSpace(os.Getenv("BITMASK_REDACT")); v != "" {
		redactOn = envBool("BITMASK_REDACT")
	}
	diagnostics := strings.ToLower(strings.TrimSpace(fc.Diagnostics))
	if diagnostics == "" {
		diagnostics = "auto"
	}

	permissions := strings.ToLower(strings.TrimSpace(last.Permissions))
	switch permissions {
	case "approval", "auto", "full":
	default:
		permissions = "approval"
	}

	return Config{
		ConfigPath:             configPath,
		ConfigExists:           exists,
		LastPath:               lastPath,
		Provider:               prov,
		BaseURL:                baseURL,
		APIKey:                 apiKey,
		APIKeyEnv:              apiKeyEnv,
		Model:                  model,
		Mode:                   mode,
		Effort:                 effort,
		SessionsDir:            sessionsDir,
		WorkDir:                wd,
		UseRollingCacheControl: rolling,
		Checkpoints:            checkpoints,
		Sandbox:                sandboxMode,
		Redact:                 redactOn,
		VerifyCommand:          strings.TrimSpace(fc.VerifyCommand),
		Diagnostics:            diagnostics,
		Keepalive:              fc.Keepalive,
		Accent:                 strings.TrimSpace(fc.Accent),
		Permissions:            permissions,
		ShowThinking:           last.Thinking != nil && *last.Thinking,
	}, loadErr
}

// DefaultModel returns the default model ID for providerName.
func DefaultModel(providerName string) string {
	switch strings.ToLower(strings.TrimSpace(providerName)) {
	case "openai":
		return defaultOpenAIModel
	case "gemini":
		return "gemini-2.5-flash"
	case "codex":
		return "gpt-6-astra"
	case "antigravity":
		return "gemini-3-flash"
	default:
		return defaultAnthropicModel
	}
}

// ModelsFor returns the static preset model list matching cfg's provider
// family and base URL. Used as the /model fallback when the provider has no
// live catalog or the catalog request fails.
func ModelsFor(cfg Config) []string {
	family := strings.ToLower(strings.TrimSpace(cfg.Provider))
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	var fallback []string
	for _, p := range Presets() {
		if p.Provider != family || len(p.Models) == 0 {
			continue
		}
		if strings.TrimRight(p.BaseURL, "/") == base {
			return p.Models
		}
		if p.BaseURL == "" && fallback == nil {
			fallback = p.Models
		}
	}
	return fallback
}

// ValidateEffort checks that effort is a known reasoning level. The live
// plan catalog is the source of truth for which levels a model accepts;
// this set is the union across providers (codex adds minimal/xhigh/ultra).
func ValidateEffort(effort string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(effort))
	switch e {
	case "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		return e, nil
	default:
		return "", fmt.Errorf("invalid effort %q (expected minimal, low, medium, high, xhigh, max, or ultra)", effort)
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

	case "gemini":
		var auth provider.AuthProvider
		switch {
		case cfg.APIKey != "":
			auth = provider.StaticHeaderAuth{Header: "x-goog-api-key", Value: cfg.APIKey}
		case cfg.APIKeyEnv != "":
			auth = provider.EnvHeaderAuth{Header: "x-goog-api-key", EnvVar: cfg.APIKeyEnv}
		default:
			auth = provider.EnvHeaderAuth{Header: "x-goog-api-key", EnvVar: "GEMINI_API_KEY"}
		}
		return provider.NewGeminiClient(provider.GeminiConfig{
			BaseURL: cfg.BaseURL,
			Auth:    auth,
		}), nil

	case "codex":
		return provider.NewCodexClient(provider.CodexConfig{
			BaseURL: cfg.BaseURL,
			Auth: &bitmaskauth.BearerAuth{
				Provider: "codex",
				Refresh:  bitmaskauth.RefreshCodex,
				Headers: func(c bitmaskauth.Credential) map[string]string {
					return map[string]string{"ChatGPT-Account-ID": c.AccountID}
				},
			},
		}), nil

	case "antigravity":
		projectID := ""
		if s, err := bitmaskauth.Load(); err == nil {
			if c, ok := s.Get("antigravity"); ok {
				projectID = c.ProjectID
			}
		}
		return provider.NewGeminiClient(provider.GeminiConfig{
			BaseURL:     cfg.BaseURL,
			Antigravity: true,
			ProjectID:   projectID,
			UserAgent:   bitmaskauth.AntigravityUserAgent,
			Auth: &bitmaskauth.BearerAuth{
				Provider: "antigravity",
				Refresh:  bitmaskauth.RefreshAntigravity,
			},
		}), nil

	default:
		return nil, fmt.Errorf("unsupported provider %q (expected anthropic, openai, gemini, codex, antigravity)", cfg.Provider)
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
