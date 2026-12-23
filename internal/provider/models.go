package provider

import "strings"

// Pricing holds USD rates per 1M tokens. Zero means pricing is unknown/unconfigured.
type Pricing struct {
	InputPerM      float64
	OutputPerM     float64
	CacheReadPerM  float64
	CacheWritePerM float64
}

// ModelCaps captures provider/model caching, effort, and window capabilities as data.
type ModelCaps struct {
	Provider               string
	MinCacheTokens         int
	MaxBreakpoints         int
	SupportsTopLevelCache  bool
	SupportsPromptCacheKey bool
	SupportsStreamOptions  bool
	SupportsEffort         bool
	EffortCacheSafe        bool
	ContextWindow          int
	DefaultMaxTokens       int
	Pricing                Pricing
}

type modelCapRule struct {
	provider string
	prefix   string
	caps     ModelCaps
}

// Data-driven capability table ordered most-specific prefix first.
// Unknown models fall back to conservative defaults.
var modelCapTable = []modelCapRule{
	// Anthropic 5.x family (spec: 512 min cache tokens, max 4 breakpoints).
	{provider: "anthropic", prefix: "claude-opus-5", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 512, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: true, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	{provider: "anthropic", prefix: "claude-sonnet-5", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 512, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: true, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	{provider: "anthropic", prefix: "claude-haiku-5", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 512, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: true, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	{provider: "anthropic", prefix: "claude-fable-5", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 512, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: true, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	{provider: "anthropic", prefix: "claude-mythos-5", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 512, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: true, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	// Anthropic 4.x family.
	{provider: "anthropic", prefix: "claude-opus-4-8", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 1024, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: true, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	{provider: "anthropic", prefix: "claude-opus-4-7", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 2048, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: true, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	{provider: "anthropic", prefix: "claude-opus-4", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 4096, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: false, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	{provider: "anthropic", prefix: "claude-sonnet-4-6", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 1024, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: true, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	{provider: "anthropic", prefix: "claude-haiku-4-5", caps: ModelCaps{
		Provider: "anthropic", MinCacheTokens: 4096, MaxBreakpoints: 4,
		SupportsTopLevelCache: true, SupportsEffort: false, EffortCacheSafe: false,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	// OpenAI GPT-6 family (subscription catalog: 272K window, cache-safe effort).
	{provider: "openai", prefix: "gpt-6", caps: ModelCaps{
		Provider: "openai", MinCacheTokens: 1024,
		SupportsPromptCacheKey: true, SupportsStreamOptions: true,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 272_000, DefaultMaxTokens: 8192,
	}},
	// OpenAI GPT-5.6+ family (spec: 1024 min cache tokens, prompt_cache_key, cache-safe effort).
	{provider: "openai", prefix: "gpt-5.6", caps: ModelCaps{
		Provider: "openai", MinCacheTokens: 1024,
		SupportsPromptCacheKey: true, SupportsStreamOptions: true,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 272_000, DefaultMaxTokens: 8192,
	}},
	{provider: "openai", prefix: "gpt-5", caps: ModelCaps{
		Provider: "openai", MinCacheTokens: 1024,
		SupportsPromptCacheKey: true, SupportsStreamOptions: true,
		SupportsEffort: true, EffortCacheSafe: false,
		ContextWindow: 272_000, DefaultMaxTokens: 8192,
	}},
	{provider: "openai", prefix: "gpt-4", caps: ModelCaps{
		Provider: "openai", MinCacheTokens: 1024,
		SupportsPromptCacheKey: true, SupportsStreamOptions: true,
		SupportsEffort: false, EffortCacheSafe: false,
		ContextWindow: 128_000, DefaultMaxTokens: 8192,
	}},
	{provider: "openai", prefix: "o4", caps: ModelCaps{
		Provider: "openai", MinCacheTokens: 1024,
		SupportsPromptCacheKey: true, SupportsStreamOptions: true,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 200_000, DefaultMaxTokens: 8192,
	}},
	// Gemini OpenAI-compatible endpoint requires stream_options.include_usage for streaming token metrics.
	{provider: "openai", prefix: "gemini-2.5", caps: ModelCaps{
		Provider: "openai", MinCacheTokens: 1024,
		SupportsPromptCacheKey: false, SupportsStreamOptions: true,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 1_048_576, DefaultMaxTokens: 8192,
	}},
	{provider: "openai", prefix: "gemini-", caps: ModelCaps{
		Provider: "openai", MinCacheTokens: 1024,
		SupportsPromptCacheKey: false, SupportsStreamOptions: true,
		SupportsEffort: false, EffortCacheSafe: false,
		ContextWindow: 1_048_576, DefaultMaxTokens: 8192,
	}},
	// DeepSeek OpenAI-compatible endpoint supports stream_options and prompt_cache_hit_tokens.
	{provider: "openai", prefix: "deepseek-", caps: ModelCaps{
		Provider: "openai", MinCacheTokens: 64,
		SupportsPromptCacheKey: false, SupportsStreamOptions: true,
		SupportsEffort: false, EffortCacheSafe: false,
		ContextWindow: 128_000, DefaultMaxTokens: 8192,
		Pricing: Pricing{InputPerM: 0.28, OutputPerM: 0.42, CacheReadPerM: 0.028},
	}},
	// Native Gemini API (generativelanguage) with implicit caching.
	{provider: "gemini", prefix: "gemini-3", caps: ModelCaps{
		Provider: "gemini", MinCacheTokens: 1024,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 1_048_576, DefaultMaxTokens: 16384,
		Pricing: Pricing{InputPerM: 2.0, OutputPerM: 12.0, CacheReadPerM: 0.2},
	}},
	{provider: "gemini", prefix: "gemini-2.5-pro", caps: ModelCaps{
		Provider: "gemini", MinCacheTokens: 1024,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 1_048_576, DefaultMaxTokens: 16384,
		Pricing: Pricing{InputPerM: 1.25, OutputPerM: 10.0, CacheReadPerM: 0.125},
	}},
	{provider: "gemini", prefix: "gemini-2.5-flash-lite", caps: ModelCaps{
		Provider: "gemini", MinCacheTokens: 1024,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 1_048_576, DefaultMaxTokens: 16384,
		Pricing: Pricing{InputPerM: 0.10, OutputPerM: 0.40, CacheReadPerM: 0.01},
	}},
	{provider: "gemini", prefix: "gemini-2.5-flash", caps: ModelCaps{
		Provider: "gemini", MinCacheTokens: 1024,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 1_048_576, DefaultMaxTokens: 16384,
		Pricing: Pricing{InputPerM: 0.30, OutputPerM: 2.50, CacheReadPerM: 0.03},
	}},
	{provider: "gemini", prefix: "gemini-", caps: ModelCaps{
		Provider: "gemini", MinCacheTokens: 1024,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 1_048_576, DefaultMaxTokens: 16384,
	}},
	// Antigravity subscription gateway: quota-based, zero marginal USD cost.
	{provider: "antigravity", prefix: "gemini-", caps: ModelCaps{
		Provider: "antigravity", MinCacheTokens: 1024,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 1_048_576, DefaultMaxTokens: 16384,
	}},
	{provider: "antigravity", prefix: "claude-", caps: ModelCaps{
		Provider: "antigravity", MinCacheTokens: 1024,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 200_000, DefaultMaxTokens: 16384,
	}},
	{provider: "antigravity", prefix: "gpt-oss-", caps: ModelCaps{
		Provider: "antigravity", MinCacheTokens: 1024,
		SupportsEffort: true, EffortCacheSafe: true,
		ContextWindow: 131_072, DefaultMaxTokens: 16384,
	}},
}

// LookupModelCaps returns capability metadata for (providerName, model), falling
// back to conservative defaults for unknown models and relays.
func LookupModelCaps(providerName, model string) ModelCaps {
	p := strings.ToLower(strings.TrimSpace(providerName))
	m := strings.ToLower(strings.TrimSpace(model))
	for _, rule := range modelCapTable {
		if rule.provider == p && strings.HasPrefix(m, rule.prefix) {
			return rule.caps
		}
	}
	if p == "anthropic" {
		return ModelCaps{
			Provider:              "anthropic",
			MinCacheTokens:        1024,
			MaxBreakpoints:        4,
			SupportsTopLevelCache: true,
			SupportsEffort:        false,
			EffortCacheSafe:       false,
			ContextWindow:         200_000,
			DefaultMaxTokens:      4096,
		}
	}
	if p == "gemini" || p == "antigravity" {
		return ModelCaps{
			Provider:         p,
			MinCacheTokens:   1024,
			SupportsEffort:   true,
			EffortCacheSafe:  true,
			ContextWindow:    1_048_576,
			DefaultMaxTokens: 16384,
		}
	}
	return ModelCaps{
		Provider:               p,
		MinCacheTokens:         1024,
		SupportsPromptCacheKey: false,
		SupportsStreamOptions:  false,
		SupportsEffort:         false,
		EffortCacheSafe:        false,
		ContextWindow:          128_000,
		DefaultMaxTokens:       4096,
	}
}
