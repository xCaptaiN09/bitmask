// Package crash captures panics into durable reports so a failure never
// silently kills the terminal: every guarded goroutine writes a timestamped
// log (reason, context, full stack) under the user's state directory and
// surfaces the path in the UI.
package crash

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

// Dir returns $XDG_STATE_HOME/bitmask/crashes (fallback
// ~/.local/state/bitmask/crashes), creating it with 0o700.
func Dir() string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return filepath.Join(os.TempDir(), "bitmask-crashes")
		}
		base = filepath.Join(home, ".local", "state")
	}
	dir := filepath.Join(base, "bitmask", "crashes")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

// Capture writes a crash report for a recovered panic value and returns the
// report path ("" when the report could not be written). The stack must be
// captured by the caller inside the deferred recover, before unwinding.
func Capture(r any, context string) string {
	return writeReport(fmt.Sprint(r), debug.Stack(), context)
}

// CaptureStack writes a report with an explicit stack (used by top-level
// handlers that already hold a stack trace).
func CaptureStack(reason string, stack []byte, context string) string {
	return writeReport(reason, stack, context)
}

func writeReport(reason string, stack []byte, context string) string {
	dir := Dir()
	path := filepath.Join(dir, fmt.Sprintf("crash-%s-%d.log",
		time.Now().UTC().Format("20060102T150405Z"), os.Getpid()))
	var b strings.Builder
	b.WriteString("bitmask crash report\n")
	b.WriteString("time:    " + time.Now().UTC().Format(time.RFC3339Nano) + "\n")
	b.WriteString("version: " + buildVersion() + "\n")
	b.WriteString("go:      " + runtime.Version() + " " + runtime.GOOS + "/" + runtime.GOARCH + "\n")
	if context != "" {
		b.WriteString("context: " + context + "\n")
	}
	b.WriteString("reason:  " + reason + "\n\n")
	b.Write(stack)
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return ""
	}
	return path
}

func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		v := bi.Main.Version
		if v == "" || v == "(devel)" {
			for _, s := range bi.Settings {
				if s.Key == "vcs.revision" && len(s.Value) >= 8 {
					return "devel-" + s.Value[:8]
				}
			}
			return "devel"
		}
		return v
	}
	return "unknown"
}

// Go runs fn in a goroutine guarded by panic capture. A panic is logged to a
// crash report instead of taking down the whole process.
func Go(context string, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				Capture(r, context)
			}
		}()
		fn()
	}()
}