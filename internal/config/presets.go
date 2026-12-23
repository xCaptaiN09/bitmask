package config

// ProviderPreset defines a friendly zero-URL setup preset.
type ProviderPreset struct {
	ID            string
	Name          string
	Tag           string
	Description   string
	Provider      string // "anthropic" or "openai"
	BaseURL       string
	EnvVar        string
	NoKey         bool
	NeedsURL      bool
	AskRolling    bool
	Models        []string
	DefaultModel  string
}

// Presets returns the built-in setup presets shown in the interactive wizard.
func Presets() []ProviderPreset {
	return []ProviderPreset{
		{
			ID:           "gemini",
			Name:         "Gemini",
			Tag:          "FREE TIER",
			Description:  "Google AI Studio via OpenAI-compatible API",
			Provider:     "openai",
			BaseURL:      "https://generativelanguage.googleapis.com/v1beta/openai/",
			EnvVar:       "GEMINI_API_KEY",
			Models:       []string{"gemini-2.5-flash", "gemini-2.5-pro", "gemini-2.0-flash"},
			DefaultModel: "gemini-2.5-flash",
		},
		{
			ID:           "anthropic",
			Name:         "Anthropic",
			Tag:          "CACHING",
			Description:  "Claude direct API with automatic cache_control",
			Provider:     "anthropic",
			BaseURL:      "",
			EnvVar:       "ANTHROPIC_API_KEY",
			Models:       []string{"claude-sonnet-4-6", "claude-opus-4-6", "claude-haiku-4-5", "claude-sonnet-5-5"},
			DefaultModel: "claude-sonnet-4-6",
		},
		{
			ID:           "openai",
			Name:         "OpenAI",
			Tag:          "DIRECT",
			Description:  "OpenAI API with stable prompt_cache_key",
			Provider:     "openai",
			BaseURL:      "",
			EnvVar:       "OPENAI_API_KEY",
			Models:       []string{"gpt-4.1", "gpt-5", "o4-mini", "gpt-5.6"},
			DefaultModel: "gpt-4.1",
		},
		{
			ID:           "deepseek",
			Name:         "DeepSeek",
			Tag:          "CHEAP",
			Description:  "DeepSeek API with cache-hit token tracking",
			Provider:     "openai",
			BaseURL:      "https://api.deepseek.com/v1",
			EnvVar:       "DEEPSEEK_API_KEY",
			Models:       []string{"deepseek-chat", "deepseek-reasoner"},
			DefaultModel: "deepseek-chat",
		},
		{
			ID:           "openrouter",
			Name:         "OpenRouter",
			Tag:          "MULTI",
			Description:  "Unified API across Claude, GPT, Gemini & open models",
			Provider:     "openai",
			BaseURL:      "https://openrouter.ai/api/v1",
			EnvVar:       "OPENROUTER_API_KEY",
			Models:       []string{"anthropic/claude-sonnet-4.5", "openai/gpt-4.1", "google/gemini-2.5-flash"},
			DefaultModel: "anthropic/claude-sonnet-4.5",
		},
		{
			ID:           "ollama",
			Name:         "Ollama",
			Tag:          "LOCAL",
			Description:  "Local OpenAI-compatible server (no API key)",
			Provider:     "openai",
			BaseURL:      "http://localhost:11434/v1",
			NoKey:        true,
			Models:       []string{"qwen2.5-coder", "deepseek-r1", "llama3.2"},
			DefaultModel: "qwen2.5-coder",
		},
		{
			ID:           "custom",
			Name:         "Custom",
			Tag:          "RELAY",
			Description:  "Any OpenAI- or Anthropic-compatible endpoint",
			Provider:     "openai",
			EnvVar:       "BITMASK_API_KEY",
			NeedsURL:     true,
			AskRolling:   true,
			Models:       []string{},
			DefaultModel: "",
		},
	}
}
