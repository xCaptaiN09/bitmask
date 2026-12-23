package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/sandbox"
	"github.com/xCaptaiN09/bitmask/internal/session"
	"github.com/xCaptaiN09/bitmask/internal/tools"
)

const subagentTimeout = 5 * time.Minute

type subagentArgs struct {
	Task  string `json:"task"`
	Model string `json:"model,omitempty"`
}

const scoutPromptPrefix = `You are a read-only scout subagent for bitmask. Explore the repository and answer the task with concrete findings: file paths, line references, and short code excerpts. You cannot modify files. Be concise and factual.

Task: `

const taskPromptPrefix = `You are a focused task subagent for bitmask. Complete the task autonomously using the available tools, verify your changes, then reply with a concise summary of what you changed and why.

Task: `

// runSubagent executes one invoke skill in an isolated child session and
// returns its final report. Child usage is rolled into the parent log.
func (e *Engine) runSubagent(ctx context.Context, skill string, rawArgs json.RawMessage) (string, error) {
	var args subagentArgs
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "", fmt.Errorf("invalid skill args: %w", err)
		}
	}
	if strings.TrimSpace(args.Task) == "" {
		return "", errors.New("skill requires a non-empty task")
	}

	e.mu.Lock()
	parentID := e.sessionID
	parentEvents := e.log.Events()
	parentHash := ""
	if len(parentEvents) > 0 {
		parentHash = parentEvents[len(parentEvents)-1].Hash
	}
	baseCfg := e.cfg
	prov := e.prov
	store := e.store
	approver := e.approver
	e.mu.Unlock()

	prompt := taskPromptPrefix + args.Task
	childCfg := baseCfg
	childCfg.Checkpoints = false
	childCfg.Keepalive = false
	childCfg.VerifyCommand = ""
	childApprover := approver

	switch skill {
	case "scout":
		prompt = scoutPromptPrefix + args.Task
		childCfg.Sandbox = sandbox.ModeReadOnly
		childCfg.AutoApprove = sandbox.Available()
		childApprover = nil // let AutoApprove/Deny decide; read-only landlock contains bash
		if args.Model == "" {
			childCfg.Model = defaultScoutModel(prov.Name())
		}
	case "task":
		// Full guided toolset with the parent's approval gate.
	default:
		return "", fmt.Errorf("unknown skill %q (available: scout, task)", skill)
	}
	if args.Model != "" {
		childCfg.Model = args.Model
	}

	done := make(chan protocol.TurnDoneNotification, 1)
	child, err := New(Options{
		Config:   childCfg,
		Store:    store,
		Provider: prov,
		Approver: childApprover,
		Clock:    e.clock,
		Notify: func(method string, params any) {
			if method == protocol.NotifyTurnDone {
				if td, ok := params.(protocol.TurnDoneNotification); ok {
					select {
					case done <- td:
					default:
					}
				}
			}
		},
	})
	if err != nil {
		return "", err
	}
	defer child.Close()

	child.mu.Lock()
	snap, err := child.startSessionLocked(protocol.SessionStartParams{
		Mode:     session.ModeGuided,
		Model:    childCfg.Model,
		RepoPath: childCfg.WorkDir,
	}, parentID, parentHash)
	child.mu.Unlock()
	if err != nil {
		return "", err
	}

	runCtx, cancel := context.WithTimeout(ctx, subagentTimeout)
	defer cancel()
	if _, err := child.SubmitTurn(runCtx, prompt); err != nil {
		return "", err
	}

	var td protocol.TurnDoneNotification
	select {
	case td = <-done:
	case <-runCtx.Done():
		child.CancelTurn()
		return "", fmt.Errorf("subagent timed out after %s", subagentTimeout)
	}
	if td.Error != "" {
		return "", fmt.Errorf("subagent error: %s", td.Error)
	}

	child.mu.Lock()
	childEvents := child.log.Events()
	child.mu.Unlock()

	// Roll child cost into the parent ledger without touching parent messages.
	summary := session.SummarizeUsage(childEvents)
	e.mu.Lock()
	if e.log != nil {
		_, _ = e.log.Append(session.Event{
			Type: session.EventUsage,
			Usage: &session.UsagePayload{
				Turn: 0, Model: snap.Model,
				InputTokens: summary.InputTokens, OutputTokens: summary.OutputTokens,
				CacheReadTokens: summary.CacheReadTokens, CacheWriteTokens: summary.CacheWriteTokens,
				CostUSD: summary.CostUSD, Kind: "subagent",
			},
		})
		e.updateIndexLocked()
	}
	e.mu.Unlock()
	e.emit(protocol.NotifyNote, protocol.NoteNotification{
		SessionID: parentID,
		Text:      fmt.Sprintf("subagent %s finished (%s, $%.4f, session %s)", skill, snap.Model, summary.CostUSD, shortSessionID(snap.SessionID)),
	})

	report := finalAssistantText(childEvents)
	if report == "" {
		report = "(subagent produced no text report)"
	}
	return fmt.Sprintf("[%s subagent report · session %s]\n%s", skill, shortSessionID(snap.SessionID), report), nil
}

func finalAssistantText(events []session.Event) string {
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		if ev.Type != session.EventAssistantMessage || ev.AssistantMessage == nil {
			continue
		}
		var parts []string
		for _, b := range ev.AssistantMessage.Blocks {
			if b.Type == session.BlockText && b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

func defaultScoutModel(providerName string) string {
	switch providerName {
	case "anthropic":
		return "claude-haiku-4-5"
	case "openai":
		return "gpt-5-mini"
	case "codex":
		return "gpt-5.4-mini"
	case "gemini":
		return "gemini-2.5-flash-lite"
	case "antigravity":
		return "gemini-3-flash"
	default:
		return ""
	}
}

func shortSessionID(id string) string {
	if len(id) > 8 {
		return id[len(id)-8:]
	}
	return id
}

// Fork copies the active session log into a new linked session with an
// identical rendered prefix, so exploration can branch without touching the original.
func (e *Engine) Fork() (protocol.SessionSnapshot, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.turnActive {
		return protocol.SessionSnapshot{}, errors.New("cannot fork while a turn is active")
	}
	if e.log == nil {
		return protocol.SessionSnapshot{}, errors.New("no active session")
	}
	events := e.log.Events()
	st := events[0].SessionStart
	childID := session.NewSessionID(e.clock())

	log, logPath, err := e.store.CreateSession(childID, e.logOpts()...)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	for _, ev := range events {
		cp := ev
		cp.Seq = 0
		cp.PrevHash = ""
		cp.Hash = ""
		if cp.Type == session.EventSessionStart {
			start := *cp.SessionStart
			start.SessionID = childID
			start.ParentSessionID = e.sessionID
			start.ParentEventHash = events[len(events)-1].Hash
			cp.SessionStart = &start
		}
		if _, err := log.Append(cp); err != nil {
			_ = log.Close()
			return protocol.SessionSnapshot{}, err
		}
	}

	residency := tools.NewResidency()
	residency.SeedFromEvents(log.Events())
	reg, err := tools.NewRegistry(tools.Config{
		Mode: st.Mode, WorkDir: e.repoPath, SessionID: childID,
		Approver: e.approver, Residency: residency,
		Sandbox: e.cfg.Sandbox, Diagnostics: e.cfg.Diagnostics,
		ExtraTools: extraToolDefs(st.Tools, st.Mode),
		MCPCall:    e.mcpCall(),
		Subagent:   e.runSubagent,
	})
	if err != nil {
		_ = log.Close()
		return protocol.SessionSnapshot{}, err
	}
	if e.log != nil {
		_ = e.log.Close()
	}
	e.log = log
	e.logPath = logPath
	e.sessionID = childID
	e.residency = residency
	e.registry = reg
	e.ckpt = newCheckpointManager(e.cfg.Checkpoints, e.repoPath)
	e.updateIndexLocked()
	return e.snapshotLocked(), nil
}

// extraToolDefs returns session tools beyond the frozen core (MCP tools).
func extraToolDefs(all []session.ToolDef, mode session.Mode) []session.ToolDef {
	core, err := tools.ToolsForMode(mode)
	if err != nil {
		return nil
	}
	coreNames := map[string]bool{}
	for _, t := range core {
		coreNames[t.Name] = true
	}
	var extra []session.ToolDef
	for _, t := range all {
		if !coreNames[t.Name] {
			extra = append(extra, t)
		}
	}
	return extra
}