package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/term"
)

// SetupOptions configures the interactive first-run setup wizard.
type SetupOptions struct {
	In         io.Reader
	Out        io.Writer
	ConfigPath string
	ReadSecret func() (string, error)
}

// NeedsSetup reports whether interactive first-run setup should run.
func NeedsSetup(configExists bool) bool {
	if configExists {
		return false
	}
	for _, env := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "DEEPSEEK_API_KEY", "OPENROUTER_API_KEY", "BITMASK_API_KEY", "BITMASK_BASE_URL"} {
		if strings.TrimSpace(os.Getenv(env)) != "" {
			return false
		}
	}
	return true
}

// RunSetup prompts the user through provider, endpoint, auth, model, mode, and
// effort choices, then persists FileConfig atomically with 0600 permissions.
func RunSetup(opts SetupOptions) (FileConfig, error) {
	in := opts.In
	if in == nil {
		in = os.Stdin
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	cfgPath := opts.ConfigPath
	if strings.TrimSpace(cfgPath) == "" {
		cfgPath = DefaultConfigPath()
	}

	br := bufio.NewReader(in)
	readLine := func(prompt, def string) (string, error) {
		if def != "" {
			_, _ = fmt.Fprintf(out, "%s [%s]: ", prompt, def)
		} else {
			_, _ = fmt.Fprintf(out, "%s: ", prompt)
		}
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		val := strings.TrimSpace(line)
		if val == "" {
			return def, nil
		}
		return val, nil
	}
	readSecret := opts.ReadSecret
	if readSecret == nil {
		if f, ok := in.(*os.File); ok && term.IsTerminal(f.Fd()) {
			readSecret = func() (string, error) {
				b, err := term.ReadPassword(f.Fd())
				_, _ = fmt.Fprintln(out)
				return strings.TrimSpace(string(b)), err
			}
		} else {
			readSecret = func() (string, error) {
				line, err := br.ReadString('\n')
				if err != nil && err != io.EOF {
					return "", err
				}
				return strings.TrimSpace(line), nil
			}
		}
	}

	_, _ = fmt.Fprintf(out, "bitmask setup  (config: %s)\n\n", cfgPath)
	_, _ = fmt.Fprintln(out, "Provider:")
	_, _ = fmt.Fprintln(out, "  1) Anthropic (API / compatible relay)")
	_, _ = fmt.Fprintln(out, "  2) OpenAI (API / compatible relay)")
	_, _ = fmt.Fprintln(out, "  3) Local / Ollama (OpenAI-compatible, no key)")
	_, _ = fmt.Fprintln(out, "  4) Gemini (Google AI Studio API key)")
	_, _ = fmt.Fprintln(out, "  5) ChatGPT / Codex subscription (browser login)")
	_, _ = fmt.Fprintln(out, "  6) Google Antigravity subscription (browser login)")

	choice, err := readLine("Choice", "1")
	if err != nil {
		return FileConfig{}, err
	}

	var fc FileConfig
	oauthLogin := ""
	switch strings.ToLower(choice) {
	case "1", "anthropic":
		fc.Provider = "anthropic"
		baseURL, err := readLine("Base URL (blank for api.anthropic.com)", "")
		if err != nil {
			return FileConfig{}, err
		}
		fc.BaseURL = baseURL
		if err := configureAuth(&fc, "ANTHROPIC_API_KEY", out, readLine, readSecret); err != nil {
			return FileConfig{}, err
		}
		if fc.BaseURL != "" {
			rolling, err := readLine("Use rolling cache_control fallback for relay/Bedrock? (y/N)", "n")
			if err != nil {
				return FileConfig{}, err
			}
			fc.UseRollingCacheControl = strings.HasPrefix(strings.ToLower(rolling), "y")
		}

	case "2", "openai":
		fc.Provider = "openai"
		baseURL, err := readLine("Base URL (blank for api.openai.com)", "")
		if err != nil {
			return FileConfig{}, err
		}
		fc.BaseURL = baseURL
		if err := configureAuth(&fc, "OPENAI_API_KEY", out, readLine, readSecret); err != nil {
			return FileConfig{}, err
		}

	case "3", "ollama", "local":
		fc.Provider = "openai"
		baseURL, err := readLine("Base URL", "http://localhost:11434/v1")
		if err != nil {
			return FileConfig{}, err
		}
		fc.BaseURL = baseURL

	case "4", "gemini":
		fc.Provider = "gemini"
		if err := configureAuth(&fc, "GEMINI_API_KEY", out, readLine, readSecret); err != nil {
			return FileConfig{}, err
		}

	case "5", "codex", "chatgpt":
		fc.Provider = "codex"
		oauthLogin = "codex"

	case "6", "antigravity", "google":
		fc.Provider = "antigravity"
		oauthLogin = "antigravity"

	default:
		return FileConfig{}, fmt.Errorf("invalid provider choice %q", choice)
	}

	defaultModel := DefaultModel(fc.Provider)
	if choice == "3" || strings.EqualFold(choice, "ollama") || strings.EqualFold(choice, "local") {
		defaultModel = "qwen2.5-coder"
	}
	model, err := readLine("Model ID", defaultModel)
	if err != nil {
		return FileConfig{}, err
	}
	fc.Model = model

	_, _ = fmt.Fprintln(out, "\nToolset mode (thread-locked):")
	_, _ = fmt.Fprintln(out, "  1) guided   (bash, read, edit, write + invoke)")
	_, _ = fmt.Fprintln(out, "  2) frontier (bash + invoke)")
	modeChoice, err := readLine("Mode", "1")
	if err != nil {
		return FileConfig{}, err
	}
	switch strings.ToLower(modeChoice) {
	case "2", "frontier":
		fc.Mode = "frontier"
	default:
		fc.Mode = "guided"
	}

	effort, err := readLine("Default effort (low, medium, high, max)", DefaultEffort)
	if err != nil {
		return FileConfig{}, err
	}
	validEffort, err := ValidateEffort(effort)
	if err != nil {
		return FileConfig{}, err
	}
	fc.Effort = validEffort

	if err := SaveFile(cfgPath, fc); err != nil {
		return FileConfig{}, err
	}
	// The wizard's choice outranks any stale last-used selection.
	id := PresetIDFor(Config{Provider: fc.Provider, BaseURL: fc.BaseURL})
	_ = RememberSelection(DefaultLastPath(), id, fc.Model, fc.Effort, fc.Mode)

	authDesc := "none"
	switch {
	case fc.APIKey != "":
		authDesc = "saved key (0600)"
	case fc.APIKeyEnv != "":
		authDesc = "env:" + fc.APIKeyEnv
	}
	_, _ = fmt.Fprintf(out, "\nsaved %s (provider=%s model=%s mode=%s effort=%s auth=%s)\n",
		cfgPath, fc.Provider, fc.Model, fc.Mode, fc.Effort, authDesc)
	if oauthLogin != "" {
		_, _ = fmt.Fprintf(out, "next: bitmask login %s   (opens a browser to sign in)\n", oauthLogin)
	}
	return fc, nil
}

func configureAuth(fc *FileConfig, defaultEnv string, out io.Writer, readLine func(string, string) (string, error), readSecret func() (string, error)) error {
	if strings.TrimSpace(os.Getenv(defaultEnv)) != "" {
		_, _ = fmt.Fprintf(out, "Detected %s in environment; using it by default.\n", defaultEnv)
		fc.APIKeyEnv = defaultEnv
		return nil
	}
	_, _ = fmt.Fprintf(out, "API key (hidden; leave blank to read from env %s): ", defaultEnv)
	secret, err := readSecret()
	if err != nil && err != io.EOF {
		return err
	}
	if secret != "" {
		fc.APIKey = secret
		return nil
	}
	envName, err := readLine("Env var name", defaultEnv)
	if err != nil {
		return err
	}
	fc.APIKeyEnv = envName
	return nil
}
