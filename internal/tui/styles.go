package tui

import (
	"charm.land/bubbles/v2/textarea"
	"charm.land/lipgloss/v2"
)

type styles struct {
	bar          lipgloss.Style
	barStrong    lipgloss.Style
	barMuted     lipgloss.Style
	rule         lipgloss.Style
	userLabel    lipgloss.Style
	assistant    lipgloss.Style
	mdHeading    lipgloss.Style
	mdBold       lipgloss.Style
	mdCode       lipgloss.Style
	mdCodeBlock  lipgloss.Style
	hintBar      lipgloss.Style
	thinking     lipgloss.Style
	toolLine     lipgloss.Style
	toolErr      lipgloss.Style
	systemNote   lipgloss.Style
	diffHeader   lipgloss.Style
	diffAdd      lipgloss.Style
	diffDel      lipgloss.Style
	diffCtx      lipgloss.Style
	promptBar    lipgloss.Style
	pickerItem   lipgloss.Style
	pickerActive lipgloss.Style
	inputPrompt  lipgloss.Style
	textarea     textarea.Styles
}

func newStyles(isDark bool) styles {
	ld := lipgloss.LightDark(isDark)

	fg := ld(lipgloss.Color("#141414"), lipgloss.Color("#e6e6e6"))
	strong := ld(lipgloss.Color("#000000"), lipgloss.Color("#ffffff"))
	silver := ld(lipgloss.Color("#4a4a4a"), lipgloss.Color("#b4b4b4"))
	muted := ld(lipgloss.Color("#737373"), lipgloss.Color("#6e6e6e"))
	ruleFG := ld(lipgloss.Color("#cccccc"), lipgloss.Color("#3a3a3a"))
	barBG := ld(lipgloss.Color("#eaeaea"), lipgloss.Color("#1c1c1c"))
	addBG := ld(lipgloss.Color("#e2e2e2"), lipgloss.Color("#242424"))
	delBG := ld(lipgloss.Color("#f4f4f4"), lipgloss.Color("#121212"))
	activeBG := ld(lipgloss.Color("#dcdcdc"), lipgloss.Color("#2c2c2c"))

	taStyles := textarea.DefaultStyles(isDark)
	taStyles.Focused.Base = lipgloss.NewStyle().Foreground(fg)
	taStyles.Focused.Prompt = lipgloss.NewStyle().Foreground(strong).Bold(true)
	taStyles.Focused.Text = lipgloss.NewStyle().Foreground(fg)
	taStyles.Focused.Placeholder = lipgloss.NewStyle().Foreground(muted)
	taStyles.Blurred.Base = lipgloss.NewStyle().Foreground(silver)
	taStyles.Blurred.Prompt = lipgloss.NewStyle().Foreground(muted)
	taStyles.Blurred.Text = lipgloss.NewStyle().Foreground(silver)

	return styles{
		bar:          lipgloss.NewStyle().Background(barBG).Foreground(fg).Padding(0, 1),
		barStrong:    lipgloss.NewStyle().Background(barBG).Foreground(strong).Bold(true),
		barMuted:     lipgloss.NewStyle().Background(barBG).Foreground(silver),
		rule:         lipgloss.NewStyle().Foreground(ruleFG),
		userLabel:    lipgloss.NewStyle().Foreground(strong).Bold(true),
		assistant:    lipgloss.NewStyle().Foreground(fg),
		mdHeading:    lipgloss.NewStyle().Foreground(strong).Bold(true),
		mdBold:       lipgloss.NewStyle().Foreground(strong).Bold(true),
		mdCode:       lipgloss.NewStyle().Foreground(strong).Background(barBG),
		mdCodeBlock:  lipgloss.NewStyle().Foreground(silver).Background(barBG).Padding(0, 1),
		hintBar:      lipgloss.NewStyle().Foreground(muted).Padding(0, 1),
		thinking:     lipgloss.NewStyle().Foreground(muted).Italic(true),
		toolLine:     lipgloss.NewStyle().Foreground(silver),
		toolErr:      lipgloss.NewStyle().Foreground(strong).Underline(true),
		systemNote:   lipgloss.NewStyle().Foreground(muted),
		diffHeader:   lipgloss.NewStyle().Foreground(silver).Bold(true),
		diffAdd:      lipgloss.NewStyle().Foreground(strong).Background(addBG),
		diffDel:      lipgloss.NewStyle().Foreground(muted).Background(delBG),
		diffCtx:      lipgloss.NewStyle().Foreground(silver),
		promptBar:    lipgloss.NewStyle().Background(activeBG).Foreground(strong).Padding(0, 1),
		pickerItem:   lipgloss.NewStyle().Foreground(silver).Padding(0, 1),
		pickerActive: lipgloss.NewStyle().Background(activeBG).Foreground(strong).Bold(true).Padding(0, 1),
		inputPrompt:  lipgloss.NewStyle().Foreground(strong).Bold(true),
		textarea:     taStyles,
	}
}
