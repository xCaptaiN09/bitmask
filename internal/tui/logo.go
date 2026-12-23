package tui

import "charm.land/lipgloss/v2"

// brandMark is the bitmask glyph: a square with its left half filled — a literal bit mask.
const brandMark = "◧"

// wordmarkRows is the three-line block wordmark. Half-block glyphs keep it
// compact and geometric — a clean modern banner, not ASCII art.
var wordmarkRows = [3]string{
	"█    ▀  █  █▄ ▄█ ▄██▄ ▄██▀ █ ▄▀",
	"█▀▀▄ █ ▀█▀ █▀█▀█ █▄▄█  ██▄ █▄▀ ",
	"█▄▄▀ █  █▄ █   █ █  █ ▀██▀ █  █",
}

// markRows is the logo mark at banner scale: a left-filled slab, three rows tall.
var markRows = [3]string{"█▌", "█▌", "█▌"}

// buildLogo renders the banner wordmark (three lines) and the compact
// status-bar brand (one line).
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

	rows := make([]string, 3)
	for i := range rows {
		rows[i] = mark.Render(markRows[i]) + "  " + word.Render(wordmarkRows[i])
	}
	fullLogo = rows[0] + "\n" + rows[1] + "\n" + rows[2]
	miniBrand = mark.Render(brandMark) + " " + word.Render("bitmask")
	return fullLogo, miniBrand
}
