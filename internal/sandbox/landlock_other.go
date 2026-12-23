//go:build !linux

package sandbox

import "fmt"

// Available reports Landlock support (Linux only).
func Available() bool { return false }

func applyAndExec(workDir, command, mode string) error {
	return fmt.Errorf("landlock sandbox requires Linux")
}