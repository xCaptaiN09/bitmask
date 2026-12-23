package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// brandMark is the bitmask glyph: a square with its left half filled — a literal bit mask.
const brandMark = "◧"

// buildLogo renders the clean typographic wordmark. No ASCII art.
// fullLogo is the banner line; miniBrand is the compact status-bar brand.
func buildLogo(isDark bool, accent string) (fullLogo, miniBrand string) {
	ld := lipgloss.LightDark(isDark)
	if accent == "" {
		accent = "#34d399"
		if !isDark {
			accent = "#059669"
		}
	}
	mark := lipgloss.NewStyle().Foreground(lipgloss.Color(accent)).Bold(true)
	word := lipgloss.NewStyle().Foreground(ld(lipgloss.Color("#0f172a"), lipgloss.Color("#ffffff"))).Bold(true)

	var b strings.Builder
	b.WriteString(mark.Render(brandMark))
	b.WriteString(" ")
	b.WriteString(word.Render("bitmask"))
	fullLogo = b.String()
	miniBrand = mark.Render(brandMark) + " " + word.Render("bitmask")
	return fullLogo, miniBrand
}