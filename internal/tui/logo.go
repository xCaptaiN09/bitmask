package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// 5-row 8-bit pixel bitmap reading "8itmask" (50 columns wide).
var logoRows = []string{
	" ████   ██  ██████  ██   ██   ████    █████  █   █",
	"█    █        ██    ███ ███  █    █  █       █  █ ",
	" ████   ██    ██    ██ █ ██  ██████   ████   ███  ",
	"█    █  ██    ██    ██   ██  █    █       █  █  █ ",
	" ████   ██    ██    ██   ██  █    █  █████   █   █",
}

// Column bands align color transitions cleanly to each glyph in "8itmask".
var glyphStopsDark = []string{
	"#00f5ff", // 8  - electric cyan
	"#38bdf8", // i  - sky
	"#60a5fa", // t  - azure
	"#818cf8", // m  - indigo
	"#c084fc", // a  - violet
	"#f472b6", // s  - neon pink
	"#fbbf24", // k  - arcade gold
}

var glyphStopsLight = []string{
	"#0891b2",
	"#0284c7",
	"#2563eb",
	"#4f46e5",
	"#7c3aed",
	"#db2777",
	"#d97706",
}

// Pre-rendered logo cache built once inside newStyles(isDark).
func buildLogo(isDark bool) (fullLogo, miniBrand string) {
	stops := glyphStopsDark
	if !isDark {
		stops = glyphStopsLight
	}
	styles := make([]lipgloss.Style, len(stops))
	for i, hex := range stops {
		styles[i] = lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Bold(true)
	}

	// Column boundaries matching the 7 glyphs of logoRows.
	bounds := []int{7, 11, 19, 28, 36, 44, 999}
	bandFor := func(col int) lipgloss.Style {
		for i, b := range bounds {
			if col < b {
				return styles[i]
			}
		}
		return styles[len(styles)-1]
	}

	rows := make([]string, len(logoRows))
	for r, line := range logoRows {
		runes := []rune(line)
		var b strings.Builder
		for c, ch := range runes {
			if ch == ' ' {
				b.WriteByte(' ')
				continue
			}
			b.WriteString(bandFor(c).Render(string(ch)))
		}
		rows[r] = b.String()
	}
	fullLogo = strings.Join(rows, "\n")

	word := "8itmask"
	var mb strings.Builder
	for i, ch := range word {
		mb.WriteString(styles[i%len(styles)].Render(string(ch)))
	}
	miniBrand = mb.String()
	return fullLogo, miniBrand
}
