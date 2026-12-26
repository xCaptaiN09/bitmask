package tui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// stagedAttachment is a file or pasted text represented by a short token in
// the input ([image1], [pdf1], [pasted 40 lines]). The token is expanded to
// the real content only when the prompt is submitted.
type stagedAttachment struct {
	token string
	kind  string // image | pdf | file | paste
	path  string
	text  string
	label string
}

type clipboardImageMsg struct {
	path string
	err  error
}

type clipboardTextMsg struct {
	text string
	err  error
}

var pasteImageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
}

// stageFile registers a dropped/attached file and returns its input token.
func (m *Model) stageFile(path string) string {
	kind := "file"
	switch {
	case pasteImageExts[strings.ToLower(filepath.Ext(path))]:
		kind = "image"
	case strings.ToLower(filepath.Ext(path)) == ".pdf":
		kind = "pdf"
	}
	n := 1
	for _, a := range m.attachments {
		if a.kind == kind {
			n++
		}
	}
	token := fmt.Sprintf("[%s%d]", kind, n)
	m.attachments = append(m.attachments, stagedAttachment{
		token: token, kind: kind, path: path, label: filepath.Base(path),
	})
	return token
}

// stagePaste collapses a large paste into a token; the full text travels with
// the prompt on submit. Tokens are kept unique so two pastes of the same size
// never alias each other.
func (m *Model) stagePaste(text string) string {
	lines := strings.Count(text, "\n") + 1
	base := fmt.Sprintf("[pasted %d lines]", lines)
	if lines == 1 {
		base = fmt.Sprintf("[pasted %d chars]", len([]rune(text)))
	}
	token := base
	for n := 2; m.hasToken(token); n++ {
		token = strings.TrimSuffix(base, "]") + fmt.Sprintf(" #%d]", n)
	}
	m.attachments = append(m.attachments, stagedAttachment{
		token: token, kind: "paste", text: text, label: token,
	})
	return token
}

func (m Model) hasToken(token string) bool {
	for _, a := range m.attachments {
		if a.token == token {
			return true
		}
	}
	return false
}

// pruneAttachments drops any staged attachment whose token no longer appears
// in the input (e.g. the user backspaced it away). Returns the dropped tokens
// so the caller can surface a note. This keeps backspace == unstage.
func (m *Model) pruneAttachments() []string {
	return m.pruneAgainst(m.input.Value())
}

// pruneAgainst drops staged attachments whose token is absent from val.
func (m *Model) pruneAgainst(val string) []string {
	kept := m.attachments[:0]
	var dropped []string
	for _, a := range m.attachments {
		if strings.Contains(val, a.token) {
			kept = append(kept, a)
		} else {
			dropped = append(dropped, a.token)
		}
	}
	m.attachments = kept
	return dropped
}

// expandAttachments swaps tokens for wire content: files become @path mentions
// the engine expands, pastes become their full text.
func (m Model) expandAttachments(raw string) string {
	for _, a := range m.attachments {
		repl := a.text
		if a.kind != "paste" {
			repl = "@\"" + a.path + "\""
		}
		raw = strings.ReplaceAll(raw, a.token, repl)
	}
	return raw
}

func (m Model) attachmentNote() string {
	parts := make([]string, 0, len(m.attachments))
	for _, a := range m.attachments {
		if a.kind == "paste" {
			parts = append(parts, a.label)
		} else {
			parts = append(parts, strings.Trim(a.token, "[]")+"="+a.label)
		}
	}
	return "attached: " + strings.Join(parts, " · ")
}

// handlePaste routes bracketed paste and drag-and-drop: file paths become
// staged attachments, large text collapses to a token, small text inserts raw.
func (m *Model) handlePaste(s string) {
	s = strings.TrimRight(s, "\r\n")
	if paths, ok := droppedPaths(s); ok {
		tokens := make([]string, 0, len(paths))
		for _, p := range paths {
			tokens = append(tokens, m.stageFile(p))
		}
		m.input.InsertString(strings.Join(tokens, " ") + " ")
		m.statusNote = "staged " + strings.Join(tokens, " ")
		return
	}
	if strings.Count(s, "\n")+1 >= 5 || len([]rune(s)) >= 400 {
		tok := m.stagePaste(s)
		m.input.InsertString(tok + " ")
		m.statusNote = "paste collapsed — full text sends with the prompt"
		return
	}
	m.input.InsertString(s)
}

// droppedPaths parses terminal drag-and-drop / path pastes: one or more file
// paths, optionally quoted, file:// URLs, or ~-relative. ok only when every
// token resolves to an existing regular file.
func droppedPaths(s string) ([]string, bool) {
	tokens := splitPathTokens(strings.TrimSpace(s))
	if len(tokens) == 0 || len(tokens) > 20 {
		return nil, false
	}
	paths := make([]string, 0, len(tokens))
	for _, t := range tokens {
		t = strings.TrimPrefix(t, "file://")
		if strings.HasPrefix(t, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				t = filepath.Join(home, t[2:])
			}
		}
		info, err := os.Stat(t)
		if err != nil || info.IsDir() {
			return nil, false
		}
		paths = append(paths, t)
	}
	return paths, true
}

// splitPathTokens splits on whitespace/newlines honoring double quotes and
// backslash escapes (kitty drops paths with spaces escaped).
func splitPathTokens(s string) []string {
	var out []string
	var b strings.Builder
	inQuote := false
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && i+1 < len(rs):
			i++
			b.WriteRune(rs[i])
		case r == '"':
			inQuote = !inQuote
		case (r == ' ' || r == '\t' || r == '\n' || r == '\r') && !inQuote:
			flush()
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return out
}

// clipboardImageCmd reads an image from the system clipboard (Wayland
// wl-paste, X11 xclip fallback) and spills it outside the repo.
func clipboardImageCmd(sessionID string) tea.Cmd {
	return func() tea.Msg {
		type src struct {
			bin  string
			args []string
			ext  string
		}
		srcs := []src{
			{"wl-paste", []string{"--type", "image/png"}, ".png"},
			{"wl-paste", []string{"--type", "image/jpeg"}, ".jpg"},
			{"xclip", []string{"-selection", "clipboard", "-t", "image/png", "-o"}, ".png"},
		}
		for _, s := range srcs {
			if _, err := exec.LookPath(s.bin); err != nil {
				continue
			}
			out, err := exec.Command(s.bin, s.args...).Output()
			if err != nil || len(out) == 0 {
				continue
			}
			dir := filepath.Join(os.TempDir(), "bitmask-spill", sessionID)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return clipboardImageMsg{err: err}
			}
			path := filepath.Join(dir, fmt.Sprintf("clipboard-%d%s", time.Now().UnixNano(), s.ext))
			if err := os.WriteFile(path, out, 0o600); err != nil {
				return clipboardImageMsg{err: err}
			}
			return clipboardImageMsg{path: path}
		}
		return clipboardImageMsg{err: errors.New("no image in clipboard (ctrl+shift+v pastes text)")}
	}
}

// clipboardTextCmd reads plain text from the system clipboard for terminals
// that deliver ctrl+shift+v as a key instead of a native paste.
func clipboardTextCmd() tea.Cmd {
	return func() tea.Msg {
		if _, err := exec.LookPath("wl-paste"); err == nil {
			if out, err := exec.Command("wl-paste", "--no-newline").Output(); err == nil {
				return clipboardTextMsg{text: string(out)}
			}
		}
		if _, err := exec.LookPath("xclip"); err == nil {
			if out, err := exec.Command("xclip", "-selection", "clipboard", "-o").Output(); err == nil {
				return clipboardTextMsg{text: string(out)}
			}
		}
		return clipboardTextMsg{err: errors.New("clipboard unavailable")}
	}
}

// lastReplyText returns the newest assistant text for clipboard copy.
func (m Model) lastReplyText() string {
	for i := len(m.entries) - 1; i >= 0; i-- {
		if m.entries[i].kind == entryAssistant && strings.TrimSpace(m.entries[i].text) != "" {
			return m.entries[i].text
		}
	}
	return m.streamBuf.String()
}

// copyLastReply pushes the newest assistant reply to the system clipboard via
// OSC52 (kitty and most modern terminals honor it).
func (m Model) copyLastReply() (tea.Model, tea.Cmd) {
	text := m.lastReplyText()
	if strings.TrimSpace(text) == "" {
		m.statusNote = "nothing to copy yet"
		return m, nil
	}
	m.statusNote = "copied last reply to clipboard"
	return m, tea.SetClipboard(text)
}
