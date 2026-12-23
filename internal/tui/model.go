package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// Client is the protocol boundary the TUI talks through exclusively.
type Client interface {
	StartSession(ctx context.Context, p protocol.SessionStartParams) (protocol.SessionSnapshot, error)
	NewSession(ctx context.Context, p protocol.SessionStartParams) (protocol.SessionSnapshot, error)
	ResumeSession(ctx context.Context, sessionID string) (protocol.SessionSnapshot, error)
	ListSessions(ctx context.Context, repoPath string) ([]session.SessionMeta, error)
	SubmitTurn(ctx context.Context, text string) (protocol.TurnSubmitResult, error)
	CancelTurn(ctx context.Context) error
	SetEffort(ctx context.Context, effort string, confirm bool) (protocol.EffortSetResult, error)
	SetModel(ctx context.Context, model string, confirm bool) (protocol.ModelSetResult, error)
	SetMode(ctx context.Context, mode session.Mode) (protocol.SessionSnapshot, error)
	Handoff(ctx context.Context, p protocol.HandoffParams) (protocol.HandoffResult, error)
	GetCost(ctx context.Context) (protocol.CostStatus, error)
	ListApprovals(ctx context.Context) ([]protocol.ApprovalEntry, error)
	ClearApprovals(ctx context.Context) error
	RespondApproval(ctx context.Context, reqID string, approved, cache bool) error
	RunShell(ctx context.Context, command string) (protocol.ShellRunResult, error)
	InitAgentsDoc(ctx context.Context) (protocol.InitDocResult, error)
	ExportSession(ctx context.Context, path string) (protocol.ExportResult, error)
	ListCheckpoints(ctx context.Context) (protocol.CheckpointListResult, error)
	Undo(ctx context.Context) (protocol.UndoResult, error)
	SetSandbox(ctx context.Context, mode string) (protocol.SandboxSetResult, error)
	Fork(ctx context.Context) (protocol.SessionSnapshot, error)
	ListMCP(ctx context.Context) (protocol.MCPListResult, error)
	ListModels(ctx context.Context) (protocol.ModelsListResult, error)
	Status(ctx context.Context) (protocol.StatusResult, error)
	Shutdown(ctx context.Context) error
}

// Config configures the Bubble Tea v2 Model.
type Config struct {
	Client       Client
	InitialSnap  protocol.SessionSnapshot
	Events       <-chan protocol.Message
	DefaultMode  session.Mode
	DefaultModel string
	RepoPath     string
	Accent       string
}

type entryKind int

const (
	entryUser entryKind = iota
	entryAssistant
	entryTool
	entryToolError
	entryDiff
	entryNote
)

type transcriptEntry struct {
	kind entryKind
	text string
}

type confirmKind int

const (
	confirmEffort confirmKind = iota
	confirmModel
)

type pendingConfirm struct {
	kind    confirmKind
	value   string
	warning string
}

type protoMsg struct {
	msg protocol.Message
}

type protoClosedMsg struct{}

type spinTickMsg struct{}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type slashSpec struct {
	name string
	hint string
	arg  bool
}

var slashCommands = []slashSpec{
	{name: "/model", hint: "[id] pick from your plan"},
	{name: "/effort", hint: "<low|medium|high|max>", arg: true},
	{name: "/mode", hint: "<frontier|guided>", arg: true},
	{name: "/status", hint: "account, plan, usage, safety"},
	{name: "/cost", hint: "token & USD summary"},
	{name: "/handoff", hint: "[model] compact into child session", arg: true},
	{name: "/new", hint: "fresh session"},
	{name: "/resume", hint: "[id] pick a saved session", arg: true},
	{name: "/fork", hint: "branch session from current state"},
	{name: "/undo", hint: "revert last turn's file changes"},
	{name: "/checkpoints", hint: "list worktree snapshots"},
	{name: "/approvals", hint: "[list|clear] cached bash approvals", arg: true},
	{name: "/sandbox", hint: "<off|workspace-write|read-only>", arg: true},
	{name: "/mcp", hint: "list MCP server tools"},
	{name: "/init", hint: "create AGENTS.md"},
	{name: "/export", hint: "[path] markdown transcript", arg: true},
	{name: "/setup", hint: "provider & key wizard"},
	{name: "/clear", hint: "clear viewport only"},
	{name: "/help", hint: "list commands"},
	{name: "/quit", hint: "exit"},
}

type actionResultMsg struct {
	note        string
	err         error
	snap        *protocol.SessionSnapshot
	clearView   bool
	confirm     *pendingConfirm
	resumeList  []session.SessionMeta
	openResume  bool
	modelList   *protocol.ModelsListResult
	openModels  bool
	shouldQuit  bool
}

// Model is the Bubble Tea v2 TUI model.
type Model struct {
	client       Client
	events       <-chan protocol.Message
	defaultMode  session.Mode
	defaultModel string
	repoPath     string

	width  int
	height int
	styles styles
	accent string

	viewport viewport.Model
	input    textarea.Model

	snap            protocol.SessionSnapshot
	entries         []transcriptEntry
	streamBuf       strings.Builder
	thinkingChars   int
	activeTool      string
	spinIdx         int
	spinning        bool
	history         []string
	histIdx         int
	histDraft       string
	statusNote      string
	pendingApproval *protocol.ApprovalRequestNotification
	pendingConfirm  *pendingConfirm
	resumeOpen      bool
	resumeItems     []session.SessionMeta
	resumeIdx       int
	modelOpen       bool
	modelItems      []protocol.ModelInfo
	modelIdx        int
	modelSource     string
	slashIdx        int
	slashDismissed  bool
	dark            bool
	RequestedSetup  bool
}

// New constructs a TUI Model wired exclusively to cfg.Client.
func New(cfg Config) Model {
	st := newStyles(true, accentHexFor(cfg.Accent))

	vp := viewport.New(viewport.WithWidth(80), viewport.WithHeight(18))
	vp.MouseWheelEnabled = true

	ta := textarea.New()
	ta.Prompt = "▎ "
	ta.Placeholder = "Message bitmask or /help · @file · !shell"
	ta.ShowLineNumbers = false
	ta.SetWidth(78)
	ta.SetHeight(3)
	ta.SetStyles(st.textarea)
	ta.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "alt+enter"))
	ta.Focus()

	return Model{
		client:       cfg.Client,
		events:       cfg.Events,
		defaultMode:  cfg.DefaultMode,
		defaultModel: cfg.DefaultModel,
		repoPath:     cfg.RepoPath,
		width:        80,
		height:       24,
		styles:       st,
		accent:       accentHexFor(cfg.Accent),
		viewport:     vp,
		input:        ta,
		snap:         cfg.InitialSnap,
		histIdx:      -1,
		dark:         true,
	}
}

// accentHexFor maps a named accent to its hex ("" = default emerald).
func accentHexFor(name string) string {
	for _, ac := range accentChoices {
		if ac.id == name {
			if name == "emerald" {
				return ""
			}
			return ac.hex
		}
	}
	return ""
}

// Init requests terminal background color detection and starts listening to engine notifications.
func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{tea.RequestBackgroundColor}
	if m.events != nil {
		cmds = append(cmds, waitProtoCmd(m.events))
	}
	if m.snap.TurnActive {
		cmds = append(cmds, spinTickCmd())
	}
	return tea.Batch(cmds...)
}

func spinTickCmd() tea.Cmd {
	return tea.Tick(90*time.Millisecond, func(time.Time) tea.Msg {
		return spinTickMsg{}
	})
}

func waitProtoCmd(ch <-chan protocol.Message) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return protoClosedMsg{}
		}
		return protoMsg{msg: msg}
	}
}

// Update handles terminal input, window resize, background detection, and JSON-RPC notifications.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		m.styles = newStyles(msg.IsDark(), m.accent)
		m.input.SetStyles(m.styles.textarea)
		m.refreshViewport(false)
		return m, nil

	case tea.WindowSizeMsg:
		m.width = max(msg.Width, 20)
		m.height = max(msg.Height, 8)
		m.resizeLayout()
		m.refreshViewport(false)
		return m, nil

	case spinTickMsg:
		if !m.snap.TurnActive {
			m.spinning = false
			return m, nil
		}
		m.spinIdx = (m.spinIdx + 1) % len(spinnerFrames)
		return m, spinTickCmd()

	case protoClosedMsg:
		m.statusNote = "engine disconnected"
		m.spinning = false
		return m, nil

	case protoMsg:
		wasActive := m.snap.TurnActive
		m.handleNotification(msg.msg)
		var cmds []tea.Cmd
		if m.events != nil {
			cmds = append(cmds, waitProtoCmd(m.events))
		}
		if m.snap.TurnActive && !wasActive && !m.spinning {
			m.spinning = true
			cmds = append(cmds, spinTickCmd())
		}
		if len(cmds) == 1 {
			return m, cmds[0]
		}
		return m, tea.Batch(cmds...)

	case actionResultMsg:
		if msg.clearView {
			m.entries = nil
			m.streamBuf.Reset()
			m.thinkingChars = 0
		}
		if msg.snap != nil {
			m.snap = *msg.snap
		}
		if msg.confirm != nil {
			m.pendingConfirm = msg.confirm
		}
		if msg.openResume {
			m.resumeItems = msg.resumeList
			m.resumeIdx = 0
			m.resumeOpen = true
		}
		if msg.openModels && msg.modelList != nil {
			m.modelItems = msg.modelList.Models
			m.modelSource = msg.modelList.Source
			m.modelIdx = 0
			for i, mi := range m.modelItems {
				if mi.ID == m.snap.Model {
					m.modelIdx = i
					break
				}
			}
			m.modelOpen = true
		}
		if msg.err != nil {
			m.entries = append(m.entries, transcriptEntry{kind: entryToolError, text: "error: " + msg.err.Error()})
		} else if msg.note != "" {
			m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: msg.note})
		}
		m.resizeLayout()
		m.refreshViewport(true)
		if msg.shouldQuit {
			return m, tea.Quit
		}
		return m, nil

	case tea.KeyPressMsg:
		if m.pendingApproval != nil {
			return m.handleApprovalKey(msg)
		}
		if m.pendingConfirm != nil {
			return m.handleConfirmKey(msg)
		}
		if m.resumeOpen {
			return m.handleResumeKey(msg)
		}
		if m.modelOpen {
			return m.handleModelKey(msg)
		}
		return m.handleInputKey(msg)
	}

	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

func (m Model) handleApprovalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	ar := m.pendingApproval
	switch strings.ToLower(msg.String()) {
	case "y":
		m.pendingApproval = nil
		m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "approved once: " + ar.Command})
		m.resizeLayout()
		m.refreshViewport(true)
		return m, m.respondApprovalCmd(ar.RequestID, true, false)
	case "a":
		m.pendingApproval = nil
		m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "approved & cached: " + ar.Command})
		m.resizeLayout()
		m.refreshViewport(true)
		return m, m.respondApprovalCmd(ar.RequestID, true, true)
	case "n", "esc":
		m.pendingApproval = nil
		m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "denied: " + ar.Command})
		m.resizeLayout()
		m.refreshViewport(true)
		return m, m.respondApprovalCmd(ar.RequestID, false, false)
	case "ctrl+c":
		m.pendingApproval = nil
		m.resizeLayout()
		m.refreshViewport(true)
		return m, m.cancelTurnCmd()
	default:
		return m, nil
	}
}

func (m Model) handleConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	pc := m.pendingConfirm
	switch strings.ToLower(msg.String()) {
	case "y":
		m.pendingConfirm = nil
		m.resizeLayout()
		if pc.kind == confirmEffort {
			return m, m.setEffortCmd(pc.value, true)
		}
		return m, m.setModelCmd(pc.value, true)
	case "h":
		if pc.kind != confirmModel {
			return m, nil
		}
		m.pendingConfirm = nil
		m.resizeLayout()
		return m, m.handoffCmd(pc.value, "model switch via /handoff")
	case "n", "esc":
		m.pendingConfirm = nil
		m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "cancelled"})
		m.resizeLayout()
		m.refreshViewport(true)
		return m, nil
	default:
		return m, nil
	}
}

func (m Model) handleResumeKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.resumeOpen = false
		return m, nil
	case "up", "k":
		if m.resumeIdx > 0 {
			m.resumeIdx--
		}
		return m, nil
	case "down", "j":
		if m.resumeIdx < len(m.resumeItems)-1 {
			m.resumeIdx++
		}
		return m, nil
	case "enter":
		if len(m.resumeItems) == 0 {
			m.resumeOpen = false
			return m, nil
		}
		target := m.resumeItems[m.resumeIdx].SessionID
		m.resumeOpen = false
		return m, m.resumeCmd(target)
	default:
		return m, nil
	}
}

func (m Model) handleInputKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	palette := m.paletteMatches()
	switch msg.String() {
	case "ctrl+c":
		if m.snap.TurnActive {
			m.statusNote = "cancelling…"
			return m, m.cancelTurnCmd()
		}
		return m, m.shutdownCmd()
	case "pgup", "ctrl+u":
		m.viewport.HalfPageUp()
		return m, nil
	case "pgdown", "ctrl+d":
		m.viewport.HalfPageDown()
		return m, nil
	case "shift+enter", "alt+enter":
		m.input.InsertRune('\n')
		return m, nil
	case "esc":
		if len(palette) > 0 {
			m.slashDismissed = true
			m.resizeLayout()
			return m, nil
		}
	case "tab":
		if len(palette) > 0 {
			sc := palette[m.slashIdx]
			if sc.arg {
				m.input.SetValue(sc.name + " ")
			} else {
				m.input.SetValue(sc.name)
			}
			m.input.CursorEnd()
			m.slashIdx = 0
			m.resizeLayout()
			return m, nil
		}
		if completed, ok := completeSlash(m.input.Value()); ok {
			m.input.SetValue(completed)
			m.input.CursorEnd()
			return m, nil
		}
		return m, nil
	case "up":
		if len(palette) > 0 {
			if m.slashIdx > 0 {
				m.slashIdx--
			}
			return m, nil
		}
		if m.input.Line() == 0 && len(m.history) > 0 {
			if m.histIdx == -1 {
				m.histDraft = m.input.Value()
				m.histIdx = len(m.history) - 1
			} else if m.histIdx > 0 {
				m.histIdx--
			}
			m.input.SetValue(m.history[m.histIdx])
			m.input.CursorEnd()
			return m, nil
		}
	case "down":
		if len(palette) > 0 {
			if m.slashIdx < len(palette)-1 {
				m.slashIdx++
			}
			return m, nil
		}
		if m.histIdx >= 0 && m.input.Line() == m.input.LineCount()-1 {
			if m.histIdx < len(m.history)-1 {
				m.histIdx++
				m.input.SetValue(m.history[m.histIdx])
			} else {
				m.histIdx = -1
				m.input.SetValue(m.histDraft)
			}
			m.input.CursorEnd()
			return m, nil
		}
	case "enter":
		raw := strings.TrimSpace(m.input.Value())
		if len(palette) > 0 && raw != palette[m.slashIdx].name {
			sc := palette[m.slashIdx]
			if sc.arg {
				m.input.SetValue(sc.name + " ")
				m.input.CursorEnd()
				m.slashIdx = 0
				m.resizeLayout()
				return m, nil
			}
			m.input.Reset()
			m.slashIdx = 0
			return m.handleSlashCommand(sc.name)
		}
		m.input.Reset()
		m.histIdx = -1
		m.histDraft = ""
		m.slashIdx = 0
		m.slashDismissed = false
		if raw == "" {
			return m, nil
		}
		if len(m.history) == 0 || m.history[len(m.history)-1] != raw {
			m.history = append(m.history, raw)
		}
		if strings.HasPrefix(raw, "/") {
			return m.handleSlashCommand(raw)
		}
		if strings.HasPrefix(raw, "!") && len(raw) > 1 {
			cmd := strings.TrimSpace(raw[1:])
			m.entries = append(m.entries, transcriptEntry{kind: entryUser, text: "$ " + cmd})
			m.refreshViewport(true)
			return m, m.shellCmd(cmd)
		}
		m.entries = append(m.entries, transcriptEntry{kind: entryUser, text: raw})
		m.streamBuf.Reset()
		m.thinkingChars = 0
		m.activeTool = ""
		m.snap.TurnActive = true
		m.refreshViewport(true)
		if !m.spinning {
			m.spinning = true
			return m, tea.Batch(m.submitTurnCmd(raw), spinTickCmd())
		}
		return m, m.submitTurnCmd(raw)
	}

	prevVal := m.input.Value()
	prevPalette := len(palette) > 0
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	if m.input.Value() != prevVal {
		m.slashIdx = 0
		m.slashDismissed = false
	}
	if (len(m.paletteMatches()) > 0) != prevPalette {
		m.resizeLayout()
	}
	return m, cmd
}

// paletteMatches returns the slash palette entries for the current input,
// or nil when the palette is dismissed or the input is not a bare slash prefix.
func (m Model) paletteMatches() []slashSpec {
	if m.slashDismissed {
		return nil
	}
	return matchingSlash(m.input.Value())
}

func (m Model) handleModelKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.modelOpen = false
		return m, nil
	case "up", "k":
		if m.modelIdx > 0 {
			m.modelIdx--
		}
		return m, nil
	case "down", "j":
		if m.modelIdx < len(m.modelItems)-1 {
			m.modelIdx++
		}
		return m, nil
	case "enter":
		if len(m.modelItems) == 0 {
			m.modelOpen = false
			return m, nil
		}
		mi := m.modelItems[m.modelIdx]
		if !mi.Available {
			note := "locked: " + mi.ID
			if mi.LockedNote != "" {
				note += " — " + mi.LockedNote
			}
			m.modelOpen = false
			m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: note})
			m.resizeLayout()
			m.refreshViewport(true)
			return m, nil
		}
		m.modelOpen = false
		return m, m.setModelCmd(mi.ID, false)
	default:
		return m, nil
	}
}

func (m Model) handleSlashCommand(raw string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(raw)
	cmdName := strings.ToLower(fields[0])
	args := fields[1:]

	switch cmdName {
	case "/help":
		var b strings.Builder
		b.WriteString("commands:")
		for _, sc := range slashCommands {
			fmt.Fprintf(&b, "\n  %-14s %s", sc.name, sc.hint)
		}
		b.WriteString("\n! <command> runs a shell command directly · @path attaches a file or image · / opens this palette")
		m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: b.String()})
		m.refreshViewport(true)
		return m, nil
	case "/setup":
		m.RequestedSetup = true
		return m, m.shutdownCmd()
	case "/clear":
		m.entries = nil
		m.streamBuf.Reset()
		m.thinkingChars = 0
		m.refreshViewport(true)
		return m, nil
	case "/quit", "/exit":
		return m, m.shutdownCmd()
	case "/effort":
		if len(args) != 1 {
			m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "usage: /effort <low|medium|high|max>"})
			m.refreshViewport(true)
			return m, nil
		}
		return m, m.setEffortCmd(args[0], false)
	case "/model":
		if len(args) == 0 {
			return m, m.listModelsCmd()
		}
		if len(args) != 1 {
			m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "usage: /model [id] — bare /model opens the plan picker"})
			m.refreshViewport(true)
			return m, nil
		}
		return m, m.setModelCmd(args[0], false)
	case "/status":
		return m, m.statusCmd()
	case "/mode":
		if len(args) != 1 {
			m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "usage: /mode <frontier|guided>"})
			m.refreshViewport(true)
			return m, nil
		}
		return m, m.setModeCmd(session.Mode(strings.ToLower(args[0])))
	case "/handoff":
		model := ""
		if len(args) > 0 {
			model = args[0]
		}
		return m, m.handoffCmd(model, "manual /handoff")
	case "/new":
		return m, m.newSessionCmd()
	case "/resume":
		if len(args) > 0 {
			return m, m.resumeCmd(args[0])
		}
		return m, m.listSessionsCmd()
	case "/cost":
		return m, m.costCmd()
	case "/init":
		return m, m.initDocCmd()
	case "/undo":
		return m, m.undoCmd()
	case "/fork":
		return m, m.forkCmd()
	case "/mcp":
		return m, m.mcpCmd()
	case "/checkpoints":
		return m, m.checkpointsCmd()
	case "/sandbox":
		if len(args) != 1 {
			m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "usage: /sandbox <off|workspace-write|read-only>"})
			m.refreshViewport(true)
			return m, nil
		}
		return m, m.sandboxCmd(args[0])
	case "/export":
		path := ""
		if len(args) > 0 {
			path = args[0]
		}
		return m, m.exportCmd(path)
	case "/approvals":
		if len(args) > 0 && strings.ToLower(args[0]) == "clear" {
			return m, m.clearApprovalsCmd()
		}
		return m, m.listApprovalsCmd()
	default:
		m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "unknown command: " + cmdName + " (try /help)"})
		m.refreshViewport(true)
		return m, nil
	}
}

func (m *Model) handleNotification(msg protocol.Message) {
	switch msg.Method {
	case protocol.NotifyStatus:
		var snap protocol.SessionSnapshot
		if json.Unmarshal(msg.Params, &snap) == nil {
			m.snap = snap
		}

	case protocol.NotifyStream:
		var sn protocol.StreamNotification
		if json.Unmarshal(msg.Params, &sn) != nil {
			return
		}
		switch sn.Type {
		case "thinking_delta":
			m.thinkingChars += len(sn.Thinking)
		case "text_delta":
			if m.thinkingChars > 0 {
				m.thinkingChars = 0
			}
			m.streamBuf.WriteString(sn.Text)
		case "tool_use_start":
			m.flushStreamBuf()
			m.thinkingChars = 0
			m.activeTool = sn.ToolName
			m.entries = append(m.entries, transcriptEntry{kind: entryTool, text: "▸ " + sn.ToolName})
		}
		m.refreshViewport(m.viewport.AtBottom())

	case protocol.NotifyToolResult:
		var tr protocol.ToolResultNotification
		if json.Unmarshal(msg.Params, &tr) != nil {
			return
		}
		m.flushStreamBuf()
		m.activeTool = ""
		kind := entryTool
		prefix := "✓ "
		if tr.IsError {
			kind = entryToolError
			prefix = "✗ "
		}
		summary := prefix + tr.ToolName
		if tr.Deduped {
			summary += " (dedup stub)"
		} else if tr.SpillPath != "" {
			summary += " (spilled -> " + tr.SpillPath + ")"
		} else if tr.ExitCode != nil && *tr.ExitCode != 0 {
			summary += fmt.Sprintf(" (exit %d)", *tr.ExitCode)
		}
		m.entries = append(m.entries, transcriptEntry{kind: kind, text: summary})
		if tr.Diff != "" {
			m.entries = append(m.entries, transcriptEntry{kind: entryDiff, text: tr.Diff})
		}
		m.refreshViewport(m.viewport.AtBottom())

	case protocol.NotifyApprovalRequest:
		var ar protocol.ApprovalRequestNotification
		if json.Unmarshal(msg.Params, &ar) != nil {
			return
		}
		m.pendingApproval = &ar
		m.resizeLayout()
		m.refreshViewport(true)

	case protocol.NotifyNote:
		var n protocol.NoteNotification
		if json.Unmarshal(msg.Params, &n) == nil && n.Text != "" {
			m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: n.Text})
			m.refreshViewport(m.viewport.AtBottom())
		}

	case protocol.NotifyTurnDone:
		var td protocol.TurnDoneNotification
		if json.Unmarshal(msg.Params, &td) != nil {
			return
		}
		m.flushStreamBuf()
		m.thinkingChars = 0
		m.activeTool = ""
		m.spinning = false
		m.snap.TurnActive = false
		m.snap.Turns = td.Cost.Turns
		m.snap.CacheState = td.Cost.CacheState
		m.snap.CacheTTLRemainSec = td.Cost.CacheTTLRemainSec
		m.snap.LastPromptTokens = td.Cost.LastPromptTokens
		m.snap.ContextWindow = td.Cost.ContextWindow
		m.snap.CostUSD = td.Cost.CostUSD
		m.snap.CacheHitRatio = td.Cost.CacheHitRatio
		m.snap.ReconcileRatio = td.Cost.ReconcileRatio
		m.statusNote = ""
		if td.Cancelled {
			m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "[turn cancelled]"})
		} else if td.Error != "" {
			m.entries = append(m.entries, transcriptEntry{kind: entryToolError, text: "error: " + td.Error})
		}
		m.refreshViewport(true)
	}
}

func (m *Model) flushStreamBuf() {
	if m.streamBuf.Len() == 0 {
		return
	}
	m.entries = append(m.entries, transcriptEntry{kind: entryAssistant, text: m.streamBuf.String()})
	m.streamBuf.Reset()
}

func (m *Model) resizeLayout() {
	promptRows := 0
	if m.pendingApproval != nil || m.pendingConfirm != nil {
		promptRows = 1
	}
	if pm := m.paletteMatches(); len(pm) > 0 {
		rows := 1 + min(len(pm), 6)
		if rows > promptRows {
			promptRows = rows
		}
	}
	// header (2) + rule (1) + promptBar/palette (0|n) + rule (1) + textarea (3)
	vpHeight := m.height - 7 - promptRows
	if vpHeight < 3 {
		vpHeight = 3
	}
	m.viewport.SetWidth(m.width)
	m.viewport.SetHeight(vpHeight)
	m.input.SetWidth(max(m.width-2, 10))
}

func matchingSlash(val string) []slashSpec {
	if !strings.HasPrefix(val, "/") || strings.ContainsAny(val, " \t\n") {
		return nil
	}
	prefix := strings.ToLower(val)
	var out []slashSpec
	for _, sc := range slashCommands {
		if strings.HasPrefix(sc.name, prefix) {
			out = append(out, sc)
		}
	}
	return out
}

func completeSlash(val string) (string, bool) {
	matches := matchingSlash(val)
	if len(matches) == 0 {
		return "", false
	}
	if matches[0].arg {
		return matches[0].name + " ", true
	}
	return matches[0].name, true
}

func (m *Model) refreshViewport(forceBottom bool) {
	wasBottom := m.viewport.AtBottom()
	content := m.renderTranscript()
	m.viewport.SetContent(content)
	if forceBottom || wasBottom {
		m.viewport.GotoBottom()
	}
}

func (m Model) rpcCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}

func (m Model) submitTurnCmd(text string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		if _, err := m.client.SubmitTurn(ctx, text); err != nil {
			return actionResultMsg{err: err}
		}
		return nil
	}
}

func (m Model) cancelTurnCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		if err := m.client.CancelTurn(ctx); err != nil {
			return actionResultMsg{err: err}
		}
		return nil
	}
}

func (m Model) respondApprovalCmd(reqID string, approved, cache bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		if err := m.client.RespondApproval(ctx, reqID, approved, cache); err != nil {
			return actionResultMsg{err: err}
		}
		return nil
	}
}

func (m Model) setEffortCmd(effort string, confirm bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.SetEffort(ctx, effort, confirm)
		if err != nil {
			return actionResultMsg{err: err}
		}
		if res.NeedsConfirmation {
			return actionResultMsg{
				confirm: &pendingConfirm{kind: confirmEffort, value: effort, warning: res.Warning},
			}
		}
		return actionResultMsg{note: fmt.Sprintf("effort: %s (cache_safe=%v)", res.Effort, res.CacheSafe)}
	}
}

func (m Model) setModelCmd(model string, confirm bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.SetModel(ctx, model, confirm)
		if err != nil {
			return actionResultMsg{err: err}
		}
		if res.NeedsConfirmation {
			return actionResultMsg{
				confirm: &pendingConfirm{kind: confirmModel, value: model, warning: res.Warning},
			}
		}
		return actionResultMsg{note: fmt.Sprintf("model: %s (session=%s)", res.Model, shortID(res.SessionID))}
	}
}

func (m Model) setModeCmd(mode session.Mode) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		snap, err := m.client.SetMode(ctx, mode)
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{snap: &snap, note: "mode: " + string(snap.Mode)}
	}
}

func (m Model) handoffCmd(model, reason string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.Handoff(ctx, protocol.HandoffParams{Model: model, Reason: reason})
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{
			snap:      &res.Snapshot,
			clearView: true,
			note:      fmt.Sprintf("handoff %s -> %s\n%s", shortID(res.OldSessionID), shortID(res.Snapshot.SessionID), res.Packet),
		}
	}
}

func (m Model) newSessionCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		snap, err := m.client.NewSession(ctx, protocol.SessionStartParams{
			Mode:     m.defaultMode,
			Model:    m.defaultModel,
			RepoPath: m.repoPath,
		})
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{
			snap:      &snap,
			clearView: true,
			note:      fmt.Sprintf("new session %s (%s · %s)", shortID(snap.SessionID), snap.Mode, snap.Model),
		}
	}
}

func (m Model) listSessionsCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		list, err := m.client.ListSessions(ctx, m.repoPath)
		if err != nil {
			return actionResultMsg{err: err}
		}
		if len(list) == 0 {
			return actionResultMsg{note: "no saved sessions for this repo"}
		}
		return actionResultMsg{resumeList: list, openResume: true}
	}
}

func (m Model) resumeCmd(id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		snap, err := m.client.ResumeSession(ctx, id)
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{
			snap:      &snap,
			clearView: true,
			note:      fmt.Sprintf("resumed %s (turns=%d · cache=%s · $%.4f)", shortID(snap.SessionID), snap.Turns, snap.CacheState, snap.CostUSD),
		}
	}
}

func (m Model) costCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		c, err := m.client.GetCost(ctx)
		if err != nil {
			return actionResultMsg{err: err}
		}
		text := fmt.Sprintf("cost: $%.4f | turns=%d | in=%d read=%d write=%d out=%d | hit=%.0f%% | reconcile=%.2fx | cache=%s",
			c.CostUSD, c.Turns, c.InputTokens, c.CacheReadTokens, c.CacheWriteTokens, c.OutputTokens,
			c.CacheHitRatio*100, c.ReconcileRatio, c.CacheState)
		if c.CacheSavingsUSD > 0 || c.KeepaliveCostUSD > 0 {
			text += fmt.Sprintf("\nledger: cache saved $%.4f vs cold · keepalive spent $%.4f · net $%.4f",
				c.CacheSavingsUSD, c.KeepaliveCostUSD, c.CacheSavingsUSD-c.KeepaliveCostUSD)
		}
		return actionResultMsg{note: text}
	}
}

func (m Model) listApprovalsCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		list, err := m.client.ListApprovals(ctx)
		if err != nil {
			return actionResultMsg{err: err}
		}
		if len(list) == 0 {
			return actionResultMsg{note: "no cached bash approvals"}
		}
		var b strings.Builder
		b.WriteString("cached approvals:")
		for _, a := range list {
			h := a.Hash
			if len(h) > 10 {
				h = h[:10]
			}
			fmt.Fprintf(&b, "\n  %s  %s", h, a.Command)
		}
		return actionResultMsg{note: b.String()}
	}
}

func (m Model) clearApprovalsCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		if err := m.client.ClearApprovals(ctx); err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{note: "cleared cached bash approvals"}
	}
}

func (m Model) initDocCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.InitAgentsDoc(ctx)
		if err != nil {
			return actionResultMsg{err: err}
		}
		if res.Created {
			return actionResultMsg{note: "created " + res.Path + " — edit it, then /new to load it into the session"}
		}
		return actionResultMsg{note: "already exists: " + res.Path}
	}
}

func (m Model) exportCmd(path string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.ExportSession(ctx, path)
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{note: fmt.Sprintf("exported %s (%d bytes)", res.Path, res.Bytes)}
	}
}

func (m Model) shellCmd(command string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.RunShell(ctx, command)
		if err != nil {
			return actionResultMsg{err: err}
		}
		out := strings.TrimRight(res.Output, "\n")
		if out == "" {
			out = "(no output)"
		}
		return actionResultMsg{note: out}
	}
}

func (m Model) forkCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		snap, err := m.client.Fork(ctx)
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{snap: &snap, note: "forked session " + shortID(snap.SessionID) + " — original untouched"}
	}
}

func (m Model) mcpCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.ListMCP(ctx)
		if err != nil {
			return actionResultMsg{err: err}
		}
		if len(res.Tools) == 0 {
			return actionResultMsg{note: "no MCP tools (configure ~/.config/bitmask/mcp.json, then /new)"}
		}
		var b strings.Builder
		b.WriteString("MCP tools:")
		for _, t := range res.Tools {
			fmt.Fprintf(&b, "\n  %s/%s", t.Server, t.Name)
		}
		return actionResultMsg{note: b.String()}
	}
}

func (m Model) undoCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.Undo(ctx)
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{note: fmt.Sprintf("undone: %s (%d checkpoints left)", res.Restored, res.Remaining)}
	}
}

func (m Model) checkpointsCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.ListCheckpoints(ctx)
		if err != nil {
			return actionResultMsg{err: err}
		}
		if !res.Enabled {
			return actionResultMsg{note: "checkpoints disabled (not a git repo or turned off in config)"}
		}
		if len(res.Checkpoints) == 0 {
			return actionResultMsg{note: "no checkpoints yet (captured before each turn)"}
		}
		var b strings.Builder
		b.WriteString("checkpoints (newest last):")
		for _, c := range res.Checkpoints {
			fmt.Fprintf(&b, "\n  %s  %s", c.Created, c.Label)
		}
		return actionResultMsg{note: b.String()}
	}
}

func (m Model) sandboxCmd(mode string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		res, err := m.client.SetSandbox(ctx, mode)
		if err != nil {
			return actionResultMsg{err: err}
		}
		note := "sandbox: " + res.Mode
		if res.Note != "" {
			note += " — " + res.Note
		}
		return actionResultMsg{note: note}
	}
}

func (m Model) listModelsCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := m.client.ListModels(ctx)
		if err != nil {
			return actionResultMsg{err: err}
		}
		if len(res.Models) == 0 {
			note := "no models listed for " + res.Provider
			if res.Note != "" {
				note += " (" + res.Note + ")"
			}
			return actionResultMsg{note: note}
		}
		return actionResultMsg{modelList: &res, openModels: true}
	}
}

func (m Model) statusCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		st, err := m.client.Status(ctx)
		if err != nil {
			return actionResultMsg{err: err}
		}
		s := st.Snapshot
		var b strings.Builder
		fmt.Fprintf(&b, "bitmask %s · provider %s", st.Version, st.Provider)
		if st.BaseURL != "" {
			fmt.Fprintf(&b, " · %s", st.BaseURL)
		}
		fmt.Fprintf(&b, "\nauth: %s", st.AuthMethod)
		if st.AccountEmail != "" {
			fmt.Fprintf(&b, " · %s", st.AccountEmail)
		}
		if st.Plan != "" {
			fmt.Fprintf(&b, " · plan: %s", st.Plan)
		}
		if st.PlanUntil != "" {
			fmt.Fprintf(&b, " (active until %s)", st.PlanUntil)
		}
		if st.ProjectID != "" {
			fmt.Fprintf(&b, " · project: %s", st.ProjectID)
		}
		fmt.Fprintf(&b, "\nsession %s · %s · %s · effort %s · turns %d", shortID(s.SessionID), s.Mode, s.Model, s.Effort, s.Turns)
		fmt.Fprintf(&b, "\ncontext %s/%s · cache %s %.0f%% · cost $%.4f", fmtTokens(s.LastPromptTokens), fmtTokens(s.ContextWindow), s.CacheState, s.CacheHitRatio*100, s.CostUSD)
		fmt.Fprintf(&b, "\nsandbox %s · checkpoints %v (%d) · cached approvals %d · mcp tools %d", st.Sandbox, st.Checkpoints, st.CheckpointCount, st.CachedApprovals, st.MCPTools)
		if st.Keepalive {
			b.WriteString(" · keepalive on")
		}
		if st.VerifyCommand != "" {
			fmt.Fprintf(&b, "\nverify: %s", st.VerifyCommand)
		}
		return actionResultMsg{note: b.String()}
	}
}

func (m Model) shutdownCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.rpcCtx()
		defer cancel()
		_ = m.client.Shutdown(ctx)
		return actionResultMsg{shouldQuit: true}
	}
}
