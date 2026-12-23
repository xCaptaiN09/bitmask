package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// Trace builds an ordered execution trace: steps, tool events, payload sizes,
// and per-step wall timings derived from event timestamps.
func (e *Engine) Trace() (protocol.TraceResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.log == nil {
		return protocol.TraceResult{}, errors.New("no active session")
	}
	events := e.log.Events()
	out := make([]protocol.TraceEntry, 0, len(events))
	var prevTS time.Time
	for _, ev := range events {
		raw, _ := json.Marshal(ev)
		ts, _ := time.Parse(time.RFC3339Nano, ev.TS)
		var dur int64
		if !prevTS.IsZero() && !ts.IsZero() {
			dur = ts.Sub(prevTS).Milliseconds()
		}
		if !ts.IsZero() {
			prevTS = ts
		}
		entry := protocol.TraceEntry{Seq: ev.Seq, Time: clockTime(ev.TS), Bytes: len(raw), DurationMS: dur}
		switch ev.Type {
		case session.EventSessionStart:
			entry.Kind = "session"
			entry.Detail = fmt.Sprintf("%s · %s · %s", ev.SessionStart.Provider, ev.SessionStart.Model, ev.SessionStart.Mode)
		case session.EventUserMessage:
			entry.Kind = "user"
			entry.Detail = firstLine(blockText(ev.UserMessage.Blocks), 72)
		case session.EventAssistantMessage:
			entry.Kind = "assistant"
			var parts []string
			for _, b := range ev.AssistantMessage.Blocks {
				switch b.Type {
				case session.BlockText:
					parts = append(parts, fmt.Sprintf("text %dB", len(b.Text)))
				case session.BlockThinking:
					parts = append(parts, fmt.Sprintf("thinking %dB", len(b.Thinking)))
				case session.BlockRedactedThinking:
					parts = append(parts, "redacted_thinking")
				case session.BlockToolUse:
					parts = append(parts, "→ "+b.Name)
				}
			}
			entry.Detail = strings.Join(parts, " · ")
		case session.EventToolResult:
			entry.Kind = "tool"
			d := ev.ToolResult.ToolName
			if ev.ToolResult.IsError {
				d += " ERROR"
			}
			if m := ev.ToolResult.Meta; m != nil {
				if m.ExitCode != nil {
					d += fmt.Sprintf(" exit=%d", *m.ExitCode)
				}
				if m.Deduped {
					d += " dedup"
				}
				if m.SpillPath != "" {
					d += " spilled"
				}
			}
			entry.Detail = d
		case session.EventUsage:
			entry.Kind = "usage"
			u := ev.Usage
			d := fmt.Sprintf("turn %d · in=%d out=%d cache_r=%d cache_w=%d · $%.4f", u.Turn, u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.CostUSD)
			if u.Kind != "" {
				d += " · " + u.Kind
			}
			entry.Detail = d
		case session.EventHandoffMarker:
			entry.Kind = "handoff"
			entry.Detail = "→ " + ev.Handoff.TargetSessionID + " (" + ev.Handoff.Reason + ")"
		}
		out = append(out, entry)
	}
	return protocol.TraceResult{Entries: out}, nil
}

// Ps lists recorded bash executions, or returns one full output by ID/index.
func (e *Engine) Ps(id string) (protocol.PsResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.log == nil {
		return protocol.PsResult{}, errors.New("no active session")
	}
	events := e.log.Events()

	commands := map[string]string{}
	for _, ev := range events {
		if ev.Type != session.EventAssistantMessage {
			continue
		}
		for _, b := range ev.AssistantMessage.Blocks {
			if b.Type == session.BlockToolUse && b.Name == "bash" {
				var args struct {
					Command string `json:"command"`
				}
				_ = json.Unmarshal(b.Input, &args)
				commands[b.ID] = args.Command
			}
		}
	}

	var entries []protocol.PsEntry
	for _, ev := range events {
		if ev.Type != session.EventToolResult || ev.ToolResult.ToolName != "bash" {
			continue
		}
		tr := ev.ToolResult
		en := protocol.PsEntry{
			ID:      tr.ToolUseID,
			Command: commands[tr.ToolUseID],
			IsError: tr.IsError,
			Bytes:   len(tr.Content),
			Time:    clockTime(ev.TS),
			Output:  tr.Content,
		}
		if tr.Meta != nil {
			en.ExitCode = tr.Meta.ExitCode
			en.SpillPath = tr.Meta.SpillPath
		}
		entries = append(entries, en)
	}

	id = strings.TrimSpace(id)
	if len(entries) == 0 {
		if id == "" {
			return protocol.PsResult{}, nil
		}
		return protocol.PsResult{}, errors.New("no shell commands recorded yet")
	}
	if id == "" {
		for i := range entries {
			entries[i].Output = ""
		}
		return protocol.PsResult{Commands: entries}, nil
	}
	sel, err := selectByID(entries, id)
	if err != nil {
		return protocol.PsResult{}, err
	}
	return protocol.PsResult{Entry: sel}, nil
}

// Diff returns one recorded file-tool diff (latest when id is empty).
func (e *Engine) Diff(id string) (protocol.DiffResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.log == nil {
		return protocol.DiffResult{}, errors.New("no active session")
	}
	type diffEntry struct {
		id   string
		path string
		diff string
	}
	var entries []diffEntry
	for _, ev := range e.log.Events() {
		if ev.Type != session.EventToolResult || ev.ToolResult.Meta == nil || ev.ToolResult.Meta.Diff == "" {
			continue
		}
		entries = append(entries, diffEntry{
			id:   ev.ToolResult.ToolUseID,
			path: ev.ToolResult.Meta.Path,
			diff: ev.ToolResult.Meta.Diff,
		})
	}
	if len(entries) == 0 {
		return protocol.DiffResult{}, errors.New("no file diffs recorded yet")
	}
	id = strings.TrimSpace(id)
	if id == "" || strings.EqualFold(id, "last") {
		last := entries[len(entries)-1]
		return protocol.DiffResult{ID: last.id, Path: last.path, Diff: last.diff}, nil
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if strings.HasPrefix(entries[i].id, id) || entries[i].path == id {
			return protocol.DiffResult{ID: entries[i].id, Path: entries[i].path, Diff: entries[i].diff}, nil
		}
	}
	if n, err := strconv.Atoi(id); err == nil && n >= 1 && n <= len(entries) {
		en := entries[n-1]
		return protocol.DiffResult{ID: en.id, Path: en.path, Diff: en.diff}, nil
	}
	return protocol.DiffResult{}, fmt.Errorf("no diff matching %q", id)
}

func selectByID(entries []protocol.PsEntry, id string) (*protocol.PsEntry, error) {
	if strings.EqualFold(id, "last") {
		return &entries[len(entries)-1], nil
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if strings.HasPrefix(entries[i].ID, id) {
			return &entries[i], nil
		}
	}
	if n, err := strconv.Atoi(id); err == nil && n >= 1 && n <= len(entries) {
		return &entries[n-1], nil
	}
	return nil, fmt.Errorf("no shell command matching %q", id)
}

func blockText(blocks []session.ContentBlock) string {
	for _, b := range blocks {
		if b.Type == session.BlockText {
			return b.Text
		}
	}
	return ""
}

func firstLine(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func clockTime(ts string) string {
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t.UTC().Format("15:04:05")
	}
	return ""
}