package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/sandbox"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

const (
	// DefaultBashTimeout is used when timeout_sec is omitted or <= 0.
	DefaultBashTimeout = 120 * time.Second
	// MaxBashTimeout caps model-requested timeouts.
	MaxBashTimeout = 1800 * time.Second
)

// Approver gates bash command execution.
type Approver interface {
	Approve(ctx context.Context, command string) (bool, error)
}

// AutoApprover approves every command without prompting (for headless/eval runs).
type AutoApprover struct{}

// Approve always returns true.
func (AutoApprover) Approve(context.Context, string) (bool, error) {
	return true, nil
}

// DenyApprover fails closed when no approver is configured.
type DenyApprover struct{}

// Approve always returns false.
func (DenyApprover) Approve(context.Context, string) (bool, error) {
	return false, nil
}

// CachedApproval records one approved command line hash for inspection/reset.
type CachedApproval struct {
	Hash    string
	Command string
}

// ApprovalDecision controls whether a bash command runs and whether the
// approval is cached for future identical command-line hashes.
type ApprovalDecision struct {
	Approved bool
	Cache    bool
}

// CachedApprover caches positive approvals keyed by SHA-256 of the command line.
type CachedApprover struct {
	mu       sync.Mutex
	decide   func(ctx context.Context, command, cmdHash string) (ApprovalDecision, error)
	approved map[string]string
}

// NewCachedApprover wraps a boolean prompt callback and caches approved hashes.
func NewCachedApprover(prompt func(ctx context.Context, command, cmdHash string) (bool, error)) *CachedApprover {
	var decide func(ctx context.Context, command, cmdHash string) (ApprovalDecision, error)
	if prompt != nil {
		decide = func(ctx context.Context, command, cmdHash string) (ApprovalDecision, error) {
			ok, err := prompt(ctx, command, cmdHash)
			return ApprovalDecision{Approved: ok, Cache: ok}, err
		}
	}
	return NewDecisionApprover(decide)
}

// NewDecisionApprover wraps a callback that distinguishes approve-once vs approve-and-cache.
func NewDecisionApprover(decide func(ctx context.Context, command, cmdHash string) (ApprovalDecision, error)) *CachedApprover {
	return &CachedApprover{
		decide:   decide,
		approved: make(map[string]string),
	}
}

// CommandHash returns the lowercase hex SHA-256 digest of command.
func CommandHash(command string) string {
	return sha256Hex([]byte(command))
}

// Approve returns true immediately if the command hash is cached; otherwise it
// calls decide and caches the hash only when Approved && Cache.
func (c *CachedApprover) Approve(ctx context.Context, command string) (bool, error) {
	hash := CommandHash(command)

	c.mu.Lock()
	if _, ok := c.approved[hash]; ok {
		c.mu.Unlock()
		return true, nil
	}
	decide := c.decide
	c.mu.Unlock()

	if decide == nil {
		return false, nil
	}
	dec, err := decide(ctx, command, hash)
	if err != nil {
		return false, err
	}
	if dec.Approved && dec.Cache {
		c.mu.Lock()
		c.approved[hash] = command
		c.mu.Unlock()
	}
	return dec.Approved, nil
}

// List returns cached approvals sorted by hash.
func (c *CachedApprover) List() []CachedApproval {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]CachedApproval, 0, len(c.approved))
	for h, cmd := range c.approved {
		out = append(out, CachedApproval{Hash: h, Command: cmd})
	}
	slices.SortFunc(out, func(a, b CachedApproval) int {
		return strings.Compare(a.Hash, b.Hash)
	})
	return out
}

// Clear removes all cached command approvals.
func (c *CachedApprover) Clear() {
	c.mu.Lock()
	clear(c.approved)
	c.mu.Unlock()
}

type bashArgs struct {
	Command    string `json:"command"`
	TimeoutSec int    `json:"timeout_sec"`
}

func (r *Registry) execBash(ctx context.Context, req CallRequest) CallResult {
	var args bashArgs
	if err := json.Unmarshal(defaultObject(req.Input), &args); err != nil {
		return errResult(fmt.Sprintf("invalid bash args: %v", err), "")
	}
	if strings.TrimSpace(args.Command) == "" {
		return errResult("bash requires non-empty command", "")
	}

	ok, err := r.approver.Approve(ctx, args.Command)
	if err != nil {
		return errResult(fmt.Sprintf("command approval error: %v", err), "")
	}
	if !ok {
		return errResult("command denied by confirmation gate", "")
	}

	timeout := r.bashDefault
	if args.TimeoutSec > 0 {
		timeout = time.Duration(args.TimeoutSec) * time.Second
		if timeout > r.bashMax {
			timeout = r.bashMax
		}
	}
	return r.runBashCommand(ctx, args.Command, timeout, req.ContextTokens)
}

// RunUserShell executes a command the human typed directly (TUI ! passthrough).
// The confirmation gate does not apply: typing the command is the approval.
func (r *Registry) RunUserShell(ctx context.Context, command string) CallResult {
	if strings.TrimSpace(command) == "" {
		return errResult("empty command", "")
	}
	return r.runBashCommand(ctx, command, r.bashDefault, 0)
}

func (r *Registry) runBashCommand(ctx context.Context, command string, timeout time.Duration, contextTokens int) CallResult {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cmd *exec.Cmd
	sandboxNote := ""
	if r.sandbox != "" && r.sandbox != sandbox.ModeOff {
		if sandbox.Available() {
			exe, err := os.Executable()
			if err == nil {
				cmd = exec.CommandContext(runCtx, exe, r.workDir, command)
				cmd.Env = append(os.Environ(), sandbox.HelperEnv+"=1", "BITMASK_SANDBOX_MODE="+r.sandbox)
			}
		}
		if cmd == nil {
			if r.sandbox == sandbox.ModeReadOnly {
				return errResult("read-only sandbox requires Linux Landlock; command denied", "")
			}
			sandboxNote = "[sandbox unavailable on this kernel; ran with confirmation gate only]\n"
		}
	}
	if cmd == nil {
		cmd = exec.CommandContext(runCtx, "sh", "-c", command)
	}
	cmd.Dir = r.workDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	runErr := cmd.Run()
	output := sandboxNote + buf.String()

	meta := &session.ToolResultMeta{}
	isError := false
	switch {
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		isError = true
		if output != "" && !strings.HasSuffix(output, "\n") {
			output += "\n"
		}
		output += fmt.Sprintf("[timed out after %s]", timeout)
	case errors.Is(runCtx.Err(), context.Canceled):
		isError = true
		if output != "" && !strings.HasSuffix(output, "\n") {
			output += "\n"
		}
		output += "[cancelled]"
	case runErr != nil:
		isError = true
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			code := exitErr.ExitCode()
			meta.ExitCode = &code
			if output != "" && !strings.HasSuffix(output, "\n") {
				output += "\n"
			}
			output += fmt.Sprintf("[exit %d]", code)
		} else {
			if output != "" && !strings.HasSuffix(output, "\n") {
				output += "\n"
			}
			output += fmt.Sprintf("[exec error: %v]", runErr)
		}
	default:
		zero := 0
		meta.ExitCode = &zero
	}

	content, spillPath, spillErr := r.spill.Apply("bash", contextTokens, output)
	if spillErr != nil {
		return errResult(fmt.Sprintf("spill error: %v", spillErr), "")
	}
	meta.SpillPath = spillPath

	return CallResult{
		Content: content,
		IsError: isError,
		Meta:    meta,
	}
}
