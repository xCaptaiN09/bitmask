package tui

import "strings"

// renderMarkdown applies lightweight monochrome styling for headings, fenced
// code blocks, bold spans, and inline code without external dependencies.
// Handles unclosed streaming fences cleanly.
func (m Model) renderMarkdown(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	inFence := false
	wrapW := max(m.width-2, 20)

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			if inFence {
				lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
				if lang != "" {
					out = append(out, m.styles.systemNote.Render("── "+lang))
				}
			}
			continue
		}
		if inFence {
			out = append(out, m.styles.mdCodeBlock.Width(wrapW).Render(line))
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			if heading != "" {
				out = append(out, m.styles.mdHeading.Width(wrapW).Render(heading))
				continue
			}
		}
		out = append(out, m.styles.assistant.Width(wrapW).Render(m.styleInline(line)))
	}
	return strings.Join(out, "\n")
}

func (m Model) styleInline(line string) string {
	if !strings.ContainsAny(line, "`*") {
		return line
	}
	var b strings.Builder
	for i := 0; i < len(line); {
		switch {
		case line[i] == '`':
			end := strings.IndexByte(line[i+1:], '`')
			if end >= 0 {
				code := line[i+1 : i+1+end]
				b.WriteString(m.styles.mdCode.Render(" " + code + " "))
				i += end + 2
				continue
			}
		case i+1 < len(line) && line[i] == '*' && line[i+1] == '*':
			end := strings.Index(line[i+2:], "**")
			if end > 0 {
				bold := line[i+2 : i+2+end]
				b.WriteString(m.styles.mdBold.Render(bold))
				i += end + 4
				continue
			}
		}
		b.WriteByte(line[i])
		i++
	}
	return b.String()
}
