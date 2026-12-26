package protocol

import (
	"encoding/json"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

const (
	// Version is the JSON-RPC envelope version.
	Version = "2.0"

	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// Client -> Engine RPC methods.
const (
	MethodSessionStart    = "session.start"
	MethodSessionNew      = "session.new"
	MethodSessionResume   = "session.resume"
	MethodSessionList     = "session.list"
	MethodTurnSubmit      = "turn.submit"
	MethodTurnCancel      = "turn.cancel"
	MethodEffortSet       = "effort.set"
	MethodModelSet        = "model.set"
	MethodModeSet         = "mode.set"
	MethodHandoffCreate   = "handoff.create"
	MethodCostGet         = "cost.get"
	MethodApprovalsList   = "approvals.list"
	MethodApprovalsClear  = "approvals.clear"
	MethodApprovalRespond = "approval.respond"
	MethodShellRun        = "shell.run"
	MethodAgentsInit      = "agents.init"
	MethodSessionExport   = "session.export"
	MethodCheckpointList  = "checkpoint.list"
	MethodCheckpointUndo  = "checkpoint.undo"
	MethodSandboxSet      = "sandbox.set"
	MethodSessionFork     = "session.fork"
	MethodMCPList         = "mcp.list"
	MethodModelsList      = "models.list"
	MethodEffortsList     = "efforts.list"
	MethodProviderList    = "provider.list"
	MethodProviderSet     = "provider.set"
	MethodPermissionsSet  = "permissions.set"
	MethodThinkingSet     = "thinking.set"
	MethodSessionTrace    = "session.trace"
	MethodSessionPs       = "session.ps"
	MethodSessionDiff     = "session.diff"
	MethodAuthLogin       = "auth.login"
	MethodStatusGet       = "status.get"
	MethodShutdown        = "shutdown"
)

// Engine -> Client notifications.
const (
	NotifyStream          = "event.stream"
	NotifyToolResult      = "event.tool_result"
	NotifyStatus          = "event.status"
	NotifyApprovalRequest = "event.approval_request"
	NotifyTurnDone        = "event.turn_done"
	NotifyNote            = "event.note"
)

// Message is a typed JSON-RPC 2.0 / NDJSON envelope with no map[string]any fields.
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError carries a structured JSON-RPC error.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// SessionStartParams configures a new session.
type SessionStartParams struct {
	Mode      session.Mode `json:"mode,omitempty"`
	Model     string       `json:"model,omitempty"`
	Provider  string       `json:"provider,omitempty"`
	Effort    string       `json:"effort,omitempty"`
	RepoPath  string       `json:"repo_path,omitempty"`
	SessionID string       `json:"session_id,omitempty"`
}

// SessionResumeParams selects an existing session by ID.
type SessionResumeParams struct {
	SessionID string `json:"session_id"`
}

// SessionListParams filters saved sessions by repository path when set.
type SessionListParams struct {
	RepoPath string `json:"repo_path,omitempty"`
}

// SessionListResult returns saved session metadata entries.
type SessionListResult struct {
	Sessions []session.SessionMeta `json:"sessions"`
}

// SessionSnapshot summarizes the active session state for status bars and clients.
type SessionSnapshot struct {
	SessionID         string       `json:"session_id"`
	RepoPath          string       `json:"repo_path,omitempty"`
	Mode              session.Mode `json:"mode"`
	Provider          string       `json:"provider"`
	Model             string       `json:"model"`
	Effort            string       `json:"effort"`
	Turns             int          `json:"turns"`
	EventCount        int          `json:"event_count"`
	CacheState        string       `json:"cache_state"`
	CacheTTLRemainSec int          `json:"cache_ttl_remain_sec,omitempty"`
	LastPromptTokens  int          `json:"last_prompt_tokens,omitempty"`
	ContextWindow     int          `json:"context_window,omitempty"`
	CostUSD           float64      `json:"cost_usd,omitempty"`
	CacheHitRatio     float64      `json:"cache_hit_ratio,omitempty"`
	ReconcileRatio    float64      `json:"reconcile_ratio,omitempty"`
	HeaderSHA256      string       `json:"header_sha256,omitempty"`
	TurnActive        bool         `json:"turn_active"`
	ParentSessionID   string       `json:"parent_session_id,omitempty"`
}

// TurnSubmitParams submits one user message to start a turn.
type TurnSubmitParams struct {
	Text string `json:"text"`
}

// TurnSubmitResult acknowledges asynchronous turn acceptance.
type TurnSubmitResult struct {
	Accepted bool   `json:"accepted"`
	Session  string `json:"session_id"`
}

// EffortSetParams requests a session-scoped effort change.
type EffortSetParams struct {
	Effort  string `json:"effort"`
	Confirm bool   `json:"confirm,omitempty"`
}

// EffortSetResult reports whether the effort change applied or needs confirmation.
type EffortSetResult struct {
	Applied               bool   `json:"applied"`
	Effort                string `json:"effort"`
	CacheSafe             bool   `json:"cache_safe"`
	NeedsConfirmation     bool   `json:"needs_confirmation,omitempty"`
	EstimatedRebillTokens int    `json:"estimated_rebill_tokens,omitempty"`
	Warning               string `json:"warning,omitempty"`
}

// ModelSetParams requests a model change (safe pre-turn-1; warns mid-thread).
type ModelSetParams struct {
	Model   string `json:"model"`
	Confirm bool   `json:"confirm,omitempty"`
}

// ModelSetResult reports whether the model changed, stayed pending confirmation,
// or recommends /handoff.
type ModelSetResult struct {
	Applied               bool    `json:"applied"`
	SessionID             string  `json:"session_id"`
	Model                 string  `json:"model"`
	NeedsConfirmation     bool    `json:"needs_confirmation,omitempty"`
	SuggestHandoff        bool    `json:"suggest_handoff,omitempty"`
	EstimatedRebillTokens int     `json:"estimated_rebill_tokens,omitempty"`
	EstimatedCostUSD      float64 `json:"estimated_cost_usd,omitempty"`
	Warning               string  `json:"warning,omitempty"`
}

// ModeSetParams requests changing toolset mode (pre-turn-1 only).
type ModeSetParams struct {
	Mode session.Mode `json:"mode"`
}

// HandoffParams starts a linked child session with a deterministic state packet.
type HandoffParams struct {
	Model  string       `json:"model,omitempty"`
	Mode   session.Mode `json:"mode,omitempty"`
	Reason string       `json:"reason,omitempty"`
}

// HandoffResult returns the child session snapshot and generated packet text.
type HandoffResult struct {
	OldSessionID string          `json:"old_session_id"`
	Snapshot     SessionSnapshot `json:"snapshot"`
	Packet       string          `json:"packet"`
}

// CostStatus reports token accounting and reconciliation ratios for the active session.
type CostStatus struct {
	SessionID            string  `json:"session_id"`
	Turns                int     `json:"turns"`
	InputTokens          int     `json:"input_tokens"`
	OutputTokens         int     `json:"output_tokens"`
	CacheReadTokens      int     `json:"cache_read_tokens"`
	CacheWriteTokens     int     `json:"cache_write_tokens"`
	EstimatedInputTokens int     `json:"estimated_input_tokens"`
	CostUSD              float64 `json:"cost_usd"`
	CacheHitRatio        float64 `json:"cache_hit_ratio"`
	ReconcileRatio       float64 `json:"reconcile_ratio"`
	CacheState           string  `json:"cache_state"`
	CacheTTLRemainSec    int     `json:"cache_ttl_remain_sec,omitempty"`
	LastPromptTokens     int     `json:"last_prompt_tokens,omitempty"`
	ContextWindow        int     `json:"context_window,omitempty"`
	CacheSavingsUSD      float64 `json:"cache_savings_usd,omitempty"`
	KeepaliveCostUSD     float64 `json:"keepalive_cost_usd,omitempty"`
}

// ApprovalEntry describes one cached bash command approval.
type ApprovalEntry struct {
	Hash    string `json:"hash"`
	Command string `json:"command"`
}

// ApprovalsListResult returns all cached bash approvals.
type ApprovalsListResult struct {
	Approvals []ApprovalEntry `json:"approvals"`
}

// ApprovalRespondParams resolves a pending approval request from the engine.
type ApprovalRespondParams struct {
	RequestID string `json:"request_id"`
	Approved  bool   `json:"approved"`
	Cache     bool   `json:"cache,omitempty"`
}

// AckResult is a minimal boolean acknowledgement payload.
type AckResult struct {
	OK bool `json:"ok"`
}

// ShellRunParams runs a human-typed shell command (! passthrough).
type ShellRunParams struct {
	Command string `json:"command"`
}

// ShellRunResult returns the command output.
type ShellRunResult struct {
	Output  string `json:"output"`
	IsError bool   `json:"is_error,omitempty"`
}

// InitDocResult reports the AGENTS.md path and whether it was created.
type InitDocResult struct {
	Path    string `json:"path"`
	Created bool   `json:"created"`
}

// ExportParams selects an export destination (empty = default path).
type ExportParams struct {
	Path string `json:"path,omitempty"`
}

// ExportResult reports the written transcript path and size.
type ExportResult struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"`
}

// NoteNotification carries a non-fatal advisory to the client.
type NoteNotification struct {
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
}

// CheckpointEntry describes one worktree snapshot.
type CheckpointEntry struct {
	Ref     string `json:"ref"`
	Label   string `json:"label"`
	Created string `json:"created"`
}

// CheckpointListResult lists snapshots for the active session.
type CheckpointListResult struct {
	Enabled     bool              `json:"enabled"`
	Checkpoints []CheckpointEntry `json:"checkpoints"`
}

// UndoResult reports the restored checkpoint label and remaining count.
type UndoResult struct {
	Restored  string `json:"restored"`
	Remaining int    `json:"remaining"`
}

// SandboxSetParams selects a bash sandbox mode.
type SandboxSetParams struct {
	Mode string `json:"mode"`
}

// SandboxSetResult reports the applied sandbox mode and kernel support.
type SandboxSetResult struct {
	Mode      string `json:"mode"`
	Available bool   `json:"available"`
	Note      string `json:"note,omitempty"`
}

// MCPToolEntry describes one discovered MCP tool.
type MCPToolEntry struct {
	Server      string `json:"server"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// MCPListResult lists MCP tools available in the active session.
type MCPListResult struct {
	Tools []MCPToolEntry `json:"tools"`
}

// ModelInfo describes one model the active provider/plan offers.
type ModelInfo struct {
	ID            string        `json:"id"`
	DisplayName   string        `json:"display_name,omitempty"`
	Description   string        `json:"description,omitempty"`
	ContextWindow int           `json:"context_window,omitempty"`
	DefaultEffort string        `json:"default_effort,omitempty"`
	Efforts       []EffortLevel `json:"efforts,omitempty"`
	Recommended   bool          `json:"recommended,omitempty"`
	Available     bool          `json:"available"`
	Older         bool          `json:"older,omitempty"`
	QuotaFraction float64       `json:"quota_fraction"` // -1 = unknown
	QuotaReset    string        `json:"quota_reset,omitempty"`
	LockedNote    string        `json:"locked_note,omitempty"`
}

// EffortLevel is one reasoning effort supported by the active model/plan.
type EffortLevel struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
	Default     bool   `json:"default,omitempty"`
}

// EffortsListResult returns the live reasoning levels for the active model.
type EffortsListResult struct {
	Model   string        `json:"model"`
	Source  string        `json:"source"` // "live" | "preset"
	Current string        `json:"current"`
	Efforts []EffortLevel `json:"efforts"`
	Note    string        `json:"note,omitempty"`
}

// ProviderEntry describes one selectable provider and its readiness.
type ProviderEntry struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Tag    string `json:"tag,omitempty"`
	Detail string `json:"detail,omitempty"`
	Active bool   `json:"active,omitempty"`
	Ready  bool   `json:"ready"`
	Note   string `json:"note,omitempty"`
}

// ProvidersListResult lists configured/available providers for the picker.
type ProvidersListResult struct {
	Active    string          `json:"active"`
	Providers []ProviderEntry `json:"providers"`
}

// ProviderSetParams switches the active provider (starts a fresh session).
type ProviderSetParams struct {
	Provider string `json:"provider"`
}

// ProviderSetResult reports the new session after a provider switch.
type ProviderSetResult struct {
	Snapshot SessionSnapshot `json:"snapshot"`
	Note     string          `json:"note,omitempty"`
}

// PermissionsSetParams selects the session tool-permission level.
type PermissionsSetParams struct {
	Level string `json:"level"` // approval | auto | full
}

// PermissionsSetResult reports the applied permission level.
type PermissionsSetResult struct {
	Level string `json:"level"`
	Note  string `json:"note,omitempty"`
}

// ThinkingSetParams persists the thinking-display preference.
type ThinkingSetParams struct {
	Show bool `json:"show"`
}

// TraceEntry is one step in the session execution trace.
type TraceEntry struct {
	Seq        int64  `json:"seq"`
	Time       string `json:"time,omitempty"`
	Kind       string `json:"kind"`
	Detail     string `json:"detail,omitempty"`
	Bytes      int    `json:"bytes,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// TraceResult returns the ordered execution trace of the active session.
type TraceResult struct {
	Entries []TraceEntry `json:"entries"`
}

// PsParams selects one shell execution by tool-use ID (empty = list all).
type PsParams struct {
	ID string `json:"id,omitempty"`
}

// PsEntry describes one bash execution recorded in the session.
type PsEntry struct {
	ID        string `json:"id"`
	Command   string `json:"command"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
	Bytes     int    `json:"bytes"`
	SpillPath string `json:"spill_path,omitempty"`
	Time      string `json:"time,omitempty"`
	Output    string `json:"output,omitempty"`
}

// PsResult lists shell executions or returns one full output.
type PsResult struct {
	Commands []PsEntry `json:"commands,omitempty"`
	Entry    *PsEntry  `json:"entry,omitempty"`
}

// DiffParams selects a file-tool diff by tool-use ID (empty = latest).
type DiffParams struct {
	ID string `json:"id,omitempty"`
}

// DiffResult returns one recorded unified diff.
type DiffResult struct {
	ID   string `json:"id"`
	Path string `json:"path,omitempty"`
	Diff string `json:"diff"`
}

// LoginParams starts an async browser OAuth login for a subscription provider.
type LoginParams struct {
	Provider string `json:"provider"`
}

// ModelsListResult returns the live catalog or the static preset fallback.
type ModelsListResult struct {
	Provider string      `json:"provider"`
	Source   string      `json:"source"` // "live" | "preset"
	Models   []ModelInfo `json:"models"`
	Note     string      `json:"note,omitempty"`
}

// StatusResult is the /status payload: session, account, plan, and safety state.
type StatusResult struct {
	Snapshot        SessionSnapshot `json:"snapshot"`
	Provider        string          `json:"provider"`
	BaseURL         string          `json:"base_url,omitempty"`
	AuthMethod      string          `json:"auth_method"` // "oauth" | "api_key" | "none"
	AccountEmail    string          `json:"account_email,omitempty"`
	Plan            string          `json:"plan,omitempty"`
	PlanUntil       string          `json:"plan_until,omitempty"`
	ProjectID       string          `json:"project_id,omitempty"`
	Sandbox         string          `json:"sandbox"`
	Permissions     string          `json:"permissions"`
	Checkpoints     bool            `json:"checkpoints"`
	CheckpointCount int             `json:"checkpoint_count"`
	CachedApprovals int             `json:"cached_approvals"`
	Keepalive       bool            `json:"keepalive"`
	VerifyCommand   string          `json:"verify_command,omitempty"`
	MCPTools        int             `json:"mcp_tools"`
	ConfigPath      string          `json:"config_path,omitempty"`
	Version         string          `json:"version,omitempty"`
}

// StreamNotification forwards incremental provider stream events to clients.
type StreamNotification struct {
	SessionID  string          `json:"session_id"`
	Type       string          `json:"type"`
	Index      int             `json:"index,omitempty"`
	Text       string          `json:"text,omitempty"`
	Thinking   string          `json:"thinking,omitempty"`
	ToolUseID  string          `json:"tool_use_id,omitempty"`
	ToolName   string          `json:"tool_name,omitempty"`
	InputDelta string          `json:"input_delta,omitempty"`
	StopReason string          `json:"stop_reason,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

// ToolResultNotification delivers tool output and diff metadata to clients.
type ToolResultNotification struct {
	SessionID string `json:"session_id"`
	ToolUseID string `json:"tool_use_id"`
	ToolName  string `json:"tool_name"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error,omitempty"`
	Diff      string `json:"diff,omitempty"`
	SpillPath string `json:"spill_path,omitempty"`
	Deduped   bool   `json:"deduped,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
}

// ApprovalRequestNotification asks the client to approve an uncached bash command.
type ApprovalRequestNotification struct {
	SessionID   string `json:"session_id"`
	RequestID   string `json:"request_id"`
	Command     string `json:"command"`
	CommandHash string `json:"command_hash"`
}

// TurnDoneNotification signals end of a turn (completed, cancelled, or errored).
type TurnDoneNotification struct {
	SessionID  string     `json:"session_id"`
	StopReason string     `json:"stop_reason,omitempty"`
	Cancelled  bool       `json:"cancelled,omitempty"`
	Error      string     `json:"error,omitempty"`
	Cost       CostStatus `json:"cost"`
}
