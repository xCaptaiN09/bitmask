package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

const (
	breakerSteerAt = 3
	breakerAbortAt = 5
	maxGateRuns    = 2
)

// breaker tracks consecutive identical failing tool calls within a turn.
type breaker struct {
	failures map[string]int
}

func newBreaker() *breaker { return &breaker{failures: map[string]int{}} }

// record returns (steer, abort) thresholds crossed for this call.
func (b *breaker) record(name, argsHash string, isError bool) (bool, bool) {
	key := name + ":" + argsHash
	if !isError {
		delete(b.failures, key)
		return false, false
	}
	b.failures[key]++
	n := b.failures[key]
	return n == breakerSteerAt, n >= breakerAbortAt
}

const breakerSteerText = "[bitmask] progress breaker: the same tool call has failed 3 times with identical arguments. Stop retrying it. Re-read the relevant file or error output, change your approach, and try a different edit or command."

// runVerifyGate executes the configured completion-gate command.
// Returns (passed, output).
func (e *Engine) runVerifyGate(ctx context.Context) (bool, string) {
	e.mu.Lock()
	reg := e.registry
	cmd := e.cfg.VerifyCommand
	e.mu.Unlock()
	if cmd == "" || reg == nil {
		return true, ""
	}
	out := reg.RunUserShell(ctx, cmd)
	body := out.Content
	if len(body) > 8*1024 {
		body = body[len(body)-8*1024:]
	}
	return !out.IsError, body
}

// startKeepalive launches the cache-warming loop when enabled.
func (e *Engine) startKeepalive(ctx context.Context) {
	if !e.cfg.Keepalive {
		return
	}
	e.safeGo("keepalive", func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.keepalivePing(ctx)
			}
		}
	})
}

// keepalivePing sends a 1-token request to refresh the prompt cache when it is
// warm and about to expire. Only fires at ready turn boundaries.
func (e *Engine) keepalivePing(ctx context.Context) {
	e.mu.Lock()
	if e.log == nil || e.turnActive || e.prov == nil {
		e.mu.Unlock()
		return
	}
	if e.prov.Name() != "anthropic" {
		e.mu.Unlock()
		return
	}
	events := e.log.Events()
	model := e.activeModel
	effort := e.effort
	log := e.log
	sid := e.sessionID
	e.mu.Unlock()

	var lastUsage *session.UsagePayload
	var lastTS time.Time
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == session.EventUsage && events[i].Usage != nil {
			lastUsage = events[i].Usage
			lastTS, _ = time.Parse(time.RFC3339Nano, events[i].TS)
			break
		}
	}
	if lastUsage == nil || (lastUsage.CacheReadTokens == 0 && lastUsage.CacheWriteTokens == 0) {
		return
	}
	age := e.clock().Sub(lastTS)
	if age < e.cacheTTL-60*time.Second || age >= e.cacheTTL {
		return
	}
	rendered, err := session.Render(events)
	if err != nil || !rendered.Ready() {
		return
	}

	res, err := e.prov.Stream(ctx, provider.StreamRequest{
		Rendered:  rendered,
		Model:     model,
		MaxTokens: 1,
		Effort:    effort,
	}, func(provider.StreamEvent) error { return nil })
	if err != nil {
		return
	}
	usage := provider.ToUsagePayload(0, res.Model, rendered.PrefixSHA256, res.Usage)
	usage.Kind = "keepalive"
	if _, err := log.Append(session.Event{Type: session.EventUsage, Usage: usage}); err != nil {
		return
	}
	e.mu.Lock()
	e.updateIndexLocked()
	e.mu.Unlock()
	e.emit(protocol.NotifyNote, protocol.NoteNotification{
		SessionID: sid,
		Text:      fmt.Sprintf("cache keepalive ping ($%.4f) — prefix stays warm", res.Usage.CostUSD),
	})
}

// cacheSavingsLocked computes USD saved by cache reads vs cold input pricing.
func (e *Engine) cacheSavingsLocked() (savings, keepaliveCost float64) {
	if e.log == nil {
		return 0, 0
	}
	caps := e.prov.Capabilities(e.activeModel)
	for _, ev := range e.log.Events() {
		if ev.Type != session.EventUsage || ev.Usage == nil {
			continue
		}
		u := ev.Usage
		if u.Kind == "keepalive" {
			keepaliveCost += u.CostUSD
			continue
		}
		if u.CacheReadTokens > 0 && caps.Pricing.InputPerM > 0 {
			savings += float64(u.CacheReadTokens) * (caps.Pricing.InputPerM - caps.Pricing.CacheReadPerM) / 1_000_000
		}
	}
	return savings, keepaliveCost
}

// gateNote formats the verify-gate failure feedback appended as a user message.
func gateNote(cmd, output string) string {
	var b strings.Builder
	b.WriteString("[bitmask] completion gate: `")
	b.WriteString(cmd)
	b.WriteString("` failed. Fix these failures before reporting completion:\n")
	b.WriteString(output)
	return b.String()
}