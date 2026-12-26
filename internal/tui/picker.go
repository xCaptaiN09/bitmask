package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

type pickerKind int

const (
	pickerModels pickerKind = iota
	pickerEffort
	pickerProviders
	pickerResume
	pickerPermissions
	pickerThinking
	pickerMode
	pickerSandbox
	pickerLogin
)

// pickerRow is one selectable line in a bottom picker panel.
type pickerRow struct {
	value  string
	label  string
	detail string
	tag    string // "●" current · "★" recommended
	locked bool
}

// pickerState is a scrollable, keyboard-driven selection panel rendered above
// the input. All option-based commands (/model, /effort, /provider, …) use it.
type pickerState struct {
	kind    pickerKind
	title   string
	rows    []pickerRow
	idx     int
	top     int
	loading bool
	note    string
}

func (p *pickerState) move(delta, maxRows int) {
	if len(p.rows) == 0 {
		return
	}
	p.idx = clampInt(p.idx+delta, 0, len(p.rows)-1)
	p.clampWindow(maxRows)
}

func (p *pickerState) clampWindow(maxRows int) {
	if maxRows < 1 {
		maxRows = 1
	}
	if p.idx < p.top {
		p.top = p.idx
	}
	if p.idx >= p.top+maxRows {
		p.top = p.idx - maxRows + 1
	}
	if p.top > len(p.rows)-maxRows {
		p.top = max(0, len(p.rows)-maxRows)
	}
	if p.top < 0 {
		p.top = 0
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// pickerMaxRows bounds the visible window so the transcript stays on screen.
func (m Model) pickerMaxRows() int {
	return clampInt(m.height/3, 4, 10)
}

// pickerHeight is the exact rendered line count (title + hint + window + arrows).
func (m Model) pickerHeight(p *pickerState) int {
	if p == nil {
		return 0
	}
	if p.loading {
		return 2
	}
	maxRows := m.pickerMaxRows()
	p.clampWindow(maxRows)
	visible := min(len(p.rows), maxRows)
	h := 2 + visible
	if p.top > 0 {
		h++
	}
	if p.top+visible < len(p.rows) {
		h++
	}
	return h
}

// handlePickerKey drives every option picker: arrows/j/k, left/right paging,
// home/end, enter selects, esc backs out. No typing required.
func (m Model) handlePickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := m.picker
	maxRows := m.pickerMaxRows()
	switch msg.String() {
	case "esc":
		m.picker = nil
		m.resizeLayout()
		return m, nil
	case "ctrl+c":
		m.picker = nil
		if m.snap.TurnActive {
			m.statusNote = "cancelling…"
			return m, m.cancelTurnCmd()
		}
		return m, m.shutdownCmd()
	case "up", "k":
		p.move(-1, maxRows)
		return m, nil
	case "down", "j":
		p.move(1, maxRows)
		return m, nil
	case "left", "pgup":
		p.move(-maxRows, maxRows)
		return m, nil
	case "right", "pgdown":
		p.move(maxRows, maxRows)
		return m, nil
	case "home", "g":
		p.idx = 0
		p.clampWindow(maxRows)
		return m, nil
	case "end", "G":
		p.idx = max(0, len(p.rows)-1)
		p.clampWindow(maxRows)
		return m, nil
	case "enter":
		if p.loading || len(p.rows) == 0 {
			return m, nil
		}
		row := p.rows[p.idx]
		kind := p.kind
		m.picker = nil
		m.resizeLayout()
		return m.selectPickerRow(kind, row)
	default:
		return m, nil
	}
}

func (m Model) selectPickerRow(kind pickerKind, row pickerRow) (tea.Model, tea.Cmd) {
	if row.locked {
		note := "locked: " + row.label
		if row.detail != "" {
			note += " — " + row.detail
		}
		m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: note})
		m.refreshViewport(true)
		return m, nil
	}
	switch kind {
	case pickerModels:
		return m, m.setModelCmd(row.value, false)
	case pickerEffort:
		return m, m.setEffortCmd(row.value, false)
	case pickerProviders:
		return m, m.switchProviderCmd(row.value)
	case pickerResume:
		return m, m.resumeCmd(row.value)
	case pickerPermissions:
		return m, m.setPermissionsCmd(row.value)
	case pickerThinking:
		m.showThinking = row.value == "on"
		state := "hidden"
		if m.showThinking {
			state = "shown"
		}
		m.entries = append(m.entries, transcriptEntry{kind: entryNote, text: "thinking output " + state})
		m.refreshViewport(true)
		return m, m.persistThinkingCmd(m.showThinking)
	case pickerMode:
		return m, m.setModeCmd(session.Mode(row.value))
	case pickerSandbox:
		return m, m.sandboxCmd(row.value)
	case pickerLogin:
		return m, m.loginCmd(row.value)
	}
	return m, nil
}

// renderPicker draws the panel: title, key hints, scroll arrows, visible window.
func (m Model) renderPicker(p *pickerState) string {
	if p == nil {
		return ""
	}
	title := m.styles.cardTitle.Render(p.title)
	if p.note != "" {
		title += "  " + m.styles.systemNote.Render(p.note)
	}
	hint := "↑/↓ select · ←/→ page · enter choose · esc back"
	lines := []string{
		title,
		m.styles.hintBar.Render(hint),
	}
	if p.loading {
		lines = append(lines, m.styles.systemNote.Render("  loading…"))
		return strings.Join(lines, "\n")
	}
	maxRows := m.pickerMaxRows()
	p.clampWindow(maxRows)
	end := min(p.top+maxRows, len(p.rows))
	if p.top > 0 {
		lines = append(lines, m.styles.hintBar.Render(fmt.Sprintf("  ↑ %d more", p.top)))
	}
	for i := p.top; i < end; i++ {
		lines = append(lines, m.renderPickerRow(p.rows[i], i == p.idx))
	}
	if end < len(p.rows) {
		lines = append(lines, m.styles.hintBar.Render(fmt.Sprintf("  ↓ %d more", len(p.rows)-end)))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderPickerRow(row pickerRow, active bool) string {
	marker := "  "
	if row.tag != "" {
		marker = row.tag + " "
	}
	label := row.label
	if row.detail != "" {
		label += "  " + m.styles.systemNote.Render(row.detail)
	}
	if active {
		return m.styles.pickerActive.Width(m.width).Render("› " + marker + label)
	}
	if row.locked {
		return m.styles.pickerLocked.Width(m.width).Render("  " + marker + label)
	}
	return m.styles.pickerItem.Width(m.width).Render("  " + marker + label)
}
