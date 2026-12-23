package session

// UsageSummary aggregates normalized usage records from a session log.
type UsageSummary struct {
	Turns                int
	InputTokens          int
	OutputTokens         int
	CacheReadTokens      int
	CacheWriteTokens     int
	EstimatedInputTokens int
	CostUSD              float64
	CacheHitRatio        float64
	ReconcileRatio       float64
}

// SummarizeUsage computes totals, cache-hit ratio, and provider-vs-estimate
// reconciliation ratio strictly from usage.recorded events.
func SummarizeUsage(events []Event) UsageSummary {
	var s UsageSummary
	for _, ev := range events {
		if ev.Type != EventUsage || ev.Usage == nil {
			continue
		}
		u := ev.Usage
		if u.Kind == "" {
			s.Turns++
		}
		s.InputTokens += u.InputTokens
		s.OutputTokens += u.OutputTokens
		s.CacheReadTokens += u.CacheReadTokens
		s.CacheWriteTokens += u.CacheWriteTokens
		s.EstimatedInputTokens += u.EstimatedInputTokens
		s.CostUSD += u.CostUSD
	}

	totalPrompt := s.InputTokens + s.CacheReadTokens + s.CacheWriteTokens
	if totalPrompt > 0 {
		s.CacheHitRatio = float64(s.CacheReadTokens) / float64(totalPrompt)
	}
	if s.EstimatedInputTokens > 0 {
		s.ReconcileRatio = float64(totalPrompt) / float64(s.EstimatedInputTokens)
	}
	return s
}
