package checkpoint

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func initRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-qm", "init")
	return dir
}

func TestCaptureRestoreUndoCycle(t *testing.T) {
	dir := initRepo(t)
	m := New(dir)
	if m == nil {
		t.Fatal("expected manager for git repo")
	}

	// Untracked file present at snapshot time.
	if err := os.WriteFile(filepath.Join(dir, "gone.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Snapshot pre-turn state.
	e1, err := m.Capture("sess1", "turn 1: edit a")
	if err != nil {
		t.Fatal(err)
	}

	// Simulate agent changes: modify, create, delete.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	if err := m.Restore(e1.Ref); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(raw) != "v1\n" {
		t.Fatalf("a.txt not restored: %q", raw)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("new.txt must be removed on restore")
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal("gone.txt must be recreated on restore")
	}

	// HEAD and real index untouched: a.txt matches HEAD again; only the
	// restored untracked file remains in status.
	status, err := git(dir, nil, "status", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	if status != "?? gone.txt\n" {
		t.Fatalf("unexpected status after restore: %q", status)
	}

	list, err := m.List("sess1")
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 checkpoint, got %d (%v)", len(list), err)
	}
	if err := m.Drop(list[0].Ref); err != nil {
		t.Fatal(err)
	}
	list, _ = m.List("sess1")
	if len(list) != 0 {
		t.Fatalf("drop failed: %d", len(list))
	}
}

func TestNewNonGit(t *testing.T) {
	if New(t.TempDir()) != nil {
		t.Fatal("non-git dir must return nil manager")
	}
}

func TestRestorePreservesIgnoredFiles(t *testing.T) {
	dir := initRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(dir)
	e, err := m.Capture("s", "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "ignored"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "ignored", "keep.txt")
	if err := os.WriteFile(p, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.Restore(e.Ref); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("ignored files must survive restore")
	}
}