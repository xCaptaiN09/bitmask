package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

func TestExpandMentionsFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blocks := expandMentions("look at @a.go please", dir)
	if len(blocks) != 2 {
		t.Fatalf("expected 2 blocks, got %d", len(blocks))
	}
	if blocks[0].Text != "look at @a.go please" {
		t.Fatalf("user text must stay verbatim: %q", blocks[0].Text)
	}
	if !strings.Contains(blocks[1].Text, "package a") || !strings.Contains(blocks[1].Text, "a.go") {
		t.Fatalf("bad attachment: %q", blocks[1].Text)
	}
}

func TestExpandMentionsQuotedAndMissing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "with space.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	blocks := expandMentions(`check @"with space.txt" and @nope.txt`, dir)
	if len(blocks) != 3 {
		t.Fatalf("expected 3 blocks, got %d", len(blocks))
	}
	if !strings.Contains(blocks[1].Text, "hi") {
		t.Fatalf("quoted mention failed: %q", blocks[1].Text)
	}
	if !strings.Contains(blocks[2].Text, "not found") {
		t.Fatalf("missing mention must be noted: %q", blocks[2].Text)
	}
}

func TestExpandMentionsImage(t *testing.T) {
	dir := t.TempDir()
	// 1x1 PNG.
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 1}
	if err := os.WriteFile(filepath.Join(dir, "x.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	blocks := expandMentions("see @x.png", dir)
	if len(blocks) != 2 || blocks[1].Type != session.BlockImage {
		t.Fatalf("expected image block, got %+v", blocks)
	}
	if blocks[1].MediaType != "image/png" || blocks[1].ImageData == "" {
		t.Fatalf("bad image block: %+v", blocks[1])
	}
}

func TestExpandMentionsDedupAndPunctuation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	blocks := expandMentions("@f.txt, again @f.txt.", dir)
	if len(blocks) != 2 {
		t.Fatalf("duplicate mention must attach once, got %d blocks", len(blocks))
	}
}

func TestExpandMentionsLargeFileTruncates(t *testing.T) {
	dir := t.TempDir()
	var sb strings.Builder
	for i := 0; i < 4000; i++ {
		sb.WriteString("line of text that is fairly long to push past the cap\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	blocks := expandMentions("@big.txt", dir)
	if len(blocks) != 2 || !strings.Contains(blocks[1].Text, "omitted") {
		t.Fatalf("large file must truncate: %d blocks", len(blocks))
	}
}

func TestExpandMentionsNoTokens(t *testing.T) {
	blocks := expandMentions("plain text, email a@b.com stays untouched", t.TempDir())
	if len(blocks) != 1 {
		t.Fatalf("email must not be treated as mention, got %d blocks", len(blocks))
	}
}