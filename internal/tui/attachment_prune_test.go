package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestBackspaceUnstagesAttachments reproduces the reported bug: deleting the
// [image1]/[pasted N lines] tokens from the prompt must prevent that content
// from being sent. Submit prunes against the actual prompt text.
func TestBackspaceUnstagesAttachments(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(img, []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fc := &fakeClient{}
	m := pasteModel(fc)

	// Stage an image and a large paste.
	next, _ := m.Update(tea.PasteMsg{Content: img})
	m = next.(Model)
	next, _ = m.Update(tea.PasteMsg{Content: strings.Repeat("secret line\n", 10)})
	m = next.(Model)
	if len(m.attachments) != 2 {
		t.Fatalf("expected 2 staged attachments, got %d", len(m.attachments))
	}

	// User backspaces both tokens away, leaving only "hi".
	m.input.SetValue("hi")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)

	if len(fc.submitted) != 1 {
		t.Fatalf("expected one submit, got %d", len(fc.submitted))
	}
	got := fc.submitted[0]
	if got != "hi" {
		t.Fatalf("deleted attachments must not be sent, got %q", got)
	}
	if strings.Contains(got, "@\"") || strings.Contains(got, "secret line") {
		t.Fatalf("image/paste leaked into wire: %q", got)
	}
	for _, e := range m.entries {
		if e.kind == entryNote && strings.HasPrefix(e.text, "attached:") {
			t.Fatalf("no attachment note should appear when nothing was attached: %q", e.text)
		}
	}
}

// TestBackspaceLivePrunesHint verifies the staged hint disappears as soon as
// the token is edited out, not only on submit. The input-change handler calls
// pruneAttachments; here we exercise that mechanism after the value changes.
func TestBackspaceLivePrunesHint(t *testing.T) {
	fc := &fakeClient{}
	m := pasteModel(fc)
	next, _ := m.Update(tea.PasteMsg{Content: strings.Repeat("x\n", 10)})
	m = next.(Model)
	if len(m.attachments) != 1 {
		t.Fatalf("expected staged paste")
	}
	// User edits the token away.
	m.input.SetValue("hello")
	if dropped := m.pruneAttachments(); len(dropped) != 1 {
		t.Fatalf("pruning must drop the attachment once its token is gone, dropped %v", dropped)
	}
	if len(m.attachments) != 0 {
		t.Fatalf("attachments must be empty after pruning, got %d", len(m.attachments))
	}
	// A present token is kept.
	next, _ = m.Update(tea.PasteMsg{Content: strings.Repeat("y\n", 10)})
	m = next.(Model)
	m.input.SetValue("keep " + m.attachments[0].token)
	if dropped := m.pruneAttachments(); len(dropped) != 0 {
		t.Fatalf("present token must be kept, dropped %v", dropped)
	}
}

// TestPartialAttachmentKeepsOnlyPresentToken ensures mixed prompts send only
// the attachments whose tokens survive.
func TestPartialAttachmentKeepsOnlyPresentToken(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.png")
	b := filepath.Join(dir, "b.png")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fc := &fakeClient{}
	m := pasteModel(fc)
	next, _ := m.Update(tea.PasteMsg{Content: a + " " + b})
	m = next.(Model)
	// Keep only the first token.
	m.input.SetValue("look at [image1]")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_ = runCmd(next.(Model), cmd)
	got := fc.submitted[0]
	if !strings.Contains(got, "@\""+a+"\"") {
		t.Fatalf("present token must expand: %q", got)
	}
	if strings.Contains(got, "@\""+b+"\"") {
		t.Fatalf("deleted token must not expand: %q", got)
	}
}

// TestDuplicatePasteTokensAreUnique prevents two same-size pastes aliasing.
func TestDuplicatePasteTokensAreUnique(t *testing.T) {
	fc := &fakeClient{}
	m := pasteModel(fc)
	next, _ := m.Update(tea.PasteMsg{Content: strings.Repeat("a\n", 10)})
	m = next.(Model)
	next, _ = m.Update(tea.PasteMsg{Content: strings.Repeat("b\n", 10)})
	m = next.(Model)
	if m.attachments[0].token == m.attachments[1].token {
		t.Fatalf("duplicate paste tokens must be unique: %q", m.attachments[0].token)
	}
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_ = runCmd(next.(Model), cmd)
	got := fc.submitted[0]
	if !strings.Contains(got, "a\na") || !strings.Contains(got, "b\nb") {
		t.Fatalf("both pastes must expand independently: %q", got)
	}
}