//go:build linux

package sandbox_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/sandbox"
)

func buildHelper(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "bitmask-test")
	cmd := exec.Command("go", "build", "-o", exe, "./cmd/bitmask")
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v: %s", err, out)
	}
	return exe
}

func runHelper(t *testing.T, exe, workDir, mode, command string) (string, error) {
	t.Helper()
	cmd := exec.Command(exe, workDir, command)
	cmd.Env = append(os.Environ(), sandbox.HelperEnv+"=1", "BITMASK_SANDBOX_MODE="+mode)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestWorkspaceWriteSandbox(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("landlock unavailable")
	}
	exe := buildHelper(t)
	work := t.TempDir()

	// Write inside workspace succeeds.
	out, err := runHelper(t, exe, work, sandbox.ModeWorkspaceWrite, "echo hi > inside.txt && cat inside.txt")
	if err != nil || strings.TrimSpace(out) != "hi" {
		t.Fatalf("inside write must succeed: %v: %s", err, out)
	}

	// Write outside workspace/root caches is denied.
	outside := "/var/tmp/bitmask-ll-test-" + filepath.Base(work)
	defer os.Remove(outside)
	out, err = runHelper(t, exe, work, sandbox.ModeWorkspaceWrite, "echo nope > "+outside)
	if err == nil {
		t.Fatalf("outside write must be denied, got: %s", out)
	}
	if _, statErr := os.Stat(outside); !os.IsNotExist(statErr) {
		t.Fatal("outside file must not exist")
	}

	// Reads outside workspace still work.
	out, err = runHelper(t, exe, work, sandbox.ModeWorkspaceWrite, "head -c 4 /etc/hostname")
	if err != nil {
		t.Fatalf("outside read must succeed: %v: %s", err, out)
	}
}

func TestReadOnlySandbox(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("landlock unavailable")
	}
	exe := buildHelper(t)
	work := t.TempDir()
	out, err := runHelper(t, exe, work, sandbox.ModeReadOnly, "echo hi > inside.txt")
	if err == nil {
		t.Fatalf("read-only must deny writes, got: %s", out)
	}
	if _, statErr := os.Stat(filepath.Join(work, "inside.txt")); !os.IsNotExist(statErr) {
		t.Fatal("file must not be created in read-only mode")
	}
	out, err = runHelper(t, exe, work, sandbox.ModeReadOnly, "ls / >/dev/null && echo read-ok")
	if err != nil || strings.TrimSpace(out) != "read-ok" {
		t.Fatalf("read-only must allow reads: %v: %s", err, out)
	}
}