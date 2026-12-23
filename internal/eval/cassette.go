package eval

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
	"github.com/xCaptaiN09/bitmask/internal/tools"
)

type recordedTurn struct {
	blocks []session.ContentBlock
	usage  provider.Usage
	model  string
}

// Cassette holds recorded assistant responses and volatile tool outputs loaded
// from an append-only NDJSON session log.
type Cassette struct {
	providerName string
	model        string
	turns        []recordedTurn
	volatile     map[string]tools.CallResult
}

// LoadCassette reads and verifies a recorded NDJSON session log.
func LoadCassette(path string) (*Cassette, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open cassette %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	events, err := session.ReadEvents(f)
	if err != nil {
		return nil, fmt.Errorf("read cassette %s: %w", path, err)
	}
	if err := session.VerifyChain(events); err != nil {
		return nil, fmt.Errorf("verify cassette %s: %w", path, err)
	}

	c := &Cassette{
		volatile: make(map[string]tools.CallResult),
	}
	if len(events) > 0 && events[0].SessionStart != nil {
		c.providerName = events[0].SessionStart.Provider
		c.model = events[0].SessionStart.Model
	}

	for i := 0; i < len(events); i++ {
		ev := events[i]
		switch ev.Type {
		case session.EventAssistantMessage:
			if ev.AssistantMessage == nil {
				continue
			}
			rt := recordedTurn{
				blocks: ev.AssistantMessage.Blocks,
				model:  c.model,
			}
			if i+1 < len(events) && events[i+1].Type == session.EventUsage && events[i+1].Usage != nil {
				u := events[i+1].Usage
				if u.Model != "" {
					rt.model = u.Model
				}
				rt.usage = provider.Usage{
					InputTokens:          u.InputTokens,
					OutputTokens:         u.OutputTokens,
					CacheReadTokens:      u.CacheReadTokens,
					CacheWriteTokens:     u.CacheWriteTokens,
					EstimatedInputTokens: u.EstimatedInputTokens,
					CostUSD:              u.CostUSD,
					CacheStatus:          u.CacheStatus,
				}
			}
			c.turns = append(c.turns, rt)

		case session.EventToolResult:
			if ev.ToolResult != nil && ev.ToolResult.Meta != nil && ev.ToolResult.Meta.Volatile && ev.ToolResult.Meta.ArgsHash != "" {
				c.volatile[ev.ToolResult.Meta.ArgsHash] = tools.CallResult{
					Content: ev.ToolResult.Content,
					IsError: ev.ToolResult.IsError,
					Meta:    ev.ToolResult.Meta,
				}
			}
		}
	}
	return c, nil
}

// ReplayProvider returns recorded assistant turns deterministically with zero network access.
type ReplayProvider struct {
	cassette *Cassette
	mu       sync.Mutex
	idx      int
}

// NewReplayProvider wraps a loaded Cassette as a provider.Provider.
func NewReplayProvider(c *Cassette) *ReplayProvider {
	return &ReplayProvider{cassette: c}
}

// Name returns the recorded provider identifier.
func (p *ReplayProvider) Name() string {
	if p.cassette.providerName != "" {
		return p.cassette.providerName
	}
	return "replay"
}

// Capabilities delegates to LookupModelCaps for the recorded provider/model.
func (p *ReplayProvider) Capabilities(model string) provider.ModelCaps {
	if model == "" {
		model = p.cassette.model
	}
	return provider.LookupModelCaps(p.Name(), model)
}

// Stream replays the next recorded assistant turn and emits incremental events.
func (p *ReplayProvider) Stream(ctx context.Context, req provider.StreamRequest, onEvent func(provider.StreamEvent) error) (provider.StreamResult, error) {
	if err := ctx.Err(); err != nil {
		return provider.StreamResult{}, err
	}

	p.mu.Lock()
	if p.idx >= len(p.cassette.turns) {
		p.mu.Unlock()
		return provider.StreamResult{}, errors.New("cassette exhausted before turn finished")
	}
	turn := p.cassette.turns[p.idx]
	p.idx++
	p.mu.Unlock()

	emit := func(ev provider.StreamEvent) error {
		if onEvent == nil {
			return nil
		}
		return onEvent(ev)
	}

	for i, blk := range turn.blocks {
		switch blk.Type {
		case session.BlockThinking:
			if blk.Thinking != "" {
				if err := emit(provider.StreamEvent{Type: provider.EventThinkingDelta, Index: i, Thinking: blk.Thinking}); err != nil {
					return provider.StreamResult{}, err
				}
			}
		case session.BlockRedactedThinking:
			if err := emit(provider.StreamEvent{Type: provider.EventRedactedThinking, Index: i, Data: blk.Data}); err != nil {
				return provider.StreamResult{}, err
			}
		case session.BlockText:
			if blk.Text != "" {
				if err := emit(provider.StreamEvent{Type: provider.EventTextDelta, Index: i, Text: blk.Text}); err != nil {
					return provider.StreamResult{}, err
				}
			}
		case session.BlockToolUse:
			if err := emit(provider.StreamEvent{Type: provider.EventToolUseStart, Index: i, ToolUseID: blk.ID, ToolName: blk.Name}); err != nil {
				return provider.StreamResult{}, err
			}
			if err := emit(provider.StreamEvent{Type: provider.EventToolUseStop, Index: i, ToolUseID: blk.ID, ToolName: blk.Name}); err != nil {
				return provider.StreamResult{}, err
			}
		}
	}

	caps := p.Capabilities(turn.model)
	u := turn.usage
	est := req.EstimatedInputTokens
	if u.EstimatedInputTokens > 0 {
		est = u.EstimatedInputTokens
	}
	costOverride := u.CostUSD
	u = provider.ReconcileUsage(u, est, caps.Pricing)
	if costOverride > 0 {
		u.CostUSD = costOverride
	}
	if err := emit(provider.StreamEvent{Type: provider.EventUsage, Usage: &u}); err != nil {
		return provider.StreamResult{}, err
	}
	if err := emit(provider.StreamEvent{Type: provider.EventDone, StopReason: "end_turn"}); err != nil {
		return provider.StreamResult{}, err
	}
	return provider.StreamResult{
		Blocks:     turn.blocks,
		Usage:      u,
		StopReason: "end_turn",
		Model:      turn.model,
	}, nil
}

// VolatileInterceptor returns cached tool outputs ONLY for calls recorded with
// Meta.Volatile == true and matching args_hash; all other calls execute live.
func (c *Cassette) VolatileInterceptor(req tools.CallRequest) (tools.CallResult, bool) {
	if len(c.volatile) == 0 {
		return tools.CallResult{}, false
	}
	h := hashArgs(req.Input)
	res, ok := c.volatile[h]
	return res, ok
}

func hashArgs(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte(`{}`)
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err != nil {
		sum := sha256.Sum256(trimmed)
		return hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256(buf.Bytes())
	return hex.EncodeToString(sum[:])
}
