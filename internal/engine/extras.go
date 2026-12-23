package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/contextdocs"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// RunUserShell executes a human-typed ! command, records its output as a user
// message so the model sees it on the next turn, and returns the output.
func (e *Engine) RunUserShell(ctx context.Context, command string) (protocol.ShellRunResult, error) {
	e.mu.Lock()
	if e.log == nil || e.registry == nil {
		e.mu.Unlock()
		return protocol.ShellRunResult{}, errors.New("no active session")
	}
	if e.turnActive {
		e.mu.Unlock()
		return protocol.ShellRunResult{}, errors.New("cannot run shell while a turn is active")
	}
	reg := e.registry
	log := e.log
	e.mu.Unlock()

	out := reg.RunUserShell(ctx, command)
	body := out.Content
	if len(body) > 16*1024 {
		body = body[:16*1024] + "\n[output truncated at 16KB]"
	}
	text := fmt.Sprintf("[shell] $ %s\n%s", command, body)
	if _, err := log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: text}}},
	}); err != nil {
		return protocol.ShellRunResult{}, err
	}
	e.mu.Lock()
	e.updateIndexLocked()
	e.mu.Unlock()
	return protocol.ShellRunResult{Output: out.Content, IsError: out.IsError}, nil
}

// InitAgentsDoc writes a starter AGENTS.md when none exists and reports the path.
func (e *Engine) InitAgentsDoc() (protocol.InitDocResult, error) {
	e.mu.Lock()
	repo := e.repoPath
	e.mu.Unlock()
	if repo == "" {
		return protocol.InitDocResult{}, errors.New("no workspace")
	}
	for _, name := range []string{"AGENTS.md", "BITMASK.md", "CLAUDE.md"} {
		p := filepath.Join(repo, name)
		if _, err := os.Stat(p); err == nil {
			return protocol.InitDocResult{Path: p, Created: false}, nil
		}
	}
	p := filepath.Join(repo, "AGENTS.md")
	if err := os.WriteFile(p, []byte(contextdocs.InitTemplate(repo)), 0o644); err != nil {
		return protocol.InitDocResult{}, err
	}
	return protocol.InitDocResult{Path: p, Created: true}, nil
}

// ExportMarkdown writes a readable transcript of the active session.
// An empty path exports to <repo>/bitmask-session-<id>.md.
func (e *Engine) ExportMarkdown(path string) (protocol.ExportResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.log == nil {
		return protocol.ExportResult{}, errors.New("no active session")
	}
	events := e.log.Events()
	var b strings.Builder
	st := events[0].SessionStart
	b.WriteString(fmt.Sprintf("# bitmask session %s\n\n", e.sessionID))
	b.WriteString(fmt.Sprintf("- model: `%s` (%s)\n- mode: `%s`\n- events: %d\n\n", st.Model, st.Provider, st.Mode, len(events)))
	for _, ev := range events {
		switch ev.Type {
		case session.EventUserMessage:
			b.WriteString("## User\n\n")
			for _, blk := range ev.UserMessage.Blocks {
				switch blk.Type {
				case session.BlockText:
					b.WriteString(blk.Text + "\n\n")
				case session.BlockImage:
					b.WriteString(fmt.Sprintf("[image: %s, %d bytes base64]\n\n", blk.MediaType, len(blk.ImageData)))
				case session.BlockToolResult:
					b.WriteString(fmt.Sprintf("```\n%s\n```\n\n", blk.Content))
				}
			}
		case session.EventAssistantMessage:
			b.WriteString("## Assistant\n\n")
			for _, blk := range ev.AssistantMessage.Blocks {
				switch blk.Type {
				case session.BlockText:
					b.WriteString(blk.Text + "\n\n")
				case session.BlockToolUse:
					b.WriteString(fmt.Sprintf("`tool: %s` `%s`\n\n", blk.Name, string(blk.Input)))
				}
			}
		case session.EventToolResult:
			b.WriteString(fmt.Sprintf("### %s result\n\n```\n%s\n```\n\n", ev.ToolResult.ToolName, ev.ToolResult.Content))
		case session.EventHandoffMarker:
			b.WriteString(fmt.Sprintf("---\nhandoff -> %s (%s)\n\n", ev.Handoff.TargetSessionID, ev.Handoff.Reason))
		}
	}
	s := session.SummarizeUsage(events)
	b.WriteString(fmt.Sprintf("---\nturns: %d · cost: $%.4f · cache hit: %.0f%%\n", s.Turns, s.CostUSD, s.CacheHitRatio*100))

	if strings.TrimSpace(path) == "" {
		base := e.repoPath
		if base == "" {
			base = os.TempDir()
		}
		path = filepath.Join(base, fmt.Sprintf("bitmask-session-%s.md", e.sessionID))
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(e.repoPath, path)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return protocol.ExportResult{}, err
	}
	return protocol.ExportResult{Path: path, Bytes: b.Len()}, nil
}

// SessionAge returns how long the active session has existed (for status display).
func (e *Engine) SessionAge() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.log == nil {
		return 0
	}
	events := e.log.Events()
	if len(events) == 0 {
		return 0
	}
	ts, err := time.Parse(time.RFC3339Nano, events[0].TS)
	if err != nil {
		return 0
	}
	return e.clock().Sub(ts)
}