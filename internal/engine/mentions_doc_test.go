package engine

import (
	"archive/zip"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

func TestExpandMentionsPDF(t *testing.T) {
	dir := t.TempDir()
	pdf := filepath.Join(dir, "spec.pdf")
	raw := []byte("%PDF-1.4 fake")
	if err := os.WriteFile(pdf, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	blocks := expandMentions("read @spec.pdf", dir)
	if len(blocks) != 2 {
		t.Fatalf("expected text + document blocks, got %d", len(blocks))
	}
	b := blocks[1]
	if b.Type != session.BlockDocument || b.MediaType != "application/pdf" || b.Name != "spec.pdf" {
		t.Fatalf("pdf must become a document block: %+v", b)
	}
	if b.ImageData != base64.StdEncoding.EncodeToString(raw) {
		t.Fatalf("pdf data must be verbatim base64")
	}
}

func TestExpandMentionsDocx(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.docx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(`<w:document><w:body><w:p><w:r><w:t>Hello</w:t></w:r></w:p><w:p><w:r><w:t>World &amp; more</w:t></w:r></w:p></w:body></w:document>`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	blocks := expandMentions("see @notes.docx", dir)
	if len(blocks) != 2 || blocks[1].Type != session.BlockText {
		t.Fatalf("docx must extract to text: %+v", blocks)
	}
	if !strings.Contains(blocks[1].Text, "Hello\nWorld & more") {
		t.Fatalf("docx text wrong: %q", blocks[1].Text)
	}
}
