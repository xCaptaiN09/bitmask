package tui

import (
	"image/color"

	"charm.land/bubbles/v2/textarea"
	"charm.land/lipgloss/v2"
)

type styles struct {
	bg           color.Color
	logo         string
	miniBrand    string
	tagline      lipgloss.Style
	bar          lipgloss.Style
	barMuted     lipgloss.Style
	pillModel    lipgloss.Style
	pillEffort   lipgloss.Style
	pillMode     lipgloss.Style
	pillWarm     lipgloss.Style
	pillCold     lipgloss.Style
	pillCost     lipgloss.Style
	pillSpin     lipgloss.Style
	ctxFill      lipgloss.Style
	ctxEmpty     lipgloss.Style
	rule         lipgloss.Style
	userBar      lipgloss.Style
	userLabel    lipgloss.Style
	userText     lipgloss.Style
	assistant    lipgloss.Style
	mdHeading    lipgloss.Style
	mdBold       lipgloss.Style
	mdCode       lipgloss.Style
	mdCodeBlock  lipgloss.Style
	mdLangTag    lipgloss.Style
	hintBar      lipgloss.Style
	hintCmd      lipgloss.Style
	thinking     lipgloss.Style
	toolRun      lipgloss.Style
	toolOK       lipgloss.Style
	toolErr      lipgloss.Style
	systemNote   lipgloss.Style
	diffHeader   lipgloss.Style
	diffAdd      lipgloss.Style
	diffDel      lipgloss.Style
	diffCtx      lipgloss.Style
	promptBar    lipgloss.Style
	pickerItem   lipgloss.Style
	pickerActive lipgloss.Style
	pickerTag    lipgloss.Style
	pickerLocked lipgloss.Style
	stepDotOn    lipgloss.Style
	stepDotOff   lipgloss.Style
	cardTitle    lipgloss.Style
	success      lipgloss.Style
	textarea     textarea.Styles
}

// newStyles builds the terminal palette once. Dark is a near-black neutral
// theme with green/red diff semantics; light stays paper-white. accent == ""
// selects the default emerald accent.
func newStyles(isDark bool, accent ...string) styles {
	ld := lipgloss.LightDark(isDark)
	accentHex := ""
	if len(accent) > 0 {
		accentHex = accent[0]
	}

	bg := ld(lipgloss.Color("#f8fafc"), lipgloss.Color("#0a0d12"))
	fg := ld(lipgloss.Color("#1f2335"), lipgloss.Color("#d8dee7"))
	strong := ld(lipgloss.Color("#0f172a"), lipgloss.Color("#f4f7fa"))
	silver := ld(lipgloss.Color("#475569"), lipgloss.Color("#98a2b0"))
	muted := ld(lipgloss.Color("#64748b"), lipgloss.Color("#667080"))
	ruleFG := ld(lipgloss.Color("#cbd5e1"), lipgloss.Color("#242b36"))
	barBG := ld(lipgloss.Color("#f1f5f9"), lipgloss.Color("#10141a"))
	codeBG := ld(lipgloss.Color("#e2e8f0"), lipgloss.Color("#161b23"))
	activeBG := ld(lipgloss.Color("#e0e7ff"), lipgloss.Color("#1b2430"))

	cyan := ld(lipgloss.Color("#0284c7"), lipgloss.Color("#58a6ff"))
	emerald := ld(lipgloss.Color("#059669"), lipgloss.Color("#3fb950"))
	rose := ld(lipgloss.Color("#e11d48"), lipgloss.Color("#f85149"))
	amber := ld(lipgloss.Color("#d97706"), lipgloss.Color("#d29922"))

	accentColor := ld(lipgloss.Color("#059669"), lipgloss.Color("#34d399"))
	if accentHex != "" {
		accentColor = lipgloss.Color(accentHex)
	}

	addBG := ld(lipgloss.Color("#d1fae5"), lipgloss.Color("#0e1f16"))
	delBG := ld(lipgloss.Color("#ffe4e6"), lipgloss.Color("#251316"))
	modelBG := ld(lipgloss.Color("#e0f2fe"), lipgloss.Color("#10202b"))
	effortBG := ld(lipgloss.Color("#ede9fe"), lipgloss.Color("#161b23"))
	modeBG := ld(lipgloss.Color("#e2e8f0"), lipgloss.Color("#161b23"))
	warmBG := ld(lipgloss.Color("#d1fae5"), lipgloss.Color("#0e1f16"))

	taStyles := textarea.DefaultStyles(isDark)
	taStyles.Focused.Base = lipgloss.NewStyle().Foreground(fg)
	taStyles.Focused.Prompt = lipgloss.NewStyle().Foreground(accentColor).Bold(true)
	taStyles.Focused.Text = lipgloss.NewStyle().Foreground(fg)
	taStyles.Focused.Placeholder = lipgloss.NewStyle().Foreground(muted)
	taStyles.Blurred.Base = lipgloss.NewStyle().Foreground(silver)
	taStyles.Blurred.Prompt = lipgloss.NewStyle().Foreground(muted)
	taStyles.Blurred.Text = lipgloss.NewStyle().Foreground(silver)

	fullLogo, miniBrand := buildLogo(isDark, accentHex)

	return styles{
		bg:           bg,
		logo:         fullLogo,
		miniBrand:    miniBrand,
		tagline:      lipgloss.NewStyle().Foreground(muted),
		bar:          lipgloss.NewStyle().Background(barBG).Foreground(fg).Padding(0, 1),
		barMuted:     lipgloss.NewStyle().Background(barBG).Foreground(muted),
		pillModel:    lipgloss.NewStyle().Background(modelBG).Foreground(cyan).Bold(true).Padding(0, 1),
		pillEffort:   lipgloss.NewStyle().Background(effortBG).Foreground(silver).Padding(0, 1),
		pillMode:     lipgloss.NewStyle().Background(modeBG).Foreground(silver).Padding(0, 1),
		pillWarm:     lipgloss.NewStyle().Background(warmBG).Foreground(emerald).Bold(true).Padding(0, 1),
		pillCold:     lipgloss.NewStyle().Background(barBG).Foreground(muted),
		pillCost:     lipgloss.NewStyle().Background(barBG).Foreground(amber).Bold(true),
		pillSpin:     lipgloss.NewStyle().Background(barBG).Foreground(accentColor).Bold(true),
		ctxFill:      lipgloss.NewStyle().Background(barBG).Foreground(accentColor),
		ctxEmpty:     lipgloss.NewStyle().Background(barBG).Foreground(ruleFG),
		rule:         lipgloss.NewStyle().Foreground(ruleFG),
		userBar:      lipgloss.NewStyle().Foreground(accentColor).Bold(true),
		userLabel:    lipgloss.NewStyle().Foreground(accentColor).Bold(true),
		userText:     lipgloss.NewStyle().Foreground(strong),
		assistant:    lipgloss.NewStyle().Foreground(fg),
		mdHeading:    lipgloss.NewStyle().Foreground(cyan).Bold(true),
		mdBold:       lipgloss.NewStyle().Foreground(strong).Bold(true),
		mdCode:       lipgloss.NewStyle().Foreground(strong).Background(codeBG),
		mdCodeBlock:  lipgloss.NewStyle().Foreground(fg).Background(codeBG).Padding(0, 1),
		mdLangTag:    lipgloss.NewStyle().Foreground(muted).Faint(true),
		hintBar:      lipgloss.NewStyle().Foreground(muted).Padding(0, 1),
		hintCmd:      lipgloss.NewStyle().Foreground(accentColor).Bold(true),
		thinking:     lipgloss.NewStyle().Foreground(silver).Italic(true),
		toolRun:      lipgloss.NewStyle().Foreground(cyan),
		toolOK:       lipgloss.NewStyle().Foreground(emerald),
		toolErr:      lipgloss.NewStyle().Foreground(rose).Bold(true),
		systemNote:   lipgloss.NewStyle().Foreground(muted),
		diffHeader:   lipgloss.NewStyle().Foreground(cyan).Bold(true),
		diffAdd:      lipgloss.NewStyle().Foreground(emerald).Background(addBG),
		diffDel:      lipgloss.NewStyle().Foreground(rose).Background(delBG),
		diffCtx:      lipgloss.NewStyle().Foreground(silver),
		promptBar:    lipgloss.NewStyle().Background(activeBG).Foreground(strong).Bold(true).Padding(0, 1),
		pickerItem:   lipgloss.NewStyle().Foreground(silver).Padding(0, 1),
		pickerActive: lipgloss.NewStyle().Background(activeBG).Foreground(strong).Bold(true).Padding(0, 1),
		pickerTag:    lipgloss.NewStyle().Foreground(emerald).Bold(true),
		pickerLocked: lipgloss.NewStyle().Foreground(muted).Faint(true),
		stepDotOn:    lipgloss.NewStyle().Foreground(accentColor).Bold(true),
		stepDotOff:   lipgloss.NewStyle().Foreground(ruleFG),
		cardTitle:    lipgloss.NewStyle().Foreground(accentColor).Bold(true),
		success:      lipgloss.NewStyle().Foreground(emerald).Bold(true),
		textarea:     taStyles,
	}
}
