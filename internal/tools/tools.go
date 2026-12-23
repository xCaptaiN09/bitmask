package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

const frontierSystemPrompt = `You are bitmask, a concise coding agent operating inside a local repository.
Use bash for inspection, edits, builds, and tests. Use invoke only when a skill is listed in the conversation.
Make minimal surgical changes matching existing conventions.
Never leave temporary files inside the repository.
Verify edits by running the relevant build or test command before reporting completion.
If a command fails or times out, inspect the exact error and fix the root cause before retrying.`

const guidedSystemPrompt = `You are bitmask, a concise coding agent operating inside a local repository.
Use read, edit, write, and bash directly. Use invoke only when a skill is listed in the conversation.
Prefer read and edit for targeted file inspection and minimal surgical changes matching existing conventions.
Pass raw:true to read only when you must re-display content already in active context.
Never leave temporary files inside the repository.
Verify edits by running the relevant build or test command before reporting completion.
If a command fails or times out, inspect the exact error and fix the root cause before retrying.`

// Frozen tool schema declarations. Never reorder keys or mutate per turn.
var (
	bashToolDef = session.ToolDef{
		Name:        "bash",
		Description: "Run a shell command in the workspace with an optional timeout in seconds.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"},"timeout_sec":{"type":"integer"}},"required":["command"]}`),
	}
	readToolDef = session.ToolDef{
		Name:        "read",
		Description: "Read a file or line range. Returns a compact stub if the exact version is still resident in context unless raw is true.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"},"raw":{"type":"boolean"}},"required":["path"]}`),
	}
	editToolDef = session.ToolDef{
		Name:        "edit",
		Description: "Replace one exact text match in a file and return the unified diff.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"old_string":{"type":"string"},"new_string":{"type":"string"}},"required":["path","old_string","new_string"]}`),
	}
	writeToolDef = session.ToolDef{
		Name:        "write",
		Description: "Create or overwrite a file atomically and return the unified diff.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}`),
	}
	invokeToolDef = session.ToolDef{
		Name:        "invoke",
		Description: "Invoke a harness-validated skill by name with a JSON arguments object.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"skill":{"type":"string"},"args":{"type":"object"}},"required":["skill"]}`),
	}
)

// SystemPrompt returns the minimal immutable runtime-only prompt for mode.
func SystemPrompt(mode session.Mode) (string, error) {
	switch mode {
	case session.ModeFrontier:
		return frontierSystemPrompt, nil
	case session.ModeGuided:
		return guidedSystemPrompt, nil
	default:
		return "", fmt.Errorf("unknown mode %q", mode)
	}
}

// SystemBlocks returns the immutable system prompt block slice for session.start.
func SystemBlocks(mode session.Mode) ([]session.TextBlock, error) {
	prompt, err := SystemPrompt(mode)
	if err != nil {
		return nil, err
	}
	return []session.TextBlock{{Type: session.BlockText, Text: prompt}}, nil
}

// ToolsForMode returns a fresh copy of the frozen tool definitions for mode.
func ToolsForMode(mode session.Mode) ([]session.ToolDef, error) {
	var src []session.ToolDef
	switch mode {
	case session.ModeFrontier:
		src = []session.ToolDef{bashToolDef, invokeToolDef}
	case session.ModeGuided:
		src = []session.ToolDef{bashToolDef, readToolDef, editToolDef, writeToolDef, invokeToolDef}
	default:
		return nil, fmt.Errorf("unknown mode %q", mode)
	}
	out := make([]session.ToolDef, len(src))
	for i, td := range src {
		schema := make(json.RawMessage, len(td.InputSchema))
		copy(schema, td.InputSchema)
		td.InputSchema = schema
		out[i] = td
	}
	return out, nil
}

// SchemaSHA256 returns the SHA-256 hex digest of the frozen tools array for mode.
func SchemaSHA256(mode session.Mode) (string, error) {
	defs, err := ToolsForMode(mode)
	if err != nil {
		return "", err
	}
	raw, err := marshalCanonicalJSON(defs)
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}

// HeaderSHA256 returns the SHA-256 hex digest of canonical {tools,system} for mode.
func HeaderSHA256(mode session.Mode) (string, error) {
	defs, err := ToolsForMode(mode)
	if err != nil {
		return "", err
	}
	sys, err := SystemBlocks(mode)
	if err != nil {
		return "", err
	}
	raw, err := marshalCanonicalJSON(session.CanonicalHeader{Tools: defs, System: sys})
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}

// CallRequest describes one tool invocation emitted by the assistant.
type CallRequest struct {
	ToolUseID     string
	Name          string
	Input         json.RawMessage
	ContextTokens int
}

// CallResult is returned by Registry.Execute for persistence and rendering.
type CallResult struct {
	Content string
	IsError bool
	Meta    *session.ToolResultMeta
}

// Config configures a Registry instance for a single session.
type Config struct {
	Mode        session.Mode
	WorkDir     string
	SessionID   string
	Approver    Approver
	Spill       *Spiller
	Residency   *Residency
	BashDefault time.Duration
	BashMax     time.Duration
	Sandbox     string // off | workspace-write | read-only (Linux Landlock)
	Diagnostics string // auto | off — fast syntax checks after edit/write
}

// Registry executes the frozen toolset locked to a session's Mode.
type Registry struct {
	mode        session.Mode
	workDir     string
	allowed     map[string]struct{}
	defs        []session.ToolDef
	approver    Approver
	spill       *Spiller
	residency   *Residency
	bashDefault time.Duration
	bashMax     time.Duration
	sandbox     string
	diagnostics string
}

// NewRegistry creates a tool registry locked to cfg.Mode.
func NewRegistry(cfg Config) (*Registry, error) {
	defs, err := ToolsForMode(cfg.Mode)
	if err != nil {
		return nil, err
	}
	workDir := cfg.WorkDir
	if workDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("getwd: %w", err)
		}
		workDir = wd
	}
	workDir, err = filepath.Abs(workDir)
	if err != nil {
		return nil, fmt.Errorf("abs workdir: %w", err)
	}

	approver := cfg.Approver
	if approver == nil {
		approver = DenyApprover{}
	}
	spiller := cfg.Spill
	if spiller == nil {
		spiller = NewSpiller(SpillConfig{SessionID: cfg.SessionID, WorkDir: workDir})
	}
	residency := cfg.Residency
	if residency == nil {
		residency = NewResidency()
	}
	bashDefault := cfg.BashDefault
	if bashDefault <= 0 {
		bashDefault = DefaultBashTimeout
	}
	bashMax := cfg.BashMax
	if bashMax <= 0 {
		bashMax = MaxBashTimeout
	}
	if bashDefault > bashMax {
		bashDefault = bashMax
	}

	allowed := make(map[string]struct{}, len(defs))
	for _, d := range defs {
		allowed[d.Name] = struct{}{}
	}
	return &Registry{
		mode:        cfg.Mode,
		workDir:     workDir,
		allowed:     allowed,
		defs:        defs,
		approver:    approver,
		spill:       spiller,
		residency:   residency,
		bashDefault: bashDefault,
		bashMax:     bashMax,
		sandbox:     cfg.Sandbox,
		diagnostics: cfg.Diagnostics,
	}, nil
}

// SetSandbox updates the bash sandbox mode (session-scoped, never mid-tool).
func (r *Registry) SetSandbox(mode string) { r.sandbox = mode }

// Sandbox returns the current bash sandbox mode.
func (r *Registry) Sandbox() string { return r.sandbox }

// Definitions returns a copy of the frozen tool definitions for this registry.
func (r *Registry) Definitions() []session.ToolDef {
	defs, _ := ToolsForMode(r.mode)
	return defs
}

// Execute dispatches one tool call while enforcing the locked mode toolset.
func (r *Registry) Execute(ctx context.Context, req CallRequest) CallResult {
	argsHash := hashCompactJSON(req.Input)
	if _, ok := r.allowed[req.Name]; !ok {
		return errResult(fmt.Sprintf("tool %q is not enabled in %s mode", req.Name, r.mode), argsHash)
	}

	var res CallResult
	switch req.Name {
	case "bash":
		res = r.execBash(ctx, req)
	case "read":
		res = r.execRead(req)
	case "edit":
		res = r.execEdit(req)
	case "write":
		res = r.execWrite(req)
	case "invoke":
		res = r.execInvoke(req)
	default:
		res = errResult(fmt.Sprintf("unknown tool %q", req.Name), argsHash)
	}

	if res.Meta == nil {
		res.Meta = &session.ToolResultMeta{}
	}
	if res.Meta.ArgsHash == "" {
		res.Meta.ArgsHash = argsHash
	}
	if !res.IsError && r.diagnostics != "off" && (req.Name == "edit" || req.Name == "write") && res.Meta.Path != "" && res.Meta.SpillPath == "" {
		if diag := diagnostics(res.Meta.Path); diag != "" {
			res.Content += "\n[diagnostics: syntax errors after this change]\n" + diag
		}
	}
	return res
}

type invokeArgs struct {
	Skill string          `json:"skill"`
	Args  json.RawMessage `json:"args"`
}

func (r *Registry) execInvoke(req CallRequest) CallResult {
	var args invokeArgs
	if err := json.Unmarshal(defaultObject(req.Input), &args); err != nil {
		return errResult(fmt.Sprintf("invalid invoke args: %v", err), "")
	}
	if strings.TrimSpace(args.Skill) == "" {
		return errResult("invoke requires non-empty skill", "")
	}
	if len(bytes.TrimSpace(args.Args)) > 0 {
		var buf bytes.Buffer
		if err := json.Compact(&buf, args.Args); err != nil || buf.Len() == 0 || buf.Bytes()[0] != '{' {
			return errResult("invoke args must be a JSON object", "")
		}
	}
	return errResult(fmt.Sprintf("skill invocation is not enabled in v1: %s", args.Skill), "")
}

func (r *Registry) resolvePath(p string) (absPath, displayPath string, err error) {
	if strings.TrimSpace(p) == "" {
		return "", "", errors.New("path must not be empty")
	}
	target := p
	if !filepath.IsAbs(target) {
		target = filepath.Join(r.workDir, target)
	}
	absPath, err = filepath.Abs(target)
	if err != nil {
		return "", "", err
	}
	absPath = filepath.Clean(absPath)
	rel, relErr := filepath.Rel(r.workDir, absPath)
	if relErr == nil && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." {
		displayPath = filepath.ToSlash(rel)
	} else {
		displayPath = absPath
	}
	return absPath, displayPath, nil
}

func errResult(msg, argsHash string) CallResult {
	meta := &session.ToolResultMeta{}
	if argsHash != "" {
		meta.ArgsHash = argsHash
	}
	return CallResult{
		Content: msg,
		IsError: true,
		Meta:    meta,
	}
}

func defaultObject(raw json.RawMessage) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []byte(`{}`)
	}
	return trimmed
}

func hashCompactJSON(raw json.RawMessage) string {
	src := defaultObject(raw)
	var buf bytes.Buffer
	if err := json.Compact(&buf, src); err != nil {
		return sha256Hex(src)
	}
	return sha256Hex(buf.Bytes())
}

func marshalCanonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if len(out) > 0 && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
	}
	return out, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".bitmask-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
