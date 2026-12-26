//go:build !windows

// Package proc isolates platform-specific process-group handling so the bash
// tool and eval oracle compile on every release target.
package proc

import (
	"errors"
	"syscall"
)

// SysAttr puts the child in its own process group so the whole tree can be
// killed on timeout/cancel.
func SysAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// KillGroup SIGKILLs the process group led by pid. A vanished group is success.
func KillGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// Alive reports whether pid still exists (zombies count as alive here; callers
// on Linux additionally inspect /proc for zombie state).
func Alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// KillPID SIGKILLs a single process, ignoring an already-dead target.
func KillPID(pid int) {
	_ = syscall.Kill(pid, syscall.SIGKILL)
}