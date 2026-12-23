package tui

import (
	"fmt"
	"os"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// SetupPreset mirrors provider preset metadata without coupling internal/tui to internal/config.
type SetupPreset struct {
	ID           string
	Name         string
	Tag          string
	Description  string
	Provider     string
	BaseURL      string
	EnvVar       string
	NoKey        bool
	NeedsURL     bool
	AskRolling   bool
	OAuth        bool
	Group        string
	Models       []string
	DefaultModel string
}

// SetupResult captures the user's selections from the interactive setup wizard.
type SetupResult struct {
	Provider               string
	BaseURL                string
	APIKey                 string
	APIKeyEnv              string
	Model                  string
	Mode                   string
	Effort                 string
	UseRollingCacheControl bool
	Accent                 string
	NeedsLogin             bool // run browser OAuth after the wizard exits
}

// SetupConfig configures the Bubble Tea v2 interactive setup wizard.
type SetupConfig struct {
	ConfigPath string
	Presets    []SetupPreset
	Save       func(SetupResult) error
}

type setupStep int

const (
	stepProvider setupStep = iota
	stepProtocol           // custom endpoint only: openai vs anthropic
	stepBaseURL            // custom / ollama only
	stepAPIKey
	stepModel
	stepCustomModel
	stepMode
	stepEffort
	stepRolling // custom anthropic only
	stepAccent
)

type setupModel struct {
	cfg       SetupConfig
	styles    styles
	width     int
	height    int
	step      setupStep
	cursor    int
	preset    SetupPreset
	res       SetupResult
	input     textinput.Model
	errMsg    string
	done      bool
	cancelled bool
	envFound  bool
}

var modeChoices = []struct {
	id   string
	name string
	tag  string
	desc string
}{
	{"guided", "guided", "RECOMMENDED", "bash, read, edit, write + invoke (best accuracy)"},
	{"frontier", "frontier", "MINIMAL", "bash + invoke (smallest tool schema)"},
}

var effortChoices = []struct {
	id   string
	name string
	tag  string
	desc string
}{
	{"low", "low", "FAST", "quick edits, lowest token burn"},
	{"medium", "medium", "DEFAULT", "balanced speed, cost, and accuracy"},
	{"high", "high", "DEEP", "harder debugging and refactors"},
	{"max", "max", "HEAVY", "maximum reasoning (highest cost)"},
}

var accentChoices = []struct {
	id   string
	name string
	hex  string
}{
	{"violet", "violet (default)", "#a78bfa"},
	{"cyan", "cyan", "#38bdf8"},
	{"emerald", "emerald", "#34d399"},
	{"amber", "amber", "#fbbf24"},
	{"rose", "rose", "#fb7185"},
}

// RunSetup launches the interactive Bubble Tea v2 onboarding wizard.
// Returns (result, true, nil) if the user cancelled with Ctrl+C/Esc on step 1.
func RunSetup(cfg SetupConfig) (SetupResult, bool, error) {
	m := newSetupModel(cfg)
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return SetupResult{}, false, err
	}
	sm := final.(setupModel)
	if sm.cancelled {
		return SetupResult{}, true, nil
	}
	return sm.res, false, nil
}

func newSetupModel(cfg SetupConfig) setupModel {
	ti := textinput.New()
	ti.Prompt = "▎ "
	ti.CharLimit = 256
	ti.SetWidth(54)

	return setupModel{
		cfg:    cfg,
		styles: newStyles(true),
		width:  80,
		height: 24,
		step:   stepProvider,
		input:  ti,
	}
}

func (m setupModel) Init() tea.Cmd {
	return tea.RequestBackgroundColor
}

func (m setupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.styles = newStyles(msg.IsDark())
		return m, nil
	case tea.WindowSizeMsg:
		m.width = max(msg.Width, 40)
		m.height = max(msg.Height, 14)
		m.input.SetWidth(min(max(m.width-8, 24), 68))
		return m, nil
	case tea.KeyPressMsg:
		m.errMsg = ""
		switch msg.String() {
		case "ctrl+c":
			m.cancelled = true
			return m, tea.Quit
		case "esc":
			if m.step == stepProvider {
				m.cancelled = true
				return m, tea.Quit
			}
			return m.goBack(), nil
		}
		if m.isTextStep() {
			return m.updateTextStep(msg)
		}
		return m.updateChoiceStep(msg)
	}
	if m.isTextStep() {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m setupModel) isTextStep() bool {
	return m.step == stepBaseURL || m.step == stepAPIKey || m.step == stepCustomModel
}

func (m setupModel) currentChoicesCount() int {
	switch m.step {
	case stepProvider:
		return len(m.cfg.Presets)
	case stepProtocol:
		return 2
	case stepModel:
		return len(m.preset.Models) + 1 // + custom
	case stepMode:
		return len(modeChoices)
	case stepEffort:
		return len(effortChoices)
	case stepRolling:
		return 2
	case stepAccent:
		return len(accentChoices)
	default:
		return 0
	}
}

func (m setupModel) updateChoiceStep(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	count := m.currentChoicesCount()
	switch msg.String() {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
		return m, nil
	case "down", "j":
		if m.cursor < count-1 {
			m.cursor++
		}
		return m, nil
	case "enter":
		return m.acceptChoice()
	}
	return m, nil
}

func (m setupModel) acceptChoice() (tea.Model, tea.Cmd) {
	switch m.step {
	case stepProvider:
		p := m.cfg.Presets[m.cursor]
		m.preset = p
		m.res = SetupResult{
			Provider: p.Provider,
			BaseURL:  p.BaseURL,
			Model:    p.DefaultModel,
			Mode:     "guided",
			Effort:   "medium",
		}
		if p.NeedsURL {
			m.step = stepProtocol
			m.cursor = 0
			return m, nil
		}
		if p.OAuth {
			m.res.NeedsLogin = true
			return m.enterModelStep()
		}
		if p.ID == "ollama" || p.ID == "lmstudio" {
			return m.enterBaseURL(p.BaseURL)
		}
		if p.NoKey {
			return m.enterModelStep()
		}
		return m.enterAPIKey()

	case stepProtocol:
		if m.cursor == 1 {
			m.res.Provider = "anthropic"
			m.preset.EnvVar = "ANTHROPIC_API_KEY"
		} else {
			m.res.Provider = "openai"
			m.preset.EnvVar = "OPENAI_API_KEY"
		}
		return m.enterBaseURL("")

	case stepModel:
		if m.cursor < len(m.preset.Models) {
			m.res.Model = m.preset.Models[m.cursor]
			m.step = stepMode
			m.cursor = 0
			return m, nil
		}
		m.step = stepCustomModel
		m.input.Reset()
		m.input.EchoMode = textinput.EchoNormal
		m.input.Placeholder = "e.g. gemini-2.5-pro or claude-sonnet-4-6"
		m.input.SetValue(m.res.Model)
		return m, m.input.Focus()

	case stepMode:
		m.res.Mode = modeChoices[m.cursor].id
		m.step = stepEffort
		m.cursor = 1 // default medium
		return m, nil

	case stepEffort:
		m.res.Effort = effortChoices[m.cursor].id
		if m.preset.AskRolling && m.res.Provider == "anthropic" {
			m.step = stepRolling
			m.cursor = 0 // default No
			return m, nil
		}
		m.step = stepAccent
		m.cursor = 0
		return m, nil

	case stepRolling:
		m.res.UseRollingCacheControl = m.cursor == 1
		m.step = stepAccent
		m.cursor = 0
		return m, nil

	case stepAccent:
		m.res.Accent = accentChoices[m.cursor].id
		return m.finish()
	}
	return m, nil
}

func (m setupModel) updateTextStep(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "enter" {
		val := strings.TrimSpace(m.input.Value())
		switch m.step {
		case stepBaseURL:
			if val == "" {
				m.errMsg = "enter a base URL"
				return m, nil
			}
			m.res.BaseURL = val
			m.input.Blur()
			if m.preset.NoKey {
				return m.enterModelStep()
			}
			return m.enterAPIKey()

		case stepAPIKey:
			if val != "" {
				m.res.APIKey = val
				m.res.APIKeyEnv = ""
			} else if m.envFound {
				m.res.APIKey = ""
				m.res.APIKeyEnv = m.preset.EnvVar
			} else {
				m.errMsg = "paste an API key (or set " + m.preset.EnvVar + " and press Enter)"
				return m, nil
			}
			m.input.Blur()
			return m.enterModelStep()

		case stepCustomModel:
			if val == "" {
				m.errMsg = "enter a model ID"
				return m, nil
			}
			m.res.Model = val
			m.input.Blur()
			m.step = stepMode
			m.cursor = 0
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m setupModel) enterBaseURL(def string) (tea.Model, tea.Cmd) {
	m.step = stepBaseURL
	m.input.Reset()
	m.input.EchoMode = textinput.EchoNormal
	m.input.Placeholder = "https://..."
	m.input.SetValue(def)
	return m, m.input.Focus()
}

func (m setupModel) enterAPIKey() (tea.Model, tea.Cmd) {
	m.step = stepAPIKey
	m.envFound = m.preset.EnvVar != "" && strings.TrimSpace(os.Getenv(m.preset.EnvVar)) != ""
	m.input.Reset()
	m.input.EchoMode = textinput.EchoPassword
	m.input.EchoCharacter = '•'
	if m.envFound {
		m.input.Placeholder = "Enter to use detected " + m.preset.EnvVar + ", or paste new key"
	} else {
		m.input.Placeholder = "Paste API key (stored locally with 0600 perms)"
	}
	return m, m.input.Focus()
}

func (m setupModel) enterModelStep() (tea.Model, tea.Cmd) {
	if len(m.preset.Models) == 0 {
		m.step = stepCustomModel
		m.input.Reset()
		m.input.EchoMode = textinput.EchoNormal
		m.input.Placeholder = "Enter model ID"
		return m, m.input.Focus()
	}
	m.step = stepModel
	m.cursor = 0
	return m, nil
}

func (m setupModel) goBack() setupModel {
	m.input.Blur()
	switch m.step {
	case stepProtocol, stepBaseURL:
		m.step = stepProvider
		m.cursor = 0
	case stepAPIKey:
		if m.preset.NeedsURL {
			m.step = stepBaseURL
		} else {
			m.step = stepProvider
			m.cursor = 0
		}
	case stepModel:
		if m.preset.OAuth {
			m.step = stepProvider
			m.cursor = 0
		} else if m.preset.NoKey {
			m.step = stepBaseURL
		} else {
			m.step = stepAPIKey
			return m
		}
	case stepCustomModel:
		if len(m.preset.Models) > 0 {
			m.step = stepModel
			m.cursor = 0
		} else {
			m.step = stepAPIKey
		}
	case stepMode:
		m.step = stepModel
		m.cursor = 0
	case stepEffort:
		m.step = stepMode
		m.cursor = 0
	case stepRolling:
		m.step = stepEffort
		m.cursor = 1
	case stepAccent:
		if m.preset.AskRolling && m.res.Provider == "anthropic" {
			m.step = stepRolling
			m.cursor = 0
		} else {
			m.step = stepEffort
			m.cursor = 1
		}
	}
	return m
}

func (m setupModel) finish() (tea.Model, tea.Cmd) {
	if m.cfg.Save != nil {
		if err := m.cfg.Save(m.res); err != nil {
			m.errMsg = "save failed: " + err.Error()
			return m, nil
		}
	}
	m.done = true
	return m, tea.Quit
}

func (m setupModel) stepIndex() int {
	switch m.step {
	case stepProvider, stepProtocol, stepBaseURL:
		return 0
	case stepAPIKey:
		return 1
	case stepModel, stepCustomModel:
		return 2
	case stepMode:
		return 3
	default:
		return 4
	}
}

func (m setupModel) View() tea.View {
	var lines []string
	lines = append(lines, "")
	if m.width >= 54 {
		lines = append(lines, m.styles.logo)
	} else {
		lines = append(lines, m.styles.miniBrand)
	}
	lines = append(lines,
		m.styles.tagline.Render("first-run setup  ·  "+m.cfg.ConfigPath),
		"",
		m.renderStepDots(),
		"",
	)

	switch m.step {
	case stepProvider:
		lines = append(lines, m.styles.cardTitle.Render("Choose a provider"))
		lines = append(lines, "")
		lastGroup := ""
		for i, p := range m.cfg.Presets {
			if p.Group != "" && p.Group != lastGroup {
				lastGroup = p.Group
				label := map[string]string{"subscription": "Subscriptions — sign in with your plan", "api": "API keys", "local": "Local — no key needed"}[p.Group]
				if label != "" {
					lines = append(lines, m.styles.systemNote.Render("  "+label))
				}
			}
			tag := ""
			if p.Tag != "" {
				tag = "  " + m.styles.pickerTag.Render(p.Tag)
			}
			row := fmt.Sprintf("%-18s%s  %s", p.Name, tag, m.styles.systemNote.Render(p.Description))
			lines = append(lines, m.renderOption(i, row))
		}

	case stepProtocol:
		lines = append(lines, m.styles.cardTitle.Render("Endpoint protocol"))
		lines = append(lines, "")
		lines = append(lines, m.renderOption(0, "OpenAI-compatible      /v1/chat/completions"))
		lines = append(lines, m.renderOption(1, "Anthropic-compatible   /v1/messages"))

	case stepBaseURL:
		lines = append(lines, m.styles.cardTitle.Render("Endpoint base URL"))
		lines = append(lines, m.styles.systemNote.Render("e.g. http://localhost:11434/v1"))
		lines = append(lines, "")
		lines = append(lines, m.input.View())

	case stepAPIKey:
		lines = append(lines, m.styles.cardTitle.Render("API key for "+m.preset.Name))
		if m.envFound {
			lines = append(lines, m.styles.success.Render("✓ detected "+m.preset.EnvVar+" in environment"))
		} else if m.preset.EnvVar != "" {
			lines = append(lines, m.styles.systemNote.Render("input is masked and saved with 0600 permissions"))
		}
		lines = append(lines, "")
		lines = append(lines, m.input.View())

	case stepModel:
		lines = append(lines, m.styles.cardTitle.Render("Choose a model"))
		lines = append(lines, "")
		for i, model := range m.preset.Models {
			lines = append(lines, m.renderOption(i, model))
		}
		lines = append(lines, m.renderOption(len(m.preset.Models), "Custom model ID..."))

	case stepCustomModel:
		lines = append(lines, m.styles.cardTitle.Render("Enter model ID"))
		lines = append(lines, "")
		lines = append(lines, m.input.View())

	case stepMode:
		lines = append(lines, m.styles.cardTitle.Render("Choose toolset mode (thread-locked)"))
		lines = append(lines, "")
		for i, mc := range modeChoices {
			row := fmt.Sprintf("%-10s  %s  %s", mc.name, m.styles.pickerTag.Render(mc.tag), m.styles.systemNote.Render(mc.desc))
			lines = append(lines, m.renderOption(i, row))
		}

	case stepEffort:
		lines = append(lines, m.styles.cardTitle.Render("Default reasoning effort"))
		lines = append(lines, "")
		for i, ec := range effortChoices {
			row := fmt.Sprintf("%-8s  %s  %s", ec.name, m.styles.pickerTag.Render(ec.tag), m.styles.systemNote.Render(ec.desc))
			lines = append(lines, m.renderOption(i, row))
		}

	case stepRolling:
		lines = append(lines, m.styles.cardTitle.Render("Anthropic cache_control mode"))
		lines = append(lines, m.styles.systemNote.Render("Use rolling fallback only if relay/Bedrock rejects top-level cache_control."))
		lines = append(lines, "")
		lines = append(lines, m.renderOption(0, "Automatic top-level (recommended)"))
		lines = append(lines, m.renderOption(1, "Rolling last-block fallback"))

	case stepAccent:
		lines = append(lines, m.styles.cardTitle.Render("Accent color"))
		lines = append(lines, "")
		for i, ac := range accentChoices {
			swatch := lipgloss.NewStyle().Foreground(lipgloss.Color(ac.hex)).Bold(true).Render("◧")
			lines = append(lines, m.renderOption(i, swatch+"  "+ac.name))
		}
		if m.res.NeedsLogin {
			lines = append(lines, "", m.styles.systemNote.Render("After setup, a browser window opens to sign in to "+m.preset.Name+"."))
		}
	}

	if m.errMsg != "" {
		lines = append(lines, "", m.styles.toolErr.Render("✗ "+m.errMsg))
	}

	footer := "↑/↓ move  ·  enter select  ·  esc back  ·  ctrl+c quit"
	if m.isTextStep() {
		footer = "enter continue  ·  esc back  ·  ctrl+c quit"
	}
	lines = append(lines, "", m.styles.systemNote.Render(footer))

	pad := lipgloss.NewStyle().Padding(0, 2).Render(strings.Join(lines, "\n"))
	v := tea.NewView(pad)
	v.AltScreen = true
	v.WindowTitle = "bitmask setup"
	return v
}

func (m setupModel) renderStepDots() string {
	labels := []string{"Provider", "Key", "Model", "Mode", "Effort"}
	active := m.stepIndex()
	parts := make([]string, len(labels))
	for i, lbl := range labels {
		if i == active {
			parts[i] = m.styles.stepDotOn.Render("● " + lbl)
		} else if i < active {
			parts[i] = m.styles.success.Render("✓ " + lbl)
		} else {
			parts[i] = m.styles.stepDotOff.Render("○ " + lbl)
		}
	}
	return strings.Join(parts, m.styles.systemNote.Render("  ·  "))
}

func (m setupModel) renderOption(idx int, text string) string {
	w := min(max(m.width-6, 30), 78)
	if idx == m.cursor {
		return m.styles.pickerActive.Width(w).Render("▸ " + text)
	}
	return m.styles.pickerItem.Width(w).Render("  " + text)
}
