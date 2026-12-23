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
		m.renderHeaderLine1(),
		m.renderHeaderLine2(),
		rule,
	}

	if m.resumeOpen {
		parts = append(parts, m.renderResumePicker())
	} else if m.modelOpen {
		parts = append(parts, m.renderModelPicker())
	} else {
		parts = append(parts, m.viewport.View())
	}

	if bar := m.renderPromptBar(); bar != "" {
		parts = append(parts, bar)
	} else if pal := m.renderSlashPalette(); pal != "" {
		parts = append(parts, pal)
	}
	parts = append(parts, rule, m.input.View())

	v := tea.NewView(strings.Join(parts, "\n"))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "bitmask"
	v.BackgroundColor = m.styles.bg
	return v
}

func (m Model) renderHeaderLine1() string {
	s := m.snap
	avail := max(m.width-2, 20)

	brand := m.styles.miniBrand
	modelPill := m.styles.pillModel.Render(s.Model)
	effortPill := m.styles.pillEffort.Render("effort:" + s.Effort)
	modePill := m.styles.pillMode.Render(string(s.Mode))
	sid := m.styles.barMuted.Render(shortID(s.SessionID))

	sp := m.styles.barMuted.Render(" ")
	left := brand + sp + modelPill + sp + effortPill + sp + modePill
	if lipgloss.Width(left)+1+lipgloss.Width(sid) > avail {
		left = brand + sp + modelPill + sp + effortPill
	}
	if lipgloss.Width(left)+1+lipgloss.Width(sid) > avail {
		left = brand + sp + modelPill
	}

	gap := avail - lipgloss.Width(left) - lipgloss.Width(sid)
	if gap < 1 {
		gap = 1
	}
	line := left + m.styles.barMuted.Render(strings.Repeat(" ", gap)) + sid
	return m.styles.bar.Width(m.width).MaxHeight(1).Render(line)
}

func (m Model) renderHeaderLine2() string {
	s := m.snap
	avail := max(m.width-2, 20)

	cacheText := "CACHE COLD 0%"
	cacheStyle := m.styles.pillCold
	if s.CacheState == "WARM" {
		if s.CacheTTLRemainSec > 0 {
			cacheText = fmt.Sprintf("WARM %dm%02ds %.0f%%", s.CacheTTLRemainSec/60, s.CacheTTLRemainSec%60, s.CacheHitRatio*100)
		} else {
			cacheText = fmt.Sprintf("WARM %.0f%%", s.CacheHitRatio*100)
		}
		cacheStyle = m.styles.pillWarm
	}

	dot := m.styles.barMuted.Render(" · ")
	ctxText := fmt.Sprintf("CTX %s/%s", fmtTokens(s.LastPromptTokens), fmtTokens(s.ContextWindow))
	ctxBar := m.renderMiniBar(s.LastPromptTokens, s.ContextWindow, 8)
	cost := m.styles.pillCost.Render(fmt.Sprintf("$%.4f", s.CostUSD))

	left := cacheStyle.Render(cacheText) + dot + m.styles.barMuted.Render(ctxText) + m.styles.barMuted.Render(" ") + ctxBar + dot + cost
	if lipgloss.Width(left) > avail {
		left = cacheStyle.Render(cacheText) + dot + m.styles.barMuted.Render(ctxText) + dot + cost
	}

	right := ""
	if m.statusNote != "" {
		right = m.styles.pillSpin.Render(m.statusNote)
	} else if m.snap.TurnActive {
		label := "working"
		if m.activeTool != "" {
			label = m.activeTool
		}
		right = m.styles.pillSpin.Render(spinnerFrames[m.spinIdx] + " " + label)
	}

	gap := avail - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	line := left + m.styles.barMuted.Render(strings.Repeat(" ", gap)) + right
	return m.styles.bar.Width(m.width).MaxHeight(1).Render(line)
}

func (m Model) renderMiniBar(used, total, width int) string {
	if total <= 0 || width <= 0 {
		return m.styles.ctxEmpty.Render(strings.Repeat("░", width))
	}
	filled := (used * width) / total
	if used > 0 && filled == 0 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	return m.styles.ctxFill.Render(strings.Repeat("█", filled)) +
		m.styles.ctxEmpty.Render(strings.Repeat("░", width-filled))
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

func (m Model) renderSlashPalette() string {
	matches := m.paletteMatches()
	if len(matches) == 0 {
		return ""
	}
	lines := []string{m.styles.hintBar.Render("tab: complete · ↑/↓ select · enter run · esc close")}
	idx := m.slashIdx
	if idx >= len(matches) {
		idx = 0
	}
	for i, sc := range matches {
		if i >= 6 {
			break
		}
		row := sc.name
		if sc.hint != "" {
			row += "  " + sc.hint
		}
		if i == idx {
			lines = append(lines, m.styles.pickerActive.Width(m.width).Render("› "+row))
		} else {
			lines = append(lines, m.styles.hintBar.Width(m.width).Render("  "+m.styles.hintCmd.Render(sc.name)+"  "+sc.hint))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderModelPicker() string {
	h := m.viewport.Height()
	lines := make([]string, 0, h)
	title := "Models · " + m.snap.Provider
	if m.modelSource == "preset" {
		title += " (offline list)"
	}
	lines = append(lines, m.styles.cardTitle.Render(title)+"  "+m.styles.systemNote.Render("(↑/↓ or j/k, enter select, esc cancel)"))
	lines = append(lines, "")
	for i, mi := range m.modelItems {
		marker := "  "
		if mi.ID == m.snap.Model {
			marker = m.styles.pickerTag.Render("● ")
		}
		name := mi.DisplayName
		if name == "" || name == mi.ID {
			name = mi.ID
		} else {
			name = fmt.Sprintf("%s  (%s)", name, mi.ID)
		}
		meta := ""
		if mi.ContextWindow > 0 {
			meta += " ctx " + fmtTokens(mi.ContextWindow)
		}
		if mi.DefaultEffort != "" {
			meta += " · " + mi.DefaultEffort
		}
		switch {
		case !mi.Available:
			meta += " · locked"
			if mi.LockedNote != "" {
				meta += ": " + mi.LockedNote
			}
		case mi.QuotaFraction >= 0:
			meta += fmt.Sprintf(" · quota %.0f%%", mi.QuotaFraction*100)
		}
		row := marker + name + m.styles.systemNote.Render(meta)
		if i == m.modelIdx {
			lines = append(lines, m.styles.pickerActive.Width(m.width).Render("› "+row))
		} else if !mi.Available {
			lines = append(lines, m.styles.pickerLocked.Width(m.width).Render("  "+row))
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

func (m Model) renderResumePicker() string {
	h := m.viewport.Height()
	lines := make([]string, 0, h)
	lines = append(lines, m.styles.cardTitle.Render("Resume session")+"  "+m.styles.systemNote.Render("(↑/↓ or j/k, enter select, esc cancel)"))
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
			out = append(out, m.styles.userBar.Render("▎ ")+m.styles.userLabel.Render("you › ")+m.styles.userText.Width(max(wrapW-8, 10)).Render(e.text))
		case entryAssistant:
			out = append(out, m.renderMarkdown(e.text))
		case entryTool:
			style := m.styles.toolOK
			if strings.HasPrefix(e.text, "▸ ") {
				style = m.styles.toolRun
			}
			out = append(out, style.Render(e.text))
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
	var lines []string
	lines = append(lines, "")
	if m.width >= 54 {
		lines = append(lines, m.styles.logo)
	} else {
		lines = append(lines, m.styles.miniBrand)
	}
	lines = append(lines,
		m.styles.tagline.Render("the cache-first coding agent  ·  pure go  ·  your keys, your machine"),
		"",
		m.styles.systemNote.Width(wrapW).Render(fmt.Sprintf("model %s  ·  effort %s  ·  mode %s  ·  session %s", s.Model, s.Effort, s.Mode, shortID(s.SessionID))),
	)
	if s.RepoPath != "" {
		lines = append(lines, m.styles.systemNote.Width(wrapW).Render("repo  "+s.RepoPath))
	}
	lines = append(lines,
		"",
		m.styles.hintCmd.Width(wrapW).Render("/ commands · @file attach · !shell run · /status plan & usage · /undo revert"),
		m.styles.systemNote.Width(wrapW).Render("enter send · shift+enter newline · tab complete · ↑/↓ history · ctrl+c cancel/quit"),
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
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000.0)
	}
	if n >= 1000 {
		return fmt.Sprintf("%.1fK", float64(n)/1000.0)
	}
	return fmt.Sprintf("%d", n)
}
