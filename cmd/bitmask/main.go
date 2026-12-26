package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	bitmaskauth "github.com/xCaptaiN09/bitmask/internal/auth"
	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/crash"
	"github.com/xCaptaiN09/bitmask/internal/engine"
	"github.com/xCaptaiN09/bitmask/internal/eval"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/sandbox"
	"github.com/xCaptaiN09/bitmask/internal/session"
	"github.com/xCaptaiN09/bitmask/internal/tui"
	"github.com/xCaptaiN09/bitmask/internal/update"
)

func main() {
	sandbox.MaybeRunHelper()
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "bitmask: %v\n", err)
		os.Exit(1)
	}
}

// version is overridden at release build time via -ldflags.
var version = "0.2.0-dev"

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "serve":
			return cmdServe(args[1:])
		case "run":
			return cmdRun(args[1:])
		case "sessions":
			return cmdSessions(args[1:])
		case "eval":
			return cmdEval(args[1:])
		case "setup":
			return cmdSetup(args[1:])
		case "login":
			return cmdLogin(args[1:])
		case "logout":
			return cmdLogout(args[1:])
		case "auth":
			return cmdAuthStatus()
		case "update":
			return cmdUpdate()
		case "version", "--version", "-v":
			fmt.Println("bitmask " + version)
			return nil
		}
	}
	return cmdDefault(args)
}

type commonFlags struct {
	provider    string
	baseURL     string
	model       string
	mode        string
	effort      string
	sessionsDir string
	workDir     string
	yes         bool
	rolling     bool
}

func bindCommonFlags(fs *flag.FlagSet, base config.Config) *commonFlags {
	cf := &commonFlags{
		provider:    base.Provider,
		baseURL:     base.BaseURL,
		model:       base.Model,
		mode:        string(base.Mode),
		effort:      base.Effort,
		sessionsDir: base.SessionsDir,
		workDir:     base.WorkDir,
		yes:         base.AutoApprove,
		rolling:     base.UseRollingCacheControl,
	}
	fs.StringVar(&cf.provider, "provider", cf.provider, "provider (anthropic or openai)")
	fs.StringVar(&cf.baseURL, "base-url", cf.baseURL, "provider API base URL override")
	fs.StringVar(&cf.model, "model", cf.model, "model ID")
	fs.StringVar(&cf.mode, "mode", cf.mode, "toolset mode (frontier or guided)")
	fs.StringVar(&cf.effort, "effort", cf.effort, "reasoning effort (low, medium, high, max)")
	fs.StringVar(&cf.sessionsDir, "sessions-dir", cf.sessionsDir, "session storage directory")
	fs.StringVar(&cf.workDir, "workdir", cf.workDir, "workspace directory")
	fs.BoolVar(&cf.yes, "yes", cf.yes, "auto-approve bash commands (headless/eval)")
	fs.BoolVar(&cf.rolling, "rolling-cache", cf.rolling, "use rolling Anthropic cache_control fallback")
	return cf
}

func (cf *commonFlags) toConfig(fs *flag.FlagSet, base config.Config) (config.Config, error) {
	explicit := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		explicit[f.Name] = true
	})

	mode, err := config.ValidateMode(cf.mode)
	if err != nil {
		return config.Config{}, err
	}
	effort, err := config.ValidateEffort(cf.effort)
	if err != nil {
		return config.Config{}, err
	}
	newProv := strings.ToLower(strings.TrimSpace(cf.provider))
	if newProv != base.Provider {
		// Do not leak API keys, base URLs, model IDs, or relay flags from another provider's config.
		base.APIKey = strings.TrimSpace(os.Getenv("BITMASK_API_KEY"))
		base.APIKeyEnv = ""
		preset := config.PresetByID(newProv)
		if preset != nil {
			newProv = preset.Provider
			base.APIKeyEnv = preset.EnvVar
		}
		if !explicit["base-url"] {
			switch {
			case preset != nil && preset.NeedsURL:
				// custom relay keeps the saved endpoint
			case preset != nil:
				cf.baseURL = preset.BaseURL
			default:
				cf.baseURL = strings.TrimSpace(os.Getenv("BITMASK_BASE_URL"))
			}
		}
		if !explicit["model"] {
			cf.model = strings.TrimSpace(os.Getenv("BITMASK_MODEL"))
			if cf.model == "" {
				id := config.PresetIDFor(config.Config{Provider: newProv, BaseURL: strings.TrimSpace(cf.baseURL)})
				if last, _, _ := config.LoadLast(base.LastPath); last.Models[id] != "" {
					cf.model = last.Models[id]
				}
			}
			if cf.model == "" && preset != nil {
				cf.model = preset.DefaultModel
			}
			if cf.model == "" {
				cf.model = config.DefaultModel(newProv)
			}
		}
		if !explicit["effort"] {
			id := config.PresetIDFor(config.Config{Provider: newProv, BaseURL: strings.TrimSpace(cf.baseURL)})
			cf.effort = config.DefaultEffort
			if last, _, _ := config.LoadLast(base.LastPath); last.Efforts[id] != "" {
				if valid, err := config.ValidateEffort(last.Efforts[id]); err == nil {
					cf.effort = valid
				}
			}
		}
		if !explicit["rolling-cache"] {
			cf.rolling = false
		}
	}
	base.Provider = newProv
	base.BaseURL = strings.TrimSpace(cf.baseURL)
	base.Model = strings.TrimSpace(cf.model)
	base.Mode = mode
	base.Effort = effort
	base.SessionsDir = strings.TrimSpace(cf.sessionsDir)
	base.WorkDir = strings.TrimSpace(cf.workDir)
	base.AutoApprove = cf.yes
	base.UseRollingCacheControl = cf.rolling
	// Explicit flags are deliberate choices: remember them for the next launch.
	if base.LastPath != "" && (explicit["provider"] || explicit["model"] || explicit["effort"] || explicit["mode"]) {
		id := config.PresetIDFor(base)
		selModel, selEffort, selMode := "", "", ""
		if explicit["provider"] || explicit["model"] {
			selModel = base.Model
		}
		if explicit["provider"] || explicit["effort"] {
			selEffort = base.Effort
		}
		if explicit["mode"] {
			selMode = string(base.Mode)
		}
		_ = config.RememberSelection(base.LastPath, id, selModel, selEffort, selMode)
	}
	return base, nil
}

func cmdServe(args []string) error {
	base, err := config.Load("")
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cf := bindCommonFlags(fs, base)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := cf.toConfig(fs, base)
	if err != nil {
		return err
	}
	eng, err := engine.New(engine.Options{Config: cfg})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return engine.NewServer(eng).Serve(ctx, os.Stdin, os.Stdout)
}

func cmdSessions(args []string) error {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	base := config.LoadFromEnv()
	sessionsDir := fs.String("sessions-dir", base.SessionsDir, "session storage directory")
	workDir := fs.String("workdir", base.WorkDir, "repository path filter")
	all := fs.Bool("all", false, "list sessions across all repositories")
	if err := fs.Parse(args); err != nil {
		return err
	}

	store := session.NewStore(*sessionsDir)
	repoFilter := *workDir
	if *all {
		repoFilter = ""
	}
	list, err := store.List(repoFilter)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("no saved sessions")
		return nil
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "SESSION\tMODE\tMODEL\tTURNS\tCOST\tUPDATED\tTITLE")
	for _, m := range list {
		title := m.Title
		if title == "" {
			title = "(empty)"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t$%.4f\t%s\t%s\n",
			m.SessionID, m.Mode, m.Model, m.Turns, m.CostUSD, fmtShortTime(m.UpdatedAt), title)
	}
	return tw.Flush()
}

func fmtShortTime(raw string) string {
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts.UTC().Format("2006-01-02 15:04")
	}
	if len(raw) > 16 {
		return raw[:16]
	}
	return raw
}

func cmdEval(args []string) error {
	base, err := config.Load("")
	if err != nil {
		return err
	}
	base.LastPath = "" // eval runs never touch the user's last-used defaults
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	providerName := fs.String("provider", base.Provider, "provider (anthropic or openai)")
	baseURL := fs.String("base-url", base.BaseURL, "provider API base URL override")
	model := fs.String("model", base.Model, "model ID")
	effort := fs.String("effort", base.Effort, "reasoning effort (low, medium, high, max)")
	rolling := fs.Bool("rolling-cache", base.UseRollingCacheControl, "use rolling Anthropic cache_control fallback")
	tasksDir := fs.String("tasks", "testdata/eval", "directory containing golden task folders")
	evalMode := fs.String("mode", eval.ModeReplay, "eval mode (replay or live)")
	record := fs.Bool("record", false, "write recorded cassette.ndjson in live mode")
	asJSON := fs.Bool("json", false, "output report as JSON")
	maxCost := fs.Float64("max-cost", 0, "fail if total cost USD exceeds limit (0 disables)")
	minCacheHit := fs.Float64("min-cache-hit", -1, "fail if aggregate cache-hit ratio (0..1) is below limit (<0 disables)")
	maxWasted := fs.Float64("max-wasted-ratio", -1, "fail if aggregate wasted-token ratio (0..1) exceeds limit (<0 disables)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	explicit := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		explicit[f.Name] = true
	})
	validEffort, err := config.ValidateEffort(*effort)
	if err != nil {
		return err
	}
	newProv := strings.ToLower(strings.TrimSpace(*providerName))
	if newProv != base.Provider {
		base.APIKey = strings.TrimSpace(os.Getenv("BITMASK_API_KEY"))
		base.APIKeyEnv = ""
		if !explicit["base-url"] {
			*baseURL = strings.TrimSpace(os.Getenv("BITMASK_BASE_URL"))
		}
		if !explicit["model"] {
			*model = config.DefaultModel(newProv)
		}
		if !explicit["rolling-cache"] {
			*rolling = false
		}
	}
	base.Provider = newProv
	base.BaseURL = strings.TrimSpace(*baseURL)
	base.Model = strings.TrimSpace(*model)
	base.Effort = validEffort
	base.UseRollingCacheControl = *rolling

	report, err := eval.Run(context.Background(), eval.Config{
		TasksDir:       *tasksDir,
		Mode:           *evalMode,
		Record:         *record,
		BaseConfig:     base,
		MaxCostUSD:     *maxCost,
		MinCacheHit:    *minCacheHit,
		MaxWastedRatio: *maxWasted,
	})
	if err != nil {
		return err
	}

	if *asJSON {
		raw, err := eval.FormatJSON(report)
		if err != nil {
			return err
		}
		_, _ = os.Stdout.Write(raw)
	} else {
		_, _ = os.Stdout.WriteString(eval.FormatTable(report))
	}
	if !report.OK {
		return errors.New("eval gates failed")
	}
	return nil
}

func cmdRun(args []string) error {
	base, err := config.Load("")
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cf := bindCommonFlags(fs, base)
	cont := fs.Bool("continue", false, "resume latest session in current repo")
	resumeID := fs.String("resume", "", "resume session by ID")
	printMode := fs.Bool("p", false, "print mode (headless, same as run)")
	outputFormat := fs.String("output-format", "text", "output format: text, json, stream-json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	_ = printMode
	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if prompt == "" || prompt == "-" {
		if !term.IsTerminal(os.Stdin.Fd()) {
			raw, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			prompt = strings.TrimSpace(string(raw))
		}
	}
	if prompt == "" {
		return errors.New("usage: bitmask run [flags] <prompt> (or pipe prompt via stdin)")
	}
	cfg, err := cf.toConfig(fs, base)
	if err != nil {
		return err
	}
	return runHeadless(cfg, *cont, *resumeID, prompt, *outputFormat)
}

func runInteractiveSetup(cfgPath string) (cancelled bool, err error) {
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		_, err = config.RunSetup(config.SetupOptions{
			In:         os.Stdin,
			Out:        os.Stdout,
			ConfigPath: cfgPath,
		})
		return false, err
	}
	src := config.Presets()
	presets := make([]tui.SetupPreset, len(src))
	for i, p := range src {
		presets[i] = tui.SetupPreset{
			ID:           p.ID,
			Name:         p.Name,
			Tag:          p.Tag,
			Description:  p.Description,
			Provider:     p.Provider,
			BaseURL:      p.BaseURL,
			EnvVar:       p.EnvVar,
			NoKey:        p.NoKey,
			NeedsURL:     p.NeedsURL,
			AskRolling:   p.AskRolling,
			OAuth:        p.OAuth,
			Group:        p.Group,
			Models:       p.Models,
			DefaultModel: p.DefaultModel,
		}
	}
	res, cancelled, err := tui.RunSetup(tui.SetupConfig{
		ConfigPath: cfgPath,
		Presets:    presets,
		Save: func(res tui.SetupResult) error {
			if err := config.SaveFile(cfgPath, config.FileConfig{
				Provider:               res.Provider,
				BaseURL:                res.BaseURL,
				APIKey:                 res.APIKey,
				APIKeyEnv:              res.APIKeyEnv,
				Model:                  res.Model,
				Mode:                   res.Mode,
				Effort:                 res.Effort,
				UseRollingCacheControl: res.UseRollingCacheControl,
				Accent:                 res.Accent,
			}); err != nil {
				return err
			}
			// The wizard's choice outranks any stale last-used selection.
			id := config.PresetIDFor(config.Config{Provider: res.Provider, BaseURL: res.BaseURL})
			return config.RememberSelection(config.DefaultLastPath(), id, res.Model, res.Effort, res.Mode)
		},
	})
	if err != nil || cancelled {
		return cancelled, err
	}
	if res.NeedsLogin {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		switch res.Provider {
		case "codex":
			_, err = bitmaskauth.LoginCodex(ctx, true)
		case "antigravity":
			_, err = bitmaskauth.LoginAntigravity(ctx, true)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "login failed: %v\nrun: bitmask login %s\n", err, res.Provider)
			return false, nil // config saved; user can retry login later
		}
		fmt.Println("Login complete.")
	}
	return false, nil
}

func cmdSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	cfgPath := fs.String("config", config.DefaultConfigPath(), "config file path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	_, err := runInteractiveSetup(*cfgPath)
	return err
}

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	noBrowser := fs.Bool("no-browser", false, "print the URL instead of opening a browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	target := "codex"
	if fs.NArg() > 0 {
		target = strings.ToLower(fs.Arg(0))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var cred bitmaskauth.Credential
	var err error
	switch target {
	case "codex", "chatgpt", "openai":
		cred, err = bitmaskauth.LoginCodex(ctx, !*noBrowser)
	case "antigravity", "google":
		cred, err = bitmaskauth.LoginAntigravity(ctx, !*noBrowser)
	default:
		return fmt.Errorf("unknown login target %q (expected codex or antigravity)", target)
	}
	if err != nil {
		return err
	}
	who := cred.Email
	if who == "" {
		who = "account"
	}
	fmt.Printf("Logged in to %s as %s\n", target, who)
	if cred.ProjectID != "" {
		fmt.Printf("Code Assist project: %s\n", cred.ProjectID)
	}
	fmt.Printf("Start with: bitmask --provider %s\n", target)
	return nil
}

func cmdLogout(args []string) error {
	target := "codex"
	if len(args) > 0 {
		target = strings.ToLower(args[0])
	}
	if err := bitmaskauth.Delete(target); err != nil {
		return err
	}
	fmt.Printf("Logged out of %s\n", target)
	return nil
}

func cmdAuthStatus() error {
	s, err := bitmaskauth.Load()
	if err != nil {
		return err
	}
	if len(s.Providers) == 0 {
		fmt.Println("no subscription logins (bitmask login codex | bitmask login antigravity)")
		return nil
	}
	for name, c := range s.Providers {
		state := "valid"
		if !c.Valid() {
			state = "expired (auto-refreshes on next use)"
		}
		who := c.Email
		if who == "" {
			who = c.AccountID
		}
		fmt.Printf("%-12s %s  %s\n", name, state, who)
	}
	return nil
}

func cmdUpdate() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Println("checking for updates...")
	tag, err := update.Self(ctx, version)
	if err != nil {
		return err
	}
	if strings.TrimPrefix(tag, "v") == strings.TrimPrefix(version, "v") {
		fmt.Println("already up to date (" + version + ")")
		return nil
	}
	fmt.Println("updated to " + tag + " — restart bitmask")
	return nil
}

func cmdDefault(args []string) error {
	base, err := config.Load("")
	if err != nil {
		return err
	}
	if len(args) == 0 && config.NeedsSetup(base.ConfigExists) && term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) {
		cancelled, err := runInteractiveSetup(base.ConfigPath)
		if err != nil {
			return err
		}
		if cancelled {
			return nil
		}
		base, err = config.Load(base.ConfigPath)
		if err != nil {
			return err
		}
	}

	fs := flag.NewFlagSet("bitmask", flag.ContinueOnError)
	cf := bindCommonFlags(fs, base)
	cont := fs.Bool("continue", false, "resume latest session in current repo")
	resumeID := fs.String("resume", "", "resume session by ID")
	printMode := fs.Bool("p", false, "print mode: run one prompt headlessly and exit")
	outputFormat := fs.String("output-format", "text", "output format: text, json, stream-json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := cf.toConfig(fs, base)
	if err != nil {
		return err
	}
	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if (prompt == "" || prompt == "-") && (*printMode || !term.IsTerminal(os.Stdin.Fd())) {
		if !term.IsTerminal(os.Stdin.Fd()) {
			raw, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			prompt = strings.TrimSpace(string(raw))
		}
	}
	if prompt != "" && prompt != "-" {
		return runHeadless(cfg, *cont, *resumeID, prompt, *outputFormat)
	}

	return runTUI(cfg, *cont, *resumeID)
}

func runTUI(cfg config.Config, cont bool, resumeID string) (err error) {
	// Capture stderr (runtime panics, fatal errors) into a durable crash log
	// and recover top-level panics so the terminal is always restored and the
	// user is told where the report lives.
	stopStderr := crash.RedirectStderr()
	defer func() {
		if r := recover(); r != nil {
			path := crash.Capture(r, "tui top-level provider="+cfg.Provider+" model="+cfg.Model)
			if p := stopStderr(); p != "" && path == "" {
				path = p
			}
			if path != "" {
				fmt.Fprintf(os.Stdout, "bitmask: internal crash — log saved: %s\n", path)
			}
			err = fmt.Errorf("internal crash: %v", r)
			return
		}
		if p := stopStderr(); p != "" {
			fmt.Fprintf(os.Stdout, "bitmask: crash log saved: %s\n", p)
		}
	}()

	store := session.NewStore(cfg.SessionsDir)
	if cont && resumeID == "" {
		meta, ok, err := store.LatestForRepo(cfg.WorkDir)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("no saved session found for %s", cfg.WorkDir)
		}
		resumeID = meta.SessionID
	}

	eng, err := engine.New(engine.Options{Config: cfg, Store: store})
	if err != nil {
		return err
	}

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srvDone := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				path := crash.Capture(r, "engine server")
				srvDone <- fmt.Errorf("server crash: %v (crash log: %s)", r, path)
			}
			_ = s2cW.Close()
		}()
		srvDone <- engine.NewServer(eng).Serve(ctx, c2sR, s2cW)
	}()

	events := make(chan protocol.Message, 512)
	client := engine.NewClient(s2cR, c2sW, func(msg protocol.Message) {
		select {
		case events <- msg:
		default:
		}
	})

	var snap protocol.SessionSnapshot
	if resumeID != "" {
		snap, err = client.ResumeSession(ctx, resumeID)
	} else {
		snap, err = client.StartSession(ctx, protocol.SessionStartParams{
			Mode:     cfg.Mode,
			Model:    cfg.Model,
			Effort:   cfg.Effort,
			RepoPath: cfg.WorkDir,
		})
	}
	if err != nil {
		_ = c2sW.Close()
		<-srvDone
		return err
	}

	m := tui.New(tui.Config{
		Client:       client,
		InitialSnap:  snap,
		Events:       events,
		DefaultMode:  cfg.Mode,
		DefaultModel: cfg.Model,
		RepoPath:     cfg.WorkDir,
		Accent:       cfg.Accent,
		ShowThinking: cfg.ShowThinking,
	})
	finalModel, runErr := tea.NewProgram(m).Run()

	_ = client.Shutdown(context.Background())
	_ = c2sW.Close()
	cancel()
	<-srvDone
	close(events)
	if runErr != nil {
		return runErr
	}
	if tm, ok := finalModel.(tui.Model); ok && tm.RequestedSetup {
		cancelled, err := runInteractiveSetup(cfg.ConfigPath)
		if err != nil {
			return err
		}
		if cancelled {
			return nil
		}
		nextCfg, err := config.Load(cfg.ConfigPath)
		if err != nil {
			return err
		}
		return runTUI(nextCfg, false, "")
	}
	if tm, ok := finalModel.(tui.Model); ok {
		if id := tm.SessionID(); id != "" {
			fmt.Printf("resume: bitmask --resume %s\n", id)
		}
	}
	return nil
}

func runHeadless(cfg config.Config, cont bool, resumeID, prompt, outputFormat string) error {
	switch outputFormat {
	case "text", "json", "stream-json":
	default:
		return fmt.Errorf("invalid --output-format %q (expected text, json, stream-json)", outputFormat)
	}
	store := session.NewStore(cfg.SessionsDir)
	if cont && resumeID == "" {
		meta, ok, err := store.LatestForRepo(cfg.WorkDir)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("no saved session found for %s", cfg.WorkDir)
		}
		resumeID = meta.SessionID
	}

	eng, err := engine.New(engine.Options{Config: cfg, Store: store})
	if err != nil {
		return err
	}

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srvDone := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				path := crash.Capture(r, "engine server")
				srvDone <- fmt.Errorf("server crash: %v (crash log: %s)", r, path)
			}
			_ = s2cW.Close()
		}()
		srvDone <- engine.NewServer(eng).Serve(ctx, c2sR, s2cW)
	}()

	turnDone := make(chan protocol.TurnDoneNotification, 1)
	var textBuf strings.Builder
	var client *engine.Client
	client = engine.NewClient(s2cR, c2sW, func(msg protocol.Message) {
		if outputFormat == "stream-json" && msg.Method != "" {
			if raw, err := protocol.MarshalJSON(msg); err == nil {
				_, _ = os.Stdout.Write(raw)
				_, _ = os.Stdout.WriteString("\n")
			}
		}
		switch msg.Method {
		case protocol.NotifyStream:
			var sn protocol.StreamNotification
			if json.Unmarshal(msg.Params, &sn) == nil && sn.Type == "text_delta" {
				textBuf.WriteString(sn.Text)
				if outputFormat == "text" {
					_, _ = os.Stdout.WriteString(sn.Text)
				}
			}
		case protocol.NotifyApprovalRequest:
			var ar protocol.ApprovalRequestNotification
			if json.Unmarshal(msg.Params, &ar) == nil {
				// Respond asynchronously so Client's readLoop never deadlocks waiting for the RPC reply.
				crash.Go("headless approval respond", func() {
					_ = client.RespondApproval(ctx, ar.RequestID, false, false)
				})
			}
		case protocol.NotifyTurnDone:
			var td protocol.TurnDoneNotification
			if json.Unmarshal(msg.Params, &td) == nil {
				select {
				case turnDone <- td:
				default:
				}
			}
		}
	})

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	var sigOnce sync.Once
	crash.Go("headless signal handler", func() {
		for range sigCh {
			first := false
			sigOnce.Do(func() { first = true })
			if first {
				_ = client.CancelTurn(context.Background())
			} else {
				cancel()
				return
			}
		}
	})

	var snap protocol.SessionSnapshot
	if resumeID != "" {
		snap, err = client.ResumeSession(ctx, resumeID)
	} else {
		snap, err = client.StartSession(ctx, protocol.SessionStartParams{
			Mode:     cfg.Mode,
			Model:    cfg.Model,
			Effort:   cfg.Effort,
			RepoPath: cfg.WorkDir,
		})
	}
	if err != nil {
		_ = c2sW.Close()
		<-srvDone
		return err
	}

	if _, err := client.SubmitTurn(ctx, prompt); err != nil {
		_ = c2sW.Close()
		<-srvDone
		return err
	}

	td := <-turnDone
	_ = client.Shutdown(context.Background())
	_ = c2sW.Close()
	<-srvDone

	switch outputFormat {
	case "json":
		out := headlessResult{
			SessionID:  snap.SessionID,
			Model:      snap.Model,
			Mode:       string(snap.Mode),
			Text:       textBuf.String(),
			StopReason: td.StopReason,
			Cancelled:  td.Cancelled,
			Error:      td.Error,
			CostUSD:    td.Cost.CostUSD,
			Turns:      td.Cost.Turns,
			CacheHit:   td.Cost.CacheHitRatio,
		}
		raw, err := protocol.MarshalJSON(out)
		if err != nil {
			return err
		}
		_, _ = os.Stdout.Write(raw)
		_, _ = os.Stdout.WriteString("\n")
	case "text":
		fmt.Println()
		fmt.Fprintf(os.Stderr, "[session=%s mode=%s model=%s effort=%s cache=%s hit=%.0f%% ctx=%d/%d cost=$%.4f]\n",
			snap.SessionID, snap.Mode, snap.Model, snap.Effort, td.Cost.CacheState, td.Cost.CacheHitRatio*100,
			td.Cost.LastPromptTokens, td.Cost.ContextWindow, td.Cost.CostUSD)
	}
	if td.Error != "" {
		return errors.New(td.Error)
	}
	return nil
}

// headlessResult is the single JSON object emitted by --output-format json.
type headlessResult struct {
	SessionID  string  `json:"session_id"`
	Model      string  `json:"model"`
	Mode       string  `json:"mode"`
	Text       string  `json:"text"`
	StopReason string  `json:"stop_reason,omitempty"`
	Cancelled  bool    `json:"cancelled,omitempty"`
	Error      string  `json:"error,omitempty"`
	CostUSD    float64 `json:"cost_usd"`
	Turns      int     `json:"turns"`
	CacheHit   float64 `json:"cache_hit_ratio"`
}
