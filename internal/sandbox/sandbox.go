// Package sandbox applies Linux Landlock filesystem restrictions to bash
// child processes via a re-exec helper. Pure Go, no cgo.
package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Modes supported by the bash sandbox.
const (
	ModeOff            = "off"
	ModeWorkspaceWrite = "workspace-write"
	ModeReadOnly       = "read-only"
)

// ValidateMode normalizes and validates a sandbox mode string.
func ValidateMode(m string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "", ModeOff:
		return ModeOff, nil
	case ModeWorkspaceWrite:
		return ModeWorkspaceWrite, nil
	case ModeReadOnly:
		return ModeReadOnly, nil
	default:
		return "", fmt.Errorf("invalid sandbox mode %q (expected off, workspace-write, read-only)", m)
	}
}

// HelperEnv marks a re-executed bitmask process as a sandbox helper.
const HelperEnv = "BITMASK_SANDBOX_HELPER"

// MaybeRunHelper must be called first thing in main(). When the process was
// re-executed as a sandbox helper it applies Landlock and execs sh; it never
// returns in that case.
func MaybeRunHelper() {
	if os.Getenv(HelperEnv) != "1" {
		return
	}
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "sandbox helper: missing workdir/command")
		os.Exit(127)
	}
	workDir, command := os.Args[1], os.Args[2]
	mode := os.Getenv("BITMASK_SANDBOX_MODE")
	if mode == "" {
		mode = ModeWorkspaceWrite
	}
	if err := applyAndExec(workDir, command, mode); err != nil {
		fmt.Fprintf(os.Stderr, "sandbox helper: %v\n", err)
		os.Exit(126)
	}
}

// writeRoots returns directories writable under mode.
func writeRoots(workDir, mode string) []string {
	if mode == ModeReadOnly {
		return nil
	}
	roots := []string{workDir, os.TempDir(), "/tmp"}
	if home, err := os.UserHomeDir(); err == nil {
		// Go build/module caches live under HOME; allow the cache dirs only.
		roots = append(roots, filepath.Join(home, ".cache"))
	}
	if gopath := os.Getenv("GOPATH"); gopath != "" {
		roots = append(roots, gopath)
	} else if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "go"))
	}
	return roots
}