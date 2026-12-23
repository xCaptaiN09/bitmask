package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func pasteModel(fc *fakeClient) Model {
	return New(Config{
		Client: fc,
		InitialSnap: protocol.SessionSnapshot{
			SessionID: "20261223T080000Z-paste001",
			Mode:      session.ModeGuided, Model: "gpt-6-astra", Effort: "medium",
		},
	})
}

func TestPasteLargeTextCollapsesAndExpandsOnSubmit(t *testing.T) {
	fc := &fakeClient{}
	m := pasteModel(fc)
	paste := strings.TrimRight(strings.Repeat("fmt.Println(i)\n", 50), "\n")
	next, _ := m.Update(tea.PasteMsg{Content: paste + "\n"})
	m = next.(Model)
	if !strings.Contains(m.input.Value(), "[pasted 50 lines]") {
		t.Fatalf("large paste must collapse to a token, got %q", m.input.Value())
	}
	if strings.Contains(m.input.Value(), "fmt.Println") {
		t.Fatalf("large paste leaked raw text into input")
	}
	m.input.InsertString("fix this")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if len(fc.submitted) != 1 {
		t.Fatalf("expected one submit, got %d", len(fc.submitted))
	}
	if !strings.Contains(fc.submitted[0], "fmt.Println(i)") || !strings.Contains(fc.submitted[0], "fix this") {
		t.Fatalf("submit must expand the paste token: %q", fc.submitted[0])
	}
	if strings.Contains(fc.submitted[0], "[pasted") {
		t.Fatalf("token must not reach the wire: %q", fc.submitted[0])
	}
	if len(m.attachments) != 0 {
		t.Fatalf("attachments must clear after submit")
	}
}

func TestDropFilePathsStageTokensAndExpand(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "shot.png")
	pdf := filepath.Join(dir, "spec.pdf")
	if err := os.WriteFile(img, []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdf, []byte("%PDF-1.4"), 0o600); err != nil {
		t.Fatal(err)
	}
	fc := &fakeClient{}
	m := pasteModel(fc)
	next, _ := m.Update(tea.PasteMsg{Content: img + " " + pdf})
	m = next.(Model)
	if !strings.Contains(m.input.Value(), "[image1]") || !strings.Contains(m.input.Value(), "[pdf1]") {
		t.Fatalf("dropped files must stage kind tokens, got %q", m.input.Value())
	}
	m.input.InsertString("review these")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)
	if len(fc.submitted) != 1 || !strings.Contains(fc.submitted[0], "@\""+img+"\"") || !strings.Contains(fc.submitted[0], "@\""+pdf+"\"") {
		t.Fatalf("submit must expand file tokens to mentions: %q", fc.submitted)
	}
}

func TestSmallPasteInsertsRaw(t *testing.T) {
	fc := &fakeClient{}
	m := pasteModel(fc)
	next, _ := m.Update(tea.PasteMsg{Content: "hello world"})
	m = next.(Model)
	if m.input.Value() != "hello world" || len(m.attachments) != 0 {
		t.Fatalf("small paste must insert raw text, got %q", m.input.Value())
	}
}

func TestDetachDropsStagedAttachments(t *testing.T) {
	fc := &fakeClient{}
	m := pasteModel(fc)
	next, _ := m.Update(tea.PasteMsg{Content: strings.Repeat("x\n", 10)})
	m = next.(Model)
	if len(m.attachments) != 1 {
		t.Fatalf("expected staged paste")
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // submits "/detach"? no: input holds token text
	m = next.(Model)
	// stage again, then /detach via slash command
	next, _ = m.Update(tea.PasteMsg{Content: strings.Repeat("y\n", 10)})
	m = next.(Model)
	m.input.SetValue("/detach")
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	if len(m.attachments) != 0 {
		t.Fatalf("/detach must drop staged attachments")
	}
}

func TestCopyLastReplyUsesOSC52(t *testing.T) {
	fc := &fakeClient{}
	m := pasteModel(fc)
	m.entries = append(m.entries, transcriptEntry{kind: entryAssistant, text: "the answer"})
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl | tea.ModShift})
	m = next.(Model)
	if cmd == nil {
		t.Fatalf("ctrl+shift+c must produce a clipboard command")
	}
	if !strings.Contains(m.statusNote, "copied") {
		t.Fatalf("expected copy note, got %q", m.statusNote)
	}
}

func TestSplitPathTokensQuotedAndEscaped(t *testing.T) {
	got := splitPathTokens(`"/tmp/a b.png" /tmp/c\ d.pdf`)
	if len(got) != 2 || got[0] != "/tmp/a b.png" || got[1] != "/tmp/c d.pdf" {
		t.Fatalf("path token split wrong: %q", got)
	}
}
