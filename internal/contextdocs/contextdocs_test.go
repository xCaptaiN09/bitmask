package contextdocs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPriorityAndCap(t *testing.T) {
	repo := t.TempDir()
	global := t.TempDir()
	if err := os.WriteFile(filepath.Join(global, "AGENTS.md"), []byte("global rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("repo rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "CLAUDE.md"), []byte("should be ignored"), 0o644); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(repo, "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "BITMASK.md"), []byte("nested rules"), 0o644); err != nil {
		t.Fatal(err)
	}

	docs := Load(repo, global, nested)
	if len(docs) != 3 {
		t.Fatalf("expected 3 docs, got %d", len(docs))
	}
	if docs[0].Content != "global rules" || docs[1].Content != "repo rules" || docs[2].Content != "nested rules" {
		t.Fatalf("unexpected order: %+v", docs)
	}
	text := SystemText(docs)
	if !strings.Contains(text, "repo rules") || strings.Contains(text, "should be ignored") {
		t.Fatalf("bad system text: %s", text)
	}

	// cwd outside repo is ignored.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "AGENTS.md"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	docs = Load(repo, "", outside)
	if len(docs) != 1 {
		t.Fatalf("outside cwd must be ignored, got %d docs", len(docs))
	}
}

func TestLoadTruncates(t *testing.T) {
	repo := t.TempDir()
	big := strings.Repeat("x", MaxTotalBytes+100)
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	docs := Load(repo, "", repo)
	if len(docs) != 1 {
		t.Fatalf("expected 1 doc")
	}
	if len(docs[0].Content) > MaxTotalBytes+64 {
		t.Fatalf("doc not truncated: %d bytes", len(docs[0].Content))
	}
	if !strings.Contains(docs[0].Content, "[instructions truncated") {
		t.Fatal("missing truncation marker")
	}
}

func TestSystemTextEmpty(t *testing.T) {
	if SystemText(nil) != "" {
		t.Fatal("empty docs must produce empty system text")
	}
}

func TestInitTemplateDetectsGo(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tpl := InitTemplate(repo)
	if !strings.Contains(tpl, "go test") || !strings.Contains(tpl, "Go module") {
		t.Fatalf("template missing go detection: %s", tpl)
	}
}