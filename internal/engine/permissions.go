package engine

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/tools"
)

// permissionGate wraps the interactive approver with a session-scoped policy:
//
//	approval — every uncached command prompts (default)
//	auto     — safe commands run without prompting; risky ones still prompt
//	full     — everything runs without prompting (use inside a sandbox)
type permissionGate struct {
	mu    sync.Mutex
	level string
	inner tools.Approver
}

func (g *permissionGate) Approve(ctx context.Context, command string) (bool, error) {
	g.mu.Lock()
	level := g.level
	g.mu.Unlock()
	switch level {
	case "full":
		return true, nil
	case "auto":
		if safeBashCommand(command) {
			return true, nil
		}
	}
	return g.inner.Approve(ctx, command)
}

func (g *permissionGate) set(level string) {
	g.mu.Lock()
	g.level = level
	g.mu.Unlock()
}

func (g *permissionGate) get() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.level
}

// SetPermissions applies a session-scoped tool permission level.
func (e *Engine) SetPermissions(level string) (protocol.PermissionsSetResult, error) {
	level = strings.ToLower(strings.TrimSpace(level))
	switch level {
	case "approval", "auto", "full":
	default:
		return protocol.PermissionsSetResult{}, fmt.Errorf("invalid permissions %q (expected approval, auto, or full)", level)
	}
	if e.permGate == nil {
		return protocol.PermissionsSetResult{}, fmt.Errorf("permissions are fixed in headless/auto-approve mode")
	}
	e.permGate.set(level)
	e.rememberLast(func(st *config.LastState) { st.Permissions = level })
	note := map[string]string{
		"approval": "every new bash command asks first",
		"auto":     "safe commands run silently; risky commands still ask",
		"full":     "all commands run without asking — pair with /sandbox",
	}[level]
	return protocol.PermissionsSetResult{Level: level, Note: note}, nil
}

func (e *Engine) permissionsLevel() string {
	if e.permGate != nil {
		return e.permGate.get()
	}
	if _, ok := e.approver.(tools.AutoApprover); ok {
		return "full"
	}
	return "approval"
}

// riskyBashPatterns are commands that must never auto-run in "auto" mode.
var riskyBashPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(^|[;&|]\s*)(sudo|doas)\s`),
	regexp.MustCompile(`\brm\s+(-[a-zA-Z]*[rf][a-zA-Z]*\s+)+(/|~|\$HOME|\.\.|\.( |\t|$))`),
	regexp.MustCompile(`\b(mkfs|fdisk|parted|shutdown|reboot|halt|poweroff)\b`),
	regexp.MustCompile(`\bdd\b.*\bof=/dev/`),
	regexp.MustCompile(`>\s*/dev/(sd|nvme|disk|mmcblk)`),
	regexp.MustCompile(`\bchmod\s+(-[a-zA-Z]+\s+)*777\s+/`),
	regexp.MustCompile(`\bchown\s+-[a-zA-Z]*R[a-zA-Z]*\s+[^|;]*/(\s|$)`),
	regexp.MustCompile(`(curl|wget)\b[^|;]*\|\s*(sudo\s+)?(ba|z|da|k|fi)?sh\b`),
	regexp.MustCompile(`\bgit\s+push\b.*(--force|-f)\b`),
	regexp.MustCompile(`\bgit\s+(reset\s+--hard|clean\s+-[a-zA-Z]*[fd])`),
	regexp.MustCompile(`\b(ssh|scp|sftp)\s`),
	regexp.MustCompile(`\b(npm|yarn|pnpm|cargo|gem|twine)\s+(publish|upload)\b`),
	regexp.MustCompile(`:\(\)\s*\{`),
	regexp.MustCompile(`\b(eval|base64\s+-d)\b.*\|\s*(ba)?sh\b`),
}

// safeBashCommand reports whether a command is low-risk enough to auto-run.
// Conservative: anything matching a destructive/exfil/remote pattern prompts.
func safeBashCommand(command string) bool {
	c := strings.TrimSpace(command)
	if c == "" {
		return false
	}
	for _, re := range riskyBashPatterns {
		if re.MatchString(c) {
			return false
		}
	}
	return true
}