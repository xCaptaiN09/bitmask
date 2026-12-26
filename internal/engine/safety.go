package engine

import (
	"errors"
	"fmt"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/checkpoint"
	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/redact"
	"github.com/xCaptaiN09/bitmask/internal/sandbox"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// redactHook strips credentials from tool results and message text before
// validation/hashing. Thinking blocks are never touched (verbatim replay).
func redactHook(ev session.Event) (session.Event, error) {
	switch ev.Type {
	case session.EventToolResult:
		if ev.ToolResult != nil {
			cp := *ev.ToolResult
			cp.Content = redact.Text(cp.Content)
			ev.ToolResult = &cp
		}
	case session.EventUserMessage:
		ev.UserMessage = redactMessage(ev.UserMessage)
	case session.EventAssistantMessage:
		ev.AssistantMessage = redactMessage(ev.AssistantMessage)
	}
	return ev, nil
}

func redactMessage(m *session.MessagePayload) *session.MessagePayload {
	if m == nil {
		return nil
	}
	changed := false
	blocks := make([]session.ContentBlock, len(m.Blocks))
	for i, b := range m.Blocks {
		if b.Type == session.BlockText && redact.Changed(b.Text) {
			b.Text = redact.Text(b.Text)
			changed = true
		}
		blocks[i] = b
	}
	if !changed {
		return m
	}
	return &session.MessagePayload{Blocks: blocks}
}

func (e *Engine) logOpts() []session.LogOption {
	opts := []session.LogOption{session.WithClock(e.clock)}
	if e.cfg.Redact {
		opts = append(opts, session.WithPreAppendHook(redactHook))
	}
	return opts
}

// captureCheckpoint snapshots the pre-turn worktree. Failures are non-fatal.
func (e *Engine) captureCheckpoint(prompt string) {
	e.mu.Lock()
	ckpt := e.ckpt
	sid := e.sessionID
	e.mu.Unlock()
	if ckpt == nil {
		return
	}
	label := strings.ReplaceAll(strings.TrimSpace(prompt), "\n", " ")
	if len(label) > 60 {
		label = label[:60]
	}
	if _, err := ckpt.Capture(sid, label); err != nil {
		e.emit(protocol.NotifyNote, protocol.NoteNotification{SessionID: sid, Text: "checkpoint capture failed: " + err.Error()})
	}
}

// ListCheckpoints returns stored worktree snapshots for the active session.
func (e *Engine) ListCheckpoints() (protocol.CheckpointListResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ckpt == nil {
		return protocol.CheckpointListResult{Enabled: false}, nil
	}
	entries, err := e.ckpt.List(e.sessionID)
	if err != nil {
		return protocol.CheckpointListResult{}, err
	}
	out := protocol.CheckpointListResult{Enabled: true, Checkpoints: make([]protocol.CheckpointEntry, 0, len(entries))}
	for _, en := range entries {
		out.Checkpoints = append(out.Checkpoints, protocol.CheckpointEntry{
			Ref: en.Ref, Label: en.Label, Created: en.Created.Format("2006-01-02 15:04:05"),
		})
	}
	return out, nil
}

// Undo restores the most recent checkpoint and drops it.
func (e *Engine) Undo() (protocol.UndoResult, error) {
	e.mu.Lock()
	if e.turnActive {
		e.mu.Unlock()
		return protocol.UndoResult{}, errors.New("cannot undo while a turn is active")
	}
	ckpt := e.ckpt
	sid := e.sessionID
	log := e.log
	e.mu.Unlock()
	if ckpt == nil {
		return protocol.UndoResult{}, errors.New("checkpoints unavailable (not a git repo or disabled)")
	}
	entries, err := ckpt.List(sid)
	if err != nil {
		return protocol.UndoResult{}, err
	}
	if len(entries) == 0 {
		return protocol.UndoResult{}, errors.New("no checkpoints to undo")
	}
	last := entries[len(entries)-1]
	if err := ckpt.Restore(last.Ref); err != nil {
		return protocol.UndoResult{}, fmt.Errorf("restore: %w", err)
	}
	if err := ckpt.Drop(last.Ref); err != nil {
		return protocol.UndoResult{}, err
	}
	if log != nil {
		_, _ = log.Append(session.Event{
			Type: session.EventUserMessage,
			UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{
				Type: session.BlockText,
				Text: fmt.Sprintf("[undo] worktree restored to pre-turn checkpoint %q; files changed by that turn were reverted", last.Label),
			}}},
		})
		e.mu.Lock()
		e.updateIndexLocked()
		e.mu.Unlock()
	}
	return protocol.UndoResult{Restored: last.Label, Remaining: len(entries) - 1}, nil
}

// SetSandbox updates the session-scoped bash sandbox mode.
func (e *Engine) SetSandbox(mode string) (protocol.SandboxSetResult, error) {
	valid, err := sandbox.ValidateMode(mode)
	if err != nil {
		return protocol.SandboxSetResult{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.turnActive {
		return protocol.SandboxSetResult{}, errors.New("cannot change sandbox while a turn is active")
	}
	if e.registry == nil {
		return protocol.SandboxSetResult{}, errors.New("no active session")
	}
	e.registry.SetSandbox(valid)
	e.mu.Unlock()
	e.rememberLast(func(st *config.LastState) { st.Sandbox = valid })
	e.mu.Lock()
	note := ""
	if valid != sandbox.ModeOff && !sandbox.Available() {
		note = "Landlock unavailable on this kernel; workspace-write falls back to the confirmation gate, read-only denies bash"
	}
	return protocol.SandboxSetResult{Mode: valid, Available: sandbox.Available(), Note: note}, nil
}

// newCheckpointManager builds a checkpoint manager when enabled and inside git.
func newCheckpointManager(enabled bool, repoPath string) *checkpoint.Manager {
	if !enabled || repoPath == "" {
		return nil
	}
	return checkpoint.New(repoPath)
}