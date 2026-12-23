package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// View renders the declarative Bubble Tea v2 screen.
func (m Model) View() tea.View {
	rule := m.styles.rule.Render(strings.Repeat("─", max(m.width, 1)))
	parts := []string{
		m.renderStatusBar(),
		rule,
	}

	if m.resumeOpen {
		parts = append(parts, m.renderResumePicker())
	} else {
		parts = append(parts, m.viewport.View())
	}

	if bar := m.renderPromptBar(); bar != "" {
		parts = append(parts, bar)
	} else if hint := m.renderSlashHintBar(); hint != "" {
		parts = append(parts, hint)
	}
	parts = append(parts, rule, m.input.View())

	v := tea.NewView(strings.Join(parts, "\n"))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "bitmask"
	return v
}

func (m Model) renderStatusBar() string {
	s := m.snap
	cache := s.CacheState
	if cache == "" {
		cache = "COLD"
	}
	if cache == "WARM" && s.CacheTTLRemainSec > 0 {
		cache = fmt.Sprintf("WARM %dm%02ds", s.CacheTTLRemainSec/60, s.CacheTTLRemainSec%60)
	}

	avail := max(m.width-2, 20)
	left := m.styles.barStrong.Render("bm") +
		m.styles.barMuted.Render(fmt.Sprintf(" · %s · %s · %s · %s", shortID(s.SessionID), s.Mode, s.Model, s.Effort))
	right := m.styles.barMuted.Render(fmt.Sprintf("CACHE %s %.0f%% · CTX %s/%s · $%.4f",
		cache, s.CacheHitRatio*100, fmtTokens(s.LastPromptTokens), fmtTokens(s.ContextWindow), s.CostUSD))

	if m.statusNote != "" {
		right = m.styles.barStrong.Render(m.statusNote) + m.styles.barMuted.Render(" · ") + right
	} else if m.snap.TurnActive {
		label := "working"
		if m.activeTool != "" {
			label = m.activeTool
		}
		right = m.styles.barStrong.Render(spinnerFrames[m.spinIdx]+" "+label) + m.styles.barMuted.Render(" · ") + right
	}

	// Compact progressively on narrow terminals so CACHE, CTX, and $cost never clip.
	if lipgloss.Width(left)+1+lipgloss.Width(right) > avail {
		left = m.styles.barStrong.Render("bm") +
			m.styles.barMuted.Render(fmt.Sprintf(" · %s · %s · %s", shortID(s.SessionID), s.Mode, s.Effort))
		right = m.styles.barMuted.Render(fmt.Sprintf("%s %.0f%% · %s/%s · $%.4f",
			cache, s.CacheHitRatio*100, fmtTokens(s.LastPromptTokens), fmtTokens(s.ContextWindow), s.CostUSD))
		if m.statusNote != "" {
			right = m.styles.barStrong.Render(m.statusNote) + m.styles.barMuted.Render(" · ") + right
		} else if m.snap.TurnActive {
			right = m.styles.barStrong.Render(spinnerFrames[m.spinIdx]) + m.styles.barMuted.Render(" ") + right
		}
	}
	if lipgloss.Width(left)+1+lipgloss.Width(right) > avail {
		left = m.styles.barStrong.Render("bm") + m.styles.barMuted.Render(" · "+shortID(s.SessionID))
	}

	gap := avail - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	line := left + m.styles.barMuted.Render(strings.Repeat(" ", gap)) + right
	return m.styles.bar.Width(m.width).MaxHeight(1).Render(line)
}

func (m Model) renderPromptBar() string {
	if m.pendingApproval != nil {
		cmd := strings.ReplaceAll(m.pendingApproval.Command, "\n", " ")
		text := fmt.Sprintf("approve bash: %s   [y] once  [a] allow & cache  [n] deny", cmd)
		return m.styles.promptBar.Width(m.width).MaxHeight(1).Render(text)
	}
	if m.pendingConfirm != nil {
		opts := "[y] confirm  [n] cancel"
		if m.pendingConfirm.kind == confirmModel {
			opts = "[y] confirm  [h] handoff  [n] cancel"
		}
		text := fmt.Sprintf("%s   %s", m.pendingConfirm.warning, opts)
		return m.styles.promptBar.Width(m.width).MaxHeight(1).Render(text)
	}
	return ""
}

func (m Model) renderSlashHintBar() string {
	matches := matchingSlash(m.input.Value())
	if len(matches) == 0 {
		return ""
	}
	items := make([]string, 0, len(matches))
	for _, sc := range matches {
		if sc.hint != "" {
			items = append(items, sc.name+" "+sc.hint)
		} else {
			items = append(items, sc.name)
		}
		if len(items) >= 5 {
			break
		}
	}
	return m.styles.hintBar.Width(m.width).MaxHeight(1).Render("tab: " + strings.Join(items, "  ·  "))
}

func (m Model) renderResumePicker() string {
	h := m.viewport.Height()
	lines := make([]string, 0, h)
	lines = append(lines, m.styles.userLabel.Render("Resume session  (↑/↓ or j/k, enter select, esc cancel)"))
	lines = append(lines, "")
	for i, item := range m.resumeItems {
		title := item.Title
		if title == "" {
			title = "(empty)"
		}
		row := fmt.Sprintf("%s  %-8s  %-18s  %dt  $%.4f  %s",
			shortID(item.SessionID), item.Mode, item.Model, item.Turns, item.CostUSD, title)
		if i == m.resumeIdx {
			lines = append(lines, m.styles.pickerActive.Width(m.width).Render("› "+row))
		} else {
			lines = append(lines, m.styles.pickerItem.Width(m.width).Render("  "+row))
		}
		if len(lines) >= h {
			break
		}
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return strings.Join(lines[:h], "\n")
}

func (m Model) renderTranscript() string {
	if len(m.entries) == 0 && m.streamBuf.Len() == 0 && m.thinkingChars == 0 {
		return m.renderWelcome()
	}
	var out []string
	wrapW := max(m.width-2, 20)
	for _, e := range m.entries {
		switch e.kind {
		case entryUser:
			out = append(out, m.styles.userLabel.Render("you › ")+m.styles.assistant.Width(max(wrapW-6, 10)).Render(e.text))
		case entryAssistant:
			out = append(out, m.renderMarkdown(e.text))
		case entryTool:
			out = append(out, m.styles.toolLine.Render(e.text))
		case entryToolError:
			out = append(out, m.styles.toolErr.Width(wrapW).Render(e.text))
		case entryDiff:
			out = append(out, m.renderDiff(e.text))
		case entryNote:
			out = append(out, m.styles.systemNote.Width(wrapW).Render(e.text))
		}
	}
	if m.thinkingChars > 0 {
		out = append(out, m.styles.thinking.Render(fmt.Sprintf("%s thinking… (%d chars)", spinnerFrames[m.spinIdx], m.thinkingChars)))
	}
	if m.streamBuf.Len() > 0 {
		out = append(out, m.renderMarkdown(m.streamBuf.String()))
	}
	return strings.Join(out, "\n\n")
}

func (m Model) renderWelcome() string {
	s := m.snap
	wrapW := max(m.width-2, 20)
	lines := []string{
		m.styles.mdHeading.Render("bitmask"),
		m.styles.systemNote.Width(wrapW).Render(fmt.Sprintf("session %s  ·  %s  ·  %s  ·  effort %s", shortID(s.SessionID), s.Mode, s.Model, s.Effort)),
	}
	if s.RepoPath != "" {
		lines = append(lines, m.styles.systemNote.Width(wrapW).Render("repo "+s.RepoPath))
	}
	lines = append(lines,
		"",
		m.styles.systemNote.Width(wrapW).Render("enter send  ·  shift+enter newline  ·  tab complete  ·  up/down history  ·  ctrl+c cancel/quit  ·  /help"),
	)
	return strings.Join(lines, "\n")
}

func (m Model) renderDiff(diff string) string {
	lines := strings.Split(diff, "\n")
	styled := make([]string, 0, len(lines))
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "---"), strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "@@"):
			styled = append(styled, m.styles.diffHeader.Render(line))
		case strings.HasPrefix(line, "+"):
			styled = append(styled, m.styles.diffAdd.Render(line))
		case strings.HasPrefix(line, "-"):
			styled = append(styled, m.styles.diffDel.Render(line))
		default:
			styled = append(styled, m.styles.diffCtx.Render(line))
		}
	}
	return strings.Join(styled, "\n")
}

func shortID(id string) string {
	if id == "" {
		return "--------"
	}
	if len(id) > 12 {
		return id[len(id)-8:]
	}
	return id
}

func fmtTokens(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fK", float64(n)/1000.0)
	}
	return fmt.Sprintf("%d", n)
}
