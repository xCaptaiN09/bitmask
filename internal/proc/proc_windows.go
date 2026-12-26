//go:build windows

package proc

import (
	"os/exec"
	"strconv"
	"syscall"
)

// createNewProcessGroup isolates the child so console signals do not propagate
// to bitmask itself.
const createNewProcessGroup = 0x00000200

// SysAttr returns Windows process creation flags.
func SysAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
}

// KillGroup force-kills the process tree rooted at pid via taskkill.
func KillGroup(pid int) error {
	return exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid)).Run()
}

// Alive reports whether pid is still running.
func Alive(pid int) bool {
	h, err := syscall.OpenProcess(syscall.PROCESS_QUERY_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}

// KillPID force-kills a single process.
func KillPID(pid int) {
	_ = exec.Command("taskkill", "/F", "/PID", strconv.Itoa(pid)).Run()
}