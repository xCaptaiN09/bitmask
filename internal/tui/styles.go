package tui

import (
	"charm.land/bubbles/v2/textarea"
	"charm.land/lipgloss/v2"
)

type styles struct {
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
	stepDotOn    lipgloss.Style
	stepDotOff   lipgloss.Style
	cardTitle    lipgloss.Style
	success      lipgloss.Style
	textarea     textarea.Styles
}

func newStyles(isDark bool, accent ...string) styles {
	ld := lipgloss.LightDark(isDark)
	accentHex := ""
	if len(accent) > 0 {
		accentHex = accent[0]
	}

	fg := ld(lipgloss.Color("#1f2335"), lipgloss.Color("#e8eaf6"))
	strong := ld(lipgloss.Color("#0f172a"), lipgloss.Color("#ffffff"))
	silver := ld(lipgloss.Color("#475569"), lipgloss.Color("#a8b2d1"))
	muted := ld(lipgloss.Color("#64748b"), lipgloss.Color("#6c7393"))
	ruleFG := ld(lipgloss.Color("#cbd5e1"), lipgloss.Color("#313652"))
	barBG := ld(lipgloss.Color("#f1f5f9"), lipgloss.Color("#161827"))
	codeBG := ld(lipgloss.Color("#e2e8f0"), lipgloss.Color("#1d2136"))
	activeBG := ld(lipgloss.Color("#e0e7ff"), lipgloss.Color("#2a2f4f"))

	cyan := ld(lipgloss.Color("#0284c7"), lipgloss.Color("#38bdf8"))
	indigo := ld(lipgloss.Color("#4f46e5"), lipgloss.Color("#818cf8"))
	violet := ld(lipgloss.Color("#7c3aed"), lipgloss.Color("#c084fc"))
	emerald := ld(lipgloss.Color("#059669"), lipgloss.Color("#34d399"))
	rose := ld(lipgloss.Color("#e11d48"), lipgloss.Color("#fb7185"))
	amber := ld(lipgloss.Color("#d97706"), lipgloss.Color("#fbbf24"))

	addBG := ld(lipgloss.Color("#d1fae5"), lipgloss.Color("#112c24"))
	delBG := ld(lipgloss.Color("#ffe4e6"), lipgloss.Color("#2d1620"))
	modelBG := ld(lipgloss.Color("#e0f2fe"), lipgloss.Color("#16283e"))
	effortBG := ld(lipgloss.Color("#ede9fe"), lipgloss.Color("#271d45"))
	modeBG := ld(lipgloss.Color("#e2e8f0"), lipgloss.Color("#23273d"))
	warmBG := ld(lipgloss.Color("#d1fae5"), lipgloss.Color("#123128"))

	taStyles := textarea.DefaultStyles(isDark)
	taStyles.Focused.Base = lipgloss.NewStyle().Foreground(fg)
	taStyles.Focused.Prompt = lipgloss.NewStyle().Foreground(cyan).Bold(true)
	taStyles.Focused.Text = lipgloss.NewStyle().Foreground(fg)
	taStyles.Focused.Placeholder = lipgloss.NewStyle().Foreground(muted)
	taStyles.Blurred.Base = lipgloss.NewStyle().Foreground(silver)
	taStyles.Blurred.Prompt = lipgloss.NewStyle().Foreground(muted)
	taStyles.Blurred.Text = lipgloss.NewStyle().Foreground(silver)

	fullLogo, miniBrand := buildLogo(isDark, accentHex)

	return styles{
		logo:         fullLogo,
		miniBrand:    miniBrand,
		tagline:      lipgloss.NewStyle().Foreground(muted),
		bar:          lipgloss.NewStyle().Background(barBG).Foreground(fg).Padding(0, 1),
		barMuted:     lipgloss.NewStyle().Background(barBG).Foreground(muted),
		pillModel:    lipgloss.NewStyle().Background(modelBG).Foreground(cyan).Bold(true).Padding(0, 1),
		pillEffort:   lipgloss.NewStyle().Background(effortBG).Foreground(violet).Bold(true).Padding(0, 1),
		pillMode:     lipgloss.NewStyle().Background(modeBG).Foreground(silver).Padding(0, 1),
		pillWarm:     lipgloss.NewStyle().Background(warmBG).Foreground(emerald).Bold(true).Padding(0, 1),
		pillCold:     lipgloss.NewStyle().Background(barBG).Foreground(muted),
		pillCost:     lipgloss.NewStyle().Background(barBG).Foreground(amber).Bold(true),
		pillSpin:     lipgloss.NewStyle().Background(barBG).Foreground(cyan).Bold(true),
		ctxFill:      lipgloss.NewStyle().Background(barBG).Foreground(indigo),
		ctxEmpty:     lipgloss.NewStyle().Background(barBG).Foreground(ruleFG),
		rule:         lipgloss.NewStyle().Foreground(ruleFG),
		userBar:      lipgloss.NewStyle().Foreground(cyan).Bold(true),
		userLabel:    lipgloss.NewStyle().Foreground(cyan).Bold(true),
		userText:     lipgloss.NewStyle().Foreground(strong),
		assistant:    lipgloss.NewStyle().Foreground(fg),
		mdHeading:    lipgloss.NewStyle().Foreground(cyan).Bold(true),
		mdBold:       lipgloss.NewStyle().Foreground(strong).Bold(true),
		mdCode:       lipgloss.NewStyle().Foreground(violet).Background(codeBG),
		mdCodeBlock:  lipgloss.NewStyle().Foreground(fg).Background(codeBG).Padding(0, 1),
		mdLangTag:    lipgloss.NewStyle().Foreground(cyan).Faint(true),
		hintBar:      lipgloss.NewStyle().Foreground(muted).Padding(0, 1),
		hintCmd:      lipgloss.NewStyle().Foreground(violet).Bold(true),
		thinking:     lipgloss.NewStyle().Foreground(indigo).Italic(true),
		toolRun:      lipgloss.NewStyle().Foreground(cyan),
		toolOK:       lipgloss.NewStyle().Foreground(emerald),
		toolErr:      lipgloss.NewStyle().Foreground(rose).Bold(true),
		systemNote:   lipgloss.NewStyle().Foreground(muted),
		diffHeader:   lipgloss.NewStyle().Foreground(indigo).Bold(true),
		diffAdd:      lipgloss.NewStyle().Foreground(emerald).Background(addBG),
		diffDel:      lipgloss.NewStyle().Foreground(rose).Background(delBG),
		diffCtx:      lipgloss.NewStyle().Foreground(silver),
		promptBar:    lipgloss.NewStyle().Background(activeBG).Foreground(strong).Bold(true).Padding(0, 1),
		pickerItem:   lipgloss.NewStyle().Foreground(silver).Padding(0, 1),
		pickerActive: lipgloss.NewStyle().Background(activeBG).Foreground(strong).Bold(true).Padding(0, 1),
		pickerTag:    lipgloss.NewStyle().Foreground(emerald).Bold(true),
		stepDotOn:    lipgloss.NewStyle().Foreground(cyan).Bold(true),
		stepDotOff:   lipgloss.NewStyle().Foreground(ruleFG),
		cardTitle:    lipgloss.NewStyle().Foreground(violet).Bold(true),
		success:      lipgloss.NewStyle().Foreground(emerald).Bold(true),
		textarea:     taStyles,
	}
}
