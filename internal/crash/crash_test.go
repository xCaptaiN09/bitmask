package crash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCaptureWritesReport(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)

	var path string
	func() {
		defer func() {
			if r := recover(); r != nil {
				path = Capture(r, "session=test provider=gemini")
			}
		}()
		panic("boom")
	}()

	if path == "" {
		t.Fatal("Capture must return a report path")
	}
	if !strings.HasPrefix(path, filepath.Join(dir, "bitmask", "crashes")) {
		t.Fatalf("report must live under XDG state crashes dir, got %s", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{"boom", "session=test provider=gemini", "goroutine", "reason:"} {
		if !strings.Contains(s, want) {
			t.Fatalf("report missing %q:\n%s", want, s)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("report must be 0600, got %o", info.Mode().Perm())
	}
}

func TestGoRecoversPanic(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)

	done := make(chan struct{})
	Go("test goroutine", func() {
		defer close(done)
		panic("goroutine boom")
	})
	<-done

	// The process must still be alive (no fatal panic). Capture runs after fn's
	// defers, so poll briefly for the report.
	crashDir := filepath.Join(dir, "bitmask", "crashes")
	for i := 0; i < 200; i++ {
		entries, _ := os.ReadDir(crashDir)
		if len(entries) > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("Go must write a crash report instead of killing the process")
}