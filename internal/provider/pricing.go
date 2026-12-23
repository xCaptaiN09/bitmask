package provider

import "github.com/xCaptaiN09/bitmask/internal/session"

// EstimateInputTokens returns a deterministic rough token estimate (~4 bytes/token)
// to be reconciled against provider-reported usage on every turn.
func EstimateInputTokens(reqBytes []byte) int {
	if len(reqBytes) == 0 {
		return 0
	}
	return (len(reqBytes) + 3) / 4
}

// ComputeCostUSD prices normalized usage using rates per 1M tokens.
func ComputeCostUSD(u Usage, p Pricing) float64 {
	const perM = 1_000_000.0
	return (float64(u.InputTokens)*p.InputPerM +
		float64(u.OutputTokens)*p.OutputPerM +
		float64(u.CacheReadTokens)*p.CacheReadPerM +
		float64(u.CacheWriteTokens)*p.CacheWritePerM) / perM
}

// ReconcileUsage attaches cost, cache status, and provider-vs-estimate ratio.
func ReconcileUsage(u Usage, estimatedInput int, p Pricing) Usage {
	if u.InputTokens < 0 {
		u.InputTokens = 0
	}
	if u.OutputTokens < 0 {
		u.OutputTokens = 0
	}
	if u.CacheReadTokens < 0 {
		u.CacheReadTokens = 0
	}
	if u.CacheWriteTokens < 0 {
		u.CacheWriteTokens = 0
	}
	u.EstimatedInputTokens = estimatedInput
	u.CostUSD = ComputeCostUSD(u, p)

	totalPrompt := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
	switch {
	case u.CacheReadTokens > 0:
		u.CacheStatus = "hit"
	case u.CacheWriteTokens > 0:
		u.CacheStatus = "write"
	case totalPrompt > 0:
		u.CacheStatus = "miss"
	default:
		u.CacheStatus = ""
	}
	if estimatedInput > 0 && totalPrompt > 0 {
		u.ReconcileRatio = float64(totalPrompt) / float64(estimatedInput)
	}
	return u
}

// ToUsagePayload converts normalized provider Usage into a session event payload.
func ToUsagePayload(turn int, model, prefixHash string, u Usage) *session.UsagePayload {
	return &session.UsagePayload{
		Turn:                 turn,
		Model:                model,
		RequestPrefixHash:    prefixHash,
		InputTokens:          u.InputTokens,
		OutputTokens:         u.OutputTokens,
		CacheReadTokens:      u.CacheReadTokens,
		CacheWriteTokens:     u.CacheWriteTokens,
		EstimatedInputTokens: u.EstimatedInputTokens,
		CostUSD:              u.CostUSD,
		CacheStatus:          u.CacheStatus,
	}
}
