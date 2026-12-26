package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/checkpoint"
	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/contextdocs"
	"github.com/xCaptaiN09/bitmask/internal/crash"
	"github.com/xCaptaiN09/bitmask/internal/mcp"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
	"github.com/xCaptaiN09/bitmask/internal/tools"
)

const (
	defaultCacheTTL  = 5 * time.Minute
	maxStepsPerTurn  = 64
)

// ToolInterceptor optionally short-circuits a tool call (used by eval replay
// for volatile recorded tool outputs). Return handled=true to skip live exec.
type ToolInterceptor func(req tools.CallRequest) (res tools.CallResult, handled bool)

// Options configures a headless Engine instance.
type Options struct {
	Config          config.Config
	Store           *session.Store
	Provider        provider.Provider
	Approver        tools.Approver
	ToolInterceptor ToolInterceptor
	Clock           func() time.Time
	CacheTTL        time.Duration
	Notify          func(method string, params any)
}

// Engine coordinates session logs, rendering, provider streaming, tool execution,
// approval gating, and slash-command RPCs.
type Engine struct {
	cfg      config.Config
	store    *session.Store
	prov     provider.Provider
	clock    func() time.Time
	cacheTTL time.Duration
	notify   func(method string, params any)

	approver       tools.Approver
	cachedApprover *tools.CachedApprover
	interceptTool  ToolInterceptor
	approvalSeq    atomic.Int64

	pendingMu        sync.Mutex
	pendingApprovals map[string]chan tools.ApprovalDecision

	mu          sync.Mutex
	log         *session.Log
	logPath     string
	sessionID   string
	repoPath    string
	mode        session.Mode
	activeModel string
	effort      string
	residency   *tools.Residency
	registry    *tools.Registry
	ckpt        *checkpoint.Manager
	mcpMgr      *mcp.Manager
	permGate    *permissionGate
	turnCancel  context.CancelFunc
	turnActive  bool
	turnWG      sync.WaitGroup
	closeCtx    context.Context
	closeCancel context.CancelFunc

	catalogMu    sync.Mutex
	catalogCache []provider.ModelInfo
	catalogProv  string
	catalogAt    time.Time
	loginBusy    atomic.Bool
}

// New constructs an Engine without starting a session yet.
func New(opts Options) (*Engine, error) {
	cfg := opts.Config
	if cfg.WorkDir == "" {
		if wd, err := os.Getwd(); err == nil {
			cfg.WorkDir = wd
		}
	}
	if cfg.WorkDir != "" {
		if abs, err := filepath.Abs(cfg.WorkDir); err == nil {
			cfg.WorkDir = filepath.Clean(abs)
		}
	}
	if cfg.Mode != session.ModeFrontier && cfg.Mode != session.ModeGuided {
		cfg.Mode = session.ModeGuided
	}
	if _, err := config.ValidateEffort(cfg.Effort); err != nil {
		cfg.Effort = config.DefaultEffort
	}
	if cfg.Model == "" {
		cfg.Model = config.DefaultModel(cfg.Provider)
	}

	store := opts.Store
	if store == nil {
		store = session.NewStore(cfg.SessionsDir)
	}
	prov := opts.Provider
	if prov == nil {
		built, err := config.BuildProvider(cfg)
		if err != nil {
			return nil, err
		}
		prov = built
	}
	clock := opts.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	ttl := opts.CacheTTL
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}

	e := &Engine{
		cfg:              cfg,
		store:            store,
		prov:             prov,
		clock:            clock,
		cacheTTL:         ttl,
		notify:           opts.Notify,
		interceptTool:    opts.ToolInterceptor,
		effort:           cfg.Effort,
		pendingApprovals: make(map[string]chan tools.ApprovalDecision),
	}
	e.closeCtx, e.closeCancel = context.WithCancel(context.Background())
	e.startKeepalive(e.closeCtx)

	switch {
	case opts.Approver != nil:
		e.approver = opts.Approver
		if ca, ok := opts.Approver.(*tools.CachedApprover); ok {
			e.cachedApprover = ca
		}
	case cfg.AutoApprove:
		e.approver = tools.AutoApprover{}
	default:
		ca := tools.NewDecisionApprover(e.requestApproval)
		e.cachedApprover = ca
		permLevel := cfg.Permissions
		switch permLevel {
		case "approval", "auto", "full":
		default:
			permLevel = "approval"
		}
		e.permGate = &permissionGate{level: permLevel, inner: ca}
		e.approver = e.permGate
	}

	return e, nil
}

// SetNotifier installs the notification callback used by Server.
func (e *Engine) SetNotifier(fn func(method string, params any)) {
	e.mu.Lock()
	e.notify = fn
	e.mu.Unlock()
}

func (e *Engine) emit(method string, params any) {
	e.mu.Lock()
	fn := e.notify
	e.mu.Unlock()
	if fn != nil {
		fn(method, params)
	}
}

func (e *Engine) requestApproval(ctx context.Context, command, cmdHash string) (tools.ApprovalDecision, error) {
	e.mu.Lock()
	sid := e.sessionID
	hasNotifier := e.notify != nil
	e.mu.Unlock()

	if !hasNotifier {
		return tools.ApprovalDecision{}, nil
	}
	reqID := fmt.Sprintf("apr-%d", e.approvalSeq.Add(1))
	ch := make(chan tools.ApprovalDecision, 1)

	e.pendingMu.Lock()
	e.pendingApprovals[reqID] = ch
	e.pendingMu.Unlock()

	defer func() {
		e.pendingMu.Lock()
		delete(e.pendingApprovals, reqID)
		e.pendingMu.Unlock()
	}()

	e.emit(protocol.NotifyApprovalRequest, protocol.ApprovalRequestNotification{
		SessionID:   sid,
		RequestID:   reqID,
		Command:     command,
		CommandHash: cmdHash,
	})

	select {
	case dec := <-ch:
		return dec, nil
	case <-ctx.Done():
		return tools.ApprovalDecision{}, ctx.Err()
	}
}

// RespondApproval resolves a pending bash approval prompt.
func (e *Engine) RespondApproval(reqID string, approved, cache bool) error {
	e.pendingMu.Lock()
	ch, ok := e.pendingApprovals[reqID]
	if ok {
		delete(e.pendingApprovals, reqID)
	}
	e.pendingMu.Unlock()
	if !ok {
		return fmt.Errorf("unknown or expired approval request %q", reqID)
	}
	select {
	case ch <- tools.ApprovalDecision{Approved: approved, Cache: cache}:
	default:
	}
	return nil
}

// StartSession creates a new append-only session log with frozen tools and system prompt.
func (e *Engine) StartSession(params protocol.SessionStartParams) (protocol.SessionSnapshot, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.turnActive {
		return protocol.SessionSnapshot{}, errors.New("cannot start session while a turn is active")
	}
	return e.startSessionLocked(params, "", "")
}

func (e *Engine) startSessionLocked(params protocol.SessionStartParams, parentID, parentHash string) (protocol.SessionSnapshot, error) {
	mode := params.Mode
	if mode == "" {
		mode = e.cfg.Mode
	}
	if mode != session.ModeFrontier && mode != session.ModeGuided {
		return protocol.SessionSnapshot{}, fmt.Errorf("invalid mode %q", mode)
	}
	model := params.Model
	if model == "" {
		model = e.cfg.Model
	}
	effort := e.cfg.Effort
	if params.Effort != "" {
		v, err := config.ValidateEffort(params.Effort)
		if err != nil {
			return protocol.SessionSnapshot{}, err
		}
		effort = v
	}
	repoPath := params.RepoPath
	if repoPath == "" {
		repoPath = e.cfg.WorkDir
	}
	if repoPath != "" {
		if abs, err := filepath.Abs(repoPath); err == nil {
			repoPath = filepath.Clean(abs)
		}
	}
	sessionID := params.SessionID
	if sessionID == "" {
		sessionID = session.NewSessionID(e.clock())
	}

	sysBlocks, err := tools.SystemBlocks(mode)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	globalDir := ""
	if e.cfg.ConfigPath != "" {
		globalDir = filepath.Dir(e.cfg.ConfigPath)
	}
	cwd, _ := os.Getwd()
	if instr := contextdocs.SystemText(contextdocs.Load(repoPath, globalDir, cwd)); instr != "" {
		sysBlocks = append(sysBlocks, session.TextBlock{Type: session.BlockText, Text: instr})
	}
	toolDefs, err := tools.ToolsForMode(mode)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	mcpDefs := e.startMCP()
	toolDefs = append(toolDefs, mcpDefs...)
	residency := tools.NewResidency()
	reg, err := tools.NewRegistry(tools.Config{
		Mode:      mode,
		WorkDir:   repoPath,
		SessionID: sessionID,
		Approver:  e.approver,
		Residency: residency,
		Sandbox:   e.cfg.Sandbox,
		Diagnostics: e.cfg.Diagnostics,
		ExtraTools: mcpDefs,
		MCPCall:    e.mcpCall(),
		Subagent:   e.runSubagent,
	})
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}

	log, logPath, err := e.store.CreateSession(sessionID, e.logOpts()...)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if _, err := log.Append(session.Event{
		Type: session.EventSessionStart,
		SessionStart: &session.SessionStartPayload{
			SessionID:       sessionID,
			RepoPath:        repoPath,
			Mode:            mode,
			Provider:        e.prov.Name(),
			Model:           model,
			MaxTokens:       e.cfg.MaxTokens,
			System:          sysBlocks,
			Tools:           toolDefs,
			ParentSessionID: parentID,
			ParentEventHash: parentHash,
		},
	}); err != nil {
		_ = log.Close()
		return protocol.SessionSnapshot{}, err
	}

	if e.log != nil {
		_ = e.log.Close()
	}
	e.log = log
	e.logPath = logPath
	e.sessionID = sessionID
	e.repoPath = repoPath
	e.mode = mode
	e.activeModel = model
	e.effort = effort
	e.residency = residency
	e.registry = reg
	e.ckpt = newCheckpointManager(e.cfg.Checkpoints, repoPath)

	e.updateIndexLocked()
	return e.snapshotLocked(), nil
}

// ResumeSession loads an existing session log, verifies its hash chain, and
// re-seeds residency tracking from recorded tool results.
func (e *Engine) ResumeSession(sessionID string) (protocol.SessionSnapshot, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.turnActive {
		return protocol.SessionSnapshot{}, errors.New("cannot resume session while a turn is active")
	}

	log, logPath, err := e.store.OpenSession(sessionID, e.logOpts()...)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	events := log.Events()
	if len(events) == 0 || events[0].Type != session.EventSessionStart || events[0].SessionStart == nil {
		_ = log.Close()
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q missing session.start event", sessionID)
	}
	st := events[0].SessionStart

	workDir := e.cfg.WorkDir
	if st.RepoPath != "" {
		if info, err := os.Stat(st.RepoPath); err == nil && info.IsDir() {
			workDir = st.RepoPath
		}
	}
	residency := tools.NewResidency()
	residency.SeedFromEvents(events)
	e.startMCP()
	reg, err := tools.NewRegistry(tools.Config{
		Mode:      st.Mode,
		WorkDir:   workDir,
		SessionID: st.SessionID,
		Approver:  e.approver,
		Residency: residency,
		Sandbox:   e.cfg.Sandbox,
		Diagnostics: e.cfg.Diagnostics,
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
	e.sessionID = st.SessionID
	e.repoPath = st.RepoPath
	e.mode = st.Mode
	e.activeModel = st.Model
	e.effort = e.cfg.Effort // strictly session-scoped default
	e.residency = residency
	e.registry = reg
	e.ckpt = newCheckpointManager(e.cfg.Checkpoints, workDir)

	e.updateIndexLocked()
	return e.snapshotLocked(), nil
}

// ListSessions returns saved session metadata filtered by repoPath when non-empty.
func (e *Engine) ListSessions(repoPath string) ([]session.SessionMeta, error) {
	return e.store.List(repoPath)
}

// SetEffort updates the session-scoped reasoning effort, warning before applying
// an unsafe change on a thread with prior turns.
func (e *Engine) SetEffort(effort string, confirm bool) (protocol.EffortSetResult, error) {
	valid := strings.ToLower(strings.TrimSpace(effort))
	e.mu.Lock()
	model := e.activeModel
	e.mu.Unlock()
	if !e.effortAllowed(model, valid) {
		return protocol.EffortSetResult{}, fmt.Errorf("invalid effort %q for %s (pick from /effort — levels come from your plan)", effort, model)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.log == nil {
		return protocol.EffortSetResult{}, errors.New("no active session")
	}

	caps := e.prov.Capabilities(e.activeModel)
	hasPrior := e.log.Len() > 1
	if !caps.EffortCacheSafe && hasPrior && !confirm && valid != e.effort {
		rebill := e.lastOrEstimatedPromptTokensLocked()
		return protocol.EffortSetResult{
			Applied:               false,
			Effort:                e.effort,
			CacheSafe:             false,
			NeedsConfirmation:     true,
			EstimatedRebillTokens: rebill,
			Warning:               fmt.Sprintf("changing effort to %s on %s is not cache-safe (~%d tokens may re-bill); re-run with confirm", valid, e.activeModel, rebill),
		}, nil
	}

	e.effort = valid
	snap := e.snapshotLocked()
	cfg := e.cfg
	e.mu.Unlock()
	e.emit(protocol.NotifyStatus, snap)
	e.rememberLast(func(st *config.LastState) {
		rememberEffort(st, config.PresetIDFor(cfg), valid)
	})
	e.mu.Lock()
	return protocol.EffortSetResult{
		Applied:   true,
		Effort:    valid,
		CacheSafe: caps.EffortCacheSafe,
	}, nil
}

// SetModel replaces the session model cleanly before Turn 1; mid-thread it
// recommends /handoff or requires explicit confirmation with re-bill estimate.
func (e *Engine) SetModel(model string, confirm bool) (protocol.ModelSetResult, error) {
	if model == "" {
		return protocol.ModelSetResult{}, errors.New("model must not be empty")
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.turnActive {
		return protocol.ModelSetResult{}, errors.New("cannot change model while a turn is active")
	}
	if e.log == nil {
		return protocol.ModelSetResult{}, errors.New("no active session")
	}

	if e.log.Len() <= 1 {
		// Pre-turn-1: open a fresh session log so session.start remains immutable.
		snap, err := e.startSessionLocked(protocol.SessionStartParams{
			Mode:     e.mode,
			Model:    model,
			Effort:   e.effort,
			RepoPath: e.repoPath,
		}, "", "")
		if err != nil {
			return protocol.ModelSetResult{}, err
		}
		cfg := e.cfg
		e.mu.Unlock()
		e.emit(protocol.NotifyStatus, snap)
		e.rememberLast(func(st *config.LastState) {
			rememberModel(st, config.PresetIDFor(cfg), model)
		})
		e.mu.Lock()
		return protocol.ModelSetResult{Applied: true, SessionID: snap.SessionID, Model: snap.Model}, nil
	}

	rebill := e.lastOrEstimatedPromptTokensLocked()
	estCost := provider.ComputeCostUSD(provider.Usage{InputTokens: rebill}, e.prov.Capabilities(model).Pricing)
	if !confirm && model != e.activeModel {
		return protocol.ModelSetResult{
			Applied:               false,
			SessionID:             e.sessionID,
			Model:                 e.activeModel,
			NeedsConfirmation:     true,
			SuggestHandoff:        true,
			EstimatedRebillTokens: rebill,
			EstimatedCostUSD:      estCost,
			Warning:               fmt.Sprintf("switching %s -> %s mid-thread may re-bill ~%d tokens cold; prefer /handoff or confirm", e.activeModel, model, rebill),
		}, nil
	}

	e.activeModel = model
	snap := e.snapshotLocked()
	cfg := e.cfg
	e.mu.Unlock()
	e.emit(protocol.NotifyStatus, snap)
	e.rememberLast(func(st *config.LastState) {
		rememberModel(st, config.PresetIDFor(cfg), model)
	})
	e.mu.Lock()
	return protocol.ModelSetResult{Applied: true, SessionID: e.sessionID, Model: model}, nil
}

// SetMode changes toolset mode only before Turn 1 (never mutates tools mid-thread).
func (e *Engine) SetMode(mode session.Mode) (protocol.SessionSnapshot, error) {
	if mode != session.ModeFrontier && mode != session.ModeGuided {
		return protocol.SessionSnapshot{}, fmt.Errorf("invalid mode %q (expected frontier or guided)", mode)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.turnActive {
		return protocol.SessionSnapshot{}, errors.New("cannot change mode while a turn is active")
	}
	if e.log == nil {
		return protocol.SessionSnapshot{}, errors.New("no active session")
	}
	if e.log.Len() > 1 {
		return protocol.SessionSnapshot{}, errors.New("cannot change mode mid-thread; use /new or /handoff")
	}

	snap, err := e.startSessionLocked(protocol.SessionStartParams{
		Mode:     mode,
		Model:    e.activeModel,
		Effort:   e.effort,
		RepoPath: e.repoPath,
	}, "", "")
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	e.mu.Unlock()
	e.emit(protocol.NotifyStatus, snap)
	e.rememberLast(func(st *config.LastState) { st.Mode = string(mode) })
	e.mu.Lock()
	return snap, nil
}

// Handoff writes handoff.marker to the current session and opens a linked child
// session seeded with a deterministic state packet as Turn 1.
func (e *Engine) Handoff(params protocol.HandoffParams) (protocol.HandoffResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.turnActive {
		return protocol.HandoffResult{}, errors.New("cannot handoff while a turn is active")
	}
	if e.log == nil {
		return protocol.HandoffResult{}, errors.New("no active session")
	}

	events := e.log.Events()
	oldID := e.sessionID
	oldHead := events[len(events)-1].Hash
	packet := buildHandoffPacket(e.repoPath, events)
	childID := session.NewSessionID(e.clock())
	reason := params.Reason
	if reason == "" {
		reason = "manual handoff"
	}
	mode := params.Mode
	if mode == "" {
		mode = e.mode
	}
	model := params.Model
	if model == "" {
		model = e.activeModel
	}

	if _, err := e.log.Append(session.Event{
		Type: session.EventHandoffMarker,
		Handoff: &session.HandoffPayload{
			TargetSessionID: childID,
			Reason:          reason,
			SummaryRef:      e.store.PathFor(childID),
		},
	}); err != nil {
		return protocol.HandoffResult{}, err
	}
	e.updateIndexLocked()

	snap, err := e.startSessionLocked(protocol.SessionStartParams{
		SessionID: childID,
		Mode:      mode,
		Model:     model,
		Effort:    e.effort,
		RepoPath:  e.repoPath,
	}, oldID, oldHead)
	if err != nil {
		return protocol.HandoffResult{}, err
	}
	if _, err := e.log.Append(session.Event{
		Type: session.EventUserMessage,
		UserMessage: &session.MessagePayload{
			Blocks: []session.ContentBlock{{Type: session.BlockText, Text: packet}},
		},
	}); err != nil {
		return protocol.HandoffResult{}, err
	}
	e.updateIndexLocked()
	snap = e.snapshotLocked()
	cfg := e.cfg
	explicitModel, explicitMode := params.Model, params.Mode
	e.mu.Unlock()
	e.emit(protocol.NotifyStatus, snap)
	e.rememberLast(func(st *config.LastState) {
		rememberModel(st, config.PresetIDFor(cfg), explicitModel)
		if explicitMode != "" {
			st.Mode = string(explicitMode)
		}
	})
	e.mu.Lock()

	return protocol.HandoffResult{
		OldSessionID: oldID,
		Snapshot:     snap,
		Packet:       packet,
	}, nil
}

// SubmitTurn starts a turn asynchronously and notifies completion via event.turn_done.
func (e *Engine) SubmitTurn(parentCtx context.Context, text string) (protocol.TurnSubmitResult, error) {
	if text == "" {
		return protocol.TurnSubmitResult{}, errors.New("prompt text must not be empty")
	}

	e.mu.Lock()
	if e.log == nil {
		e.mu.Unlock()
		return protocol.TurnSubmitResult{}, errors.New("no active session")
	}
	if e.turnActive {
		e.mu.Unlock()
		return protocol.TurnSubmitResult{}, errors.New("turn already active")
	}
	ctx, cancel := context.WithCancel(parentCtx)
	e.turnCancel = cancel
	e.turnActive = true
	sid := e.sessionID
	e.turnWG.Add(1)
	e.mu.Unlock()

	go func() {
		defer e.turnWG.Done()
		defer cancel()
		stopReason, cancelled, err := e.runTurnGuarded(ctx, text)

		e.mu.Lock()
		e.turnCancel = nil
		e.turnActive = false
		cost := e.costStatusLocked()
		snap := e.snapshotLocked()
		e.mu.Unlock()

		done := protocol.TurnDoneNotification{
			SessionID:  sid,
			StopReason: stopReason,
			Cancelled:  cancelled,
			Cost:       cost,
		}
		if err != nil && !cancelled {
			done.Error = err.Error()
		}
		e.emit(protocol.NotifyStatus, snap)
		e.emit(protocol.NotifyTurnDone, done)
	}()

	return protocol.TurnSubmitResult{Accepted: true, Session: sid}, nil
}

// CancelTurn cancels the active streaming or tool-execution turn cleanly.
func (e *Engine) CancelTurn() bool {
	e.mu.Lock()
	cancel := e.turnCancel
	e.mu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

// GetCost returns normalized token usage, cache state, and reconciliation metrics.
func (e *Engine) GetCost() (protocol.CostStatus, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.log == nil {
		return protocol.CostStatus{}, errors.New("no active session")
	}
	return e.costStatusLocked(), nil
}

// Snapshot returns the current SessionSnapshot.
func (e *Engine) Snapshot() (protocol.SessionSnapshot, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.log == nil {
		return protocol.SessionSnapshot{}, errors.New("no active session")
	}
	return e.snapshotLocked(), nil
}

// ListApprovals returns cached bash command-hash approvals.
func (e *Engine) ListApprovals() []protocol.ApprovalEntry {
	if e.cachedApprover == nil {
		return []protocol.ApprovalEntry{}
	}
	list := e.cachedApprover.List()
	out := make([]protocol.ApprovalEntry, len(list))
	for i, a := range list {
		out[i] = protocol.ApprovalEntry{Hash: a.Hash, Command: a.Command}
	}
	return out
}

// ClearApprovals clears all cached bash command-hash approvals.
func (e *Engine) ClearApprovals() {
	if e.cachedApprover != nil {
		e.cachedApprover.Clear()
	}
}

// Close cancels any active turn, waits briefly for cleanup, and closes the session log.
func (e *Engine) Close() error {
	e.closeCancel()
	e.CancelTurn()
	e.turnWG.Wait()

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.mcpMgr != nil {
		e.mcpMgr.Close()
		e.mcpMgr = nil
	}
	if e.log == nil {
		return nil
	}
	e.updateIndexLocked()
	err := e.log.Close()
	e.log = nil
	return err
}

// crashContext describes the active session for crash reports.
func (e *Engine) crashContext() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return fmt.Sprintf("session=%s provider=%s model=%s effort=%s mode=%s repo=%s",
		e.sessionID, e.cfg.Provider, e.activeModel, e.effort, e.mode, e.repoPath)
}

// safeGo runs a background goroutine with panic capture; a crash is reported
// as a note with the log path instead of killing the process.
func (e *Engine) safeGo(name string, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				path := crash.Capture(r, e.crashContext()+" goroutine="+name)
				text := "internal error in " + name + " (recovered)"
				if path != "" {
					text += " — crash log saved: " + path
				}
				e.emit(protocol.NotifyNote, protocol.NoteNotification{Text: text})
			}
		}()
		fn()
	}()
}

// locked runs fn under e.mu with a deferred unlock so a panic inside fn can
// never leave the engine mutex permanently held.
func (e *Engine) locked(fn func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	fn()
}

// runTurnGuarded converts a panic anywhere in the turn pipeline (provider
// adapters, tools, rendering) into a normal turn error plus a durable crash
// report, keeping the TUI alive and the session resumable.
func (e *Engine) runTurnGuarded(ctx context.Context, text string) (stopReason string, cancelled bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			path := crash.Capture(r, e.crashContext()+" phase=turn")
			note := "internal crash recovered — the turn was aborted safely"
			if path != "" {
				note += "; crash log saved: " + path
			}
			e.emit(protocol.NotifyNote, protocol.NoteNotification{Text: note})
			stopReason, cancelled = "", false
			if path != "" {
				err = fmt.Errorf("internal crash: %v (crash log: %s)", r, path)
			} else {
				err = fmt.Errorf("internal crash: %v", r)
			}
		}
	}()
	return e.runTurn(ctx, text)
}

func (e *Engine) runTurn(ctx context.Context, text string) (stopReason string, cancelled bool, err error) {
	var log *session.Log
	var reg *tools.Registry
	var sid, model, effort string
	e.locked(func() {
		log = e.log
		reg = e.registry
		sid = e.sessionID
		model = e.activeModel
		effort = e.effort
	})

	e.captureCheckpoint(text)

	brk := newBreaker()
	gateRuns := 0

	if _, err := log.Append(session.Event{
		Type:        session.EventUserMessage,
		UserMessage: &session.MessagePayload{Blocks: expandMentions(text, e.repoPath)},
	}); err != nil {
		return "", false, err
	}
	var snap protocol.SessionSnapshot
	e.locked(func() {
		e.updateIndexLocked()
		snap = e.snapshotLocked()
	})
	e.emit(protocol.NotifyStatus, snap)

	for step := 0; step < maxStepsPerTurn; step++ {
		if ctx.Err() != nil {
			return "", true, nil
		}
		events := log.Events()
		rendered, err := session.Render(events)
		if err != nil {
			return "", false, err
		}
		if !rendered.Ready() {
			return "", false, fmt.Errorf("session log not at a ready turn boundary (pending tools: %v)", rendered.PendingToolIDs)
		}

		estimatedIn := provider.EstimateInputTokens(rendered.Body)
		res, err := e.prov.Stream(ctx, provider.StreamRequest{
			Rendered:             rendered,
			Model:                model,
			MaxTokens:            e.cfg.MaxTokens,
			Effort:               effort,
			EstimatedInputTokens: estimatedIn,
		}, func(ev provider.StreamEvent) error {
			if ev.Type == provider.EventUsage || ev.Type == provider.EventDone {
				return nil
			}
			e.emit(protocol.NotifyStream, protocol.StreamNotification{
				SessionID:  sid,
				Type:       string(ev.Type),
				Index:      ev.Index,
				Text:       ev.Text,
				Thinking:   ev.Thinking,
				ToolUseID:  ev.ToolUseID,
				ToolName:   ev.ToolName,
				InputDelta: ev.InputDelta,
				StopReason: ev.StopReason,
				Data:       ev.Data,
			})
			return nil
		})
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return "", true, nil
			}
			return "", false, err
		}
		if len(res.Blocks) == 0 {
			return res.StopReason, false, nil
		}

		if _, err := log.Append(session.Event{
			Type:             session.EventAssistantMessage,
			AssistantMessage: &session.MessagePayload{Blocks: res.Blocks},
		}); err != nil {
			return "", false, err
		}
		summary := session.SummarizeUsage(log.Events())
		if _, err := log.Append(session.Event{
			Type:  session.EventUsage,
			Usage: provider.ToUsagePayload(summary.Turns+1, res.Model, rendered.PrefixSHA256, res.Usage),
		}); err != nil {
			return "", false, err
		}

		var toolCalls []session.ContentBlock
		for _, blk := range res.Blocks {
			if blk.Type == session.BlockToolUse {
				toolCalls = append(toolCalls, blk)
			}
		}

		e.locked(func() {
			e.updateIndexLocked()
			snap = e.snapshotLocked()
		})
		e.emit(protocol.NotifyStatus, snap)

		if len(toolCalls) == 0 {
			if e.cfg.VerifyCommand != "" && gateRuns < maxGateRuns {
				passed, output := e.runVerifyGate(ctx)
				if !passed {
					gateRuns++
					if _, err := log.Append(session.Event{
						Type:        session.EventUserMessage,
						UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: gateNote(e.cfg.VerifyCommand, output)}}},
					}); err != nil {
						return "", false, err
					}
					e.locked(func() { e.updateIndexLocked() })
					continue
				}
			}
			return res.StopReason, false, nil
		}

		ctxTokens := res.Usage.InputTokens + res.Usage.CacheReadTokens + res.Usage.CacheWriteTokens
		steerNeeded, abortNeeded := false, false
		for i, tc := range toolCalls {
			if ctx.Err() != nil {
				e.appendCancelledTools(log, sid, toolCalls[i:])
				e.locked(func() { e.updateIndexLocked() })
				return "", true, nil
			}
			callReq := tools.CallRequest{
				ToolUseID:     tc.ID,
				Name:          tc.Name,
				Input:         tc.Input,
				ContextTokens: ctxTokens,
			}
			var out tools.CallResult
			if e.interceptTool != nil {
				if intercepted, ok := e.interceptTool(callReq); ok {
					out = intercepted
				} else {
					out = reg.Execute(ctx, callReq)
				}
			} else {
				out = reg.Execute(ctx, callReq)
			}
			argsHash := ""
			if out.Meta != nil {
				argsHash = out.Meta.ArgsHash
			}
			if steer, abort := brk.record(tc.Name, argsHash, out.IsError); steer {
				steerNeeded = true
			} else if abort {
				abortNeeded = true
			}
			if _, err := log.Append(session.Event{
				Type: session.EventToolResult,
				ToolResult: &session.ToolResultPayload{
					ToolUseID: tc.ID,
					ToolName:  tc.Name,
					Content:   out.Content,
					IsError:   out.IsError,
					Meta:      out.Meta,
				},
			}); err != nil {
				return "", false, err
			}
			var notif protocol.ToolResultNotification
			notif.SessionID = sid
			notif.ToolUseID = tc.ID
			notif.ToolName = tc.Name
			notif.Content = out.Content
			notif.IsError = out.IsError
			if out.Meta != nil {
				notif.Diff = out.Meta.Diff
				notif.SpillPath = out.Meta.SpillPath
				notif.Deduped = out.Meta.Deduped
				notif.ExitCode = out.Meta.ExitCode
			}
			e.emit(protocol.NotifyToolResult, notif)

			if ctx.Err() != nil {
				e.appendCancelledTools(log, sid, toolCalls[i+1:])
				e.locked(func() { e.updateIndexLocked() })
				return "", true, nil
			}
		}
		if abortNeeded {
			return "", false, fmt.Errorf("progress breaker: identical tool call failed %d times; turn aborted", breakerAbortAt)
		}
		if steerNeeded {
			if _, err := log.Append(session.Event{
				Type:        session.EventUserMessage,
				UserMessage: &session.MessagePayload{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: breakerSteerText}}},
			}); err != nil {
				return "", false, err
			}
		}
		e.locked(func() { e.updateIndexLocked() })
	}

	return "", false, fmt.Errorf("exceeded max steps per turn (%d)", maxStepsPerTurn)
}

func (e *Engine) appendCancelledTools(log *session.Log, sid string, remaining []session.ContentBlock) {
	for _, tc := range remaining {
		_, _ = log.Append(session.Event{
			Type: session.EventToolResult,
			ToolResult: &session.ToolResultPayload{
				ToolUseID: tc.ID,
				ToolName:  tc.Name,
				Content:   "[cancelled]",
				IsError:   true,
			},
		})
		e.emit(protocol.NotifyToolResult, protocol.ToolResultNotification{
			SessionID: sid,
			ToolUseID: tc.ID,
			ToolName:  tc.Name,
			Content:   "[cancelled]",
			IsError:   true,
		})
	}
}

func (e *Engine) updateIndexLocked() {
	if e.log == nil {
		return
	}
	meta := session.MetaFromEvents(e.logPath, e.log.Events())
	_ = e.store.UpdateIndex(meta)
}

func (e *Engine) lastOrEstimatedPromptTokensLocked() int {
	if e.log == nil {
		return 0
	}
	events := e.log.Events()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == session.EventUsage && events[i].Usage != nil {
			u := events[i].Usage
			total := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
			if total > 0 {
				return total
			}
		}
	}
	if rendered, err := session.Render(events); err == nil {
		return provider.EstimateInputTokens(rendered.Body)
	}
	return 0
}

func (e *Engine) costStatusLocked() protocol.CostStatus {
	events := e.log.Events()
	s := session.SummarizeUsage(events)
	caps := e.prov.Capabilities(e.activeModel)
	cacheState := "COLD"
	remainSec := 0
	lastPrompt := 0

	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == session.EventUsage && events[i].Usage != nil {
			u := events[i].Usage
			lastPrompt = u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
			if (u.CacheReadTokens > 0 || u.CacheWriteTokens > 0) && events[i].TS != "" {
				if ts, err := time.Parse(time.RFC3339Nano, events[i].TS); err == nil {
					age := e.clock().Sub(ts)
					if age >= 0 && age < e.cacheTTL {
						cacheState = "WARM"
						remainSec = int((e.cacheTTL - age).Seconds())
					}
				}
			}
			break
		}
	}

	savings, keepaliveCost := e.cacheSavingsLocked()
	return protocol.CostStatus{
		SessionID:            e.sessionID,
		Turns:                s.Turns,
		InputTokens:          s.InputTokens,
		OutputTokens:         s.OutputTokens,
		CacheReadTokens:      s.CacheReadTokens,
		CacheWriteTokens:     s.CacheWriteTokens,
		EstimatedInputTokens: s.EstimatedInputTokens,
		CostUSD:              s.CostUSD,
		CacheHitRatio:        s.CacheHitRatio,
		ReconcileRatio:       s.ReconcileRatio,
		CacheState:           cacheState,
		CacheTTLRemainSec:    remainSec,
		LastPromptTokens:     lastPrompt,
		ContextWindow:        caps.ContextWindow,
		CacheSavingsUSD:      savings,
		KeepaliveCostUSD:     keepaliveCost,
	}
}

func (e *Engine) snapshotLocked() protocol.SessionSnapshot {
	events := e.log.Events()
	cost := e.costStatusLocked()
	parentID := ""
	headerHash := ""
	if len(events) > 0 && events[0].SessionStart != nil {
		parentID = events[0].SessionStart.ParentSessionID
	}
	if rendered, err := session.Render(events); err == nil {
		headerHash = rendered.HeaderSHA256
	}
	return protocol.SessionSnapshot{
		SessionID:         e.sessionID,
		RepoPath:          e.repoPath,
		Mode:              e.mode,
		Provider:          e.prov.Name(),
		Model:             e.activeModel,
		Effort:            e.effort,
		Turns:             cost.Turns,
		EventCount:        len(events),
		CacheState:        cost.CacheState,
		CacheTTLRemainSec: cost.CacheTTLRemainSec,
		LastPromptTokens:  cost.LastPromptTokens,
		ContextWindow:     cost.ContextWindow,
		CostUSD:           cost.CostUSD,
		CacheHitRatio:     cost.CacheHitRatio,
		ReconcileRatio:    cost.ReconcileRatio,
		HeaderSHA256:      headerHash,
		TurnActive:        e.turnActive,
		ParentSessionID:   parentID,
	}
}
