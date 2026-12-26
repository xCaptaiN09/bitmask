//go:build linux

package crash

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// RedirectStderr tees the process stderr (fd 2) into a crash log file so even
// unrecoverable runtime failures (fatal errors, panics in unguarded
// goroutines) leave a durable report. The returned stop function restores the
// original stderr and returns the log path only when something was written.
func RedirectStderr() (stop func() string) {
	dir := Dir()
	path := filepath.Join(dir, fmt.Sprintf("stderr-%s-%d.log",
		time.Now().UTC().Format("20060102T150405Z"), os.Getpid()))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return func() string { return "" }
	}
	saved, err := unix.Dup(int(os.Stderr.Fd()))
	if err != nil {
		_ = f.Close()
		return func() string { return "" }
	}
	if err := unix.Dup3(int(f.Fd()), int(os.Stderr.Fd()), 0); err != nil {
		_ = unix.Close(saved)
		_ = f.Close()
		return func() string { return "" }
	}
	return func() string {
		_ = unix.Dup3(saved, int(os.Stderr.Fd()), 0)
		_ = unix.Close(saved)
		_ = f.Close()
		if info, err := os.Stat(path); err == nil && info.Size() > 0 {
			return path
		}
		_ = os.Remove(path)
		return ""
	}
}