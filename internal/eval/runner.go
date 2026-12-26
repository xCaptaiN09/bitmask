package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/crash"
	"github.com/xCaptaiN09/bitmask/internal/engine"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
	"github.com/xCaptaiN09/bitmask/internal/tools"
)

const (
	// ModeReplay executes cassettes offline with real tools and oracle checks.
	ModeReplay = "replay"
	// ModeLive executes against a real configured provider.
	ModeLive = "live"

	oracleTimeout = 60 * time.Second
)

// Config controls an eval run and optional CI regression thresholds.
type Config struct {
	TasksDir        string
	Mode            string
	Record          bool
	BaseConfig      config.Config
	MaxCostUSD      float64 // 0 disables gate
	MinCacheHit     float64 // < 0 disables gate
	MaxWastedRatio  float64 // < 0 disables gate
	ProviderFactory func(config.Config) (provider.Provider, error)
}

// TaskResult stores metrics and checks for one golden task.
type TaskResult struct {
	ID               string       `json:"id"`
	Mode             session.Mode `json:"mode"`
	Passed           bool         `json:"passed"`
	PrefixOK         bool         `json:"prefix_ok"`
	Turns            int          `json:"turns"`
	CostUSD          float64      `json:"cost_usd"`
	CacheHitRatio    float64      `json:"cache_hit_ratio"`
	WastedTokenRatio float64      `json:"wasted_token_ratio"`
	TotalTokens      int          `json:"total_tokens"`
	WastedTokens     int          `json:"wasted_tokens"`
	DurationMS       int64        `json:"duration_ms"`
	OracleOutput     string       `json:"oracle_output,omitempty"`
	Error            string       `json:"error,omitempty"`
	RecordedPath     string       `json:"recorded_path,omitempty"`
}

// Report aggregates all task outcomes and CI gate status.
type Report struct {
	Mode             string       `json:"mode"`
	Tasks            []TaskResult `json:"tasks"`
	Passed           int          `json:"passed"`
	Failed           int          `json:"failed"`
	PrefixFailures   int          `json:"prefix_failures"`
	TotalCostUSD     float64      `json:"total_cost_usd"`
	AvgTurns         float64      `json:"avg_turns"`
	CacheHitRatio    float64      `json:"cache_hit_ratio"`
	WastedTokenRatio float64      `json:"wasted_token_ratio"`
	GateFailures     []string     `json:"gate_failures,omitempty"`
	OK               bool         `json:"ok"`
}

// Run loads golden tasks under cfg.TasksDir, executes each inside an isolated
// temp workspace via engine.Client, verifies prefix integrity and oracles, and
// evaluates optional regression gates.
func Run(ctx context.Context, cfg Config) (Report, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = ModeReplay
	}
	if mode != ModeReplay && mode != ModeLive {
		return Report{}, fmt.Errorf("invalid eval mode %q (expected replay or live)", cfg.Mode)
	}

	tasks, err := LoadTasks(cfg.TasksDir)
	if err != nil {
		return Report{}, err
	}

	report := Report{Mode: mode, Tasks: make([]TaskResult, 0, len(tasks))}
	totalPromptAll := 0
	totalCacheReadAll := 0
	totalTokensAll := 0
	totalWastedAll := 0
	totalTurnsAll := 0

	for _, task := range tasks {
		res, promptTok, cacheReadTok := runTask(ctx, cfg, mode, task)
		report.Tasks = append(report.Tasks, res)
		if res.Passed {
			report.Passed++
		} else {
			report.Failed++
		}
		if !res.PrefixOK {
			report.PrefixFailures++
		}
		report.TotalCostUSD += res.CostUSD
		totalTurnsAll += res.Turns
		totalPromptAll += promptTok
		totalCacheReadAll += cacheReadTok
		totalTokensAll += res.TotalTokens
		totalWastedAll += res.WastedTokens
	}

	if len(report.Tasks) > 0 {
		report.AvgTurns = float64(totalTurnsAll) / float64(len(report.Tasks))
	}
	if totalPromptAll > 0 {
		report.CacheHitRatio = float64(totalCacheReadAll) / float64(totalPromptAll)
	}
	if totalTokensAll > 0 {
		report.WastedTokenRatio = float64(totalWastedAll) / float64(totalTokensAll)
	}

	if report.Failed > 0 {
		report.GateFailures = append(report.GateFailures, fmt.Sprintf("%d task(s) failed oracle or runtime", report.Failed))
	}
	if report.PrefixFailures > 0 {
		report.GateFailures = append(report.GateFailures, fmt.Sprintf("%d task(s) broke byte-exact prefix invariant", report.PrefixFailures))
	}
	if cfg.MaxCostUSD > 0 && report.TotalCostUSD > cfg.MaxCostUSD {
		report.GateFailures = append(report.GateFailures, fmt.Sprintf("total cost $%.4f exceeds --max-cost $%.4f", report.TotalCostUSD, cfg.MaxCostUSD))
	}
	if cfg.MinCacheHit >= 0 && report.CacheHitRatio < cfg.MinCacheHit {
		report.GateFailures = append(report.GateFailures, fmt.Sprintf("cache-hit %.1f%% below --min-cache-hit %.1f%%", report.CacheHitRatio*100, cfg.MinCacheHit*100))
	}
	if cfg.MaxWastedRatio >= 0 && report.WastedTokenRatio > cfg.MaxWastedRatio {
		report.GateFailures = append(report.GateFailures, fmt.Sprintf("wasted-token ratio %.1f%% exceeds --max-wasted-ratio %.1f%%", report.WastedTokenRatio*100, cfg.MaxWastedRatio*100))
	}
	report.OK = len(report.GateFailures) == 0
	return report, nil
}

func runTask(ctx context.Context, cfg Config, mode string, task Task) (res TaskResult, promptTokens, cacheReadTokens int) {
	start := time.Now()
	res = TaskResult{ID: task.ID, Mode: task.Mode}
	defer func() { res.DurationMS = time.Since(start).Milliseconds() }()

	workDir, err := os.MkdirTemp("", "bitmask-eval-"+task.ID+"-*")
	if err != nil {
		res.Error = fmt.Sprintf("create temp workdir: %v", err)
		return
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	if err := copyDir(task.RepoPath(), workDir); err != nil {
		res.Error = fmt.Sprintf("copy fixture repo: %v", err)
		return
	}

	sessDir, err := os.MkdirTemp("", "bitmask-eval-sess-"+task.ID+"-*")
	if err != nil {
		res.Error = fmt.Sprintf("create temp sessions dir: %v", err)
		return
	}
	defer func() { _ = os.RemoveAll(sessDir) }()

	runCfg := cfg.BaseConfig
	runCfg.WorkDir = workDir
	runCfg.SessionsDir = sessDir
	runCfg.Mode = task.Mode
	runCfg.AutoApprove = true
	if task.Provider != "" {
		runCfg.Provider = task.Provider
	}
	if task.Model != "" {
		runCfg.Model = task.Model
	}

	var prov provider.Provider
	var interceptor engine.ToolInterceptor
	switch mode {
	case ModeReplay:
		cassette, err := LoadCassette(task.CassettePath())
		if err != nil {
			res.Error = err.Error()
			return
		}
		prov = NewReplayProvider(cassette)
		interceptor = cassette.VolatileInterceptor
	case ModeLive:
		if cfg.ProviderFactory != nil {
			prov, err = cfg.ProviderFactory(runCfg)
		} else {
			prov, err = config.BuildProvider(runCfg)
		}
		if err != nil {
			res.Error = fmt.Sprintf("build provider: %v", err)
			return
		}
	}

	store := session.NewStore(sessDir)
	eng, err := engine.New(engine.Options{
		Config:          runCfg,
		Store:           store,
		Provider:        prov,
		Approver:        tools.AutoApprover{},
		ToolInterceptor: interceptor,
	})
	if err != nil {
		res.Error = fmt.Sprintf("engine init: %v", err)
		return
	}

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	srvDone := make(chan struct{})
	crash.Go("eval server", func() {
		defer close(srvDone)
		_ = engine.NewServer(eng).Serve(ctx, c2sR, s2cW)
		_ = s2cW.Close()
	})

	turnDoneCh := make(chan protocol.TurnDoneNotification, 1)
	client := engine.NewClient(s2cR, c2sW, func(msg protocol.Message) {
		if msg.Method == protocol.NotifyTurnDone {
			var td protocol.TurnDoneNotification
			if json.Unmarshal(msg.Params, &td) == nil {
				select {
				case turnDoneCh <- td:
				default:
				}
			}
		}
	})

	snap, err := client.StartSession(ctx, protocol.SessionStartParams{
		Mode:     task.Mode,
		Model:    runCfg.Model,
		RepoPath: workDir,
	})
	if err != nil {
		_ = c2sW.Close()
		<-srvDone
		res.Error = fmt.Sprintf("start session: %v", err)
		return
	}

	if _, err := client.SubmitTurn(ctx, task.Prompt); err != nil {
		_ = client.Shutdown(context.Background())
		_ = c2sW.Close()
		<-srvDone
		res.Error = fmt.Sprintf("submit turn: %v", err)
		return
	}

	var td protocol.TurnDoneNotification
	select {
	case td = <-turnDoneCh:
	case <-ctx.Done():
		_ = client.CancelTurn(context.Background())
		<-turnDoneCh
		res.Error = ctx.Err().Error()
	}

	_ = client.Shutdown(context.Background())
	_ = c2sW.Close()
	<-srvDone

	if res.Error == "" && td.Error != "" {
		res.Error = td.Error
	}

	logPath := store.PathFor(snap.SessionID)
	events, rerr := readSessionFile(logPath)
	if rerr != nil {
		if res.Error == "" {
			res.Error = fmt.Sprintf("read session log: %v", rerr)
		}
		return
	}

	if err := CheckPrefixInvariant(events); err != nil {
		res.PrefixOK = false
		if res.Error == "" {
			res.Error = fmt.Sprintf("prefix invariant: %v", err)
		}
	} else {
		res.PrefixOK = true
	}

	if mode == ModeLive && cfg.Record {
		if err := copyFile(logPath, task.CassettePath(), 0o644); err == nil {
			res.RecordedPath = task.CassettePath()
		}
	}

	if res.Error == "" {
		oracleOut, oerr := runOracle(ctx, workDir, task.OracleCmd)
		res.OracleOutput = oracleOut
		if oerr == nil {
			res.Passed = true
		} else {
			res.Error = fmt.Sprintf("oracle failed: %v", oerr)
		}
	}

	summary := session.SummarizeUsage(events)
	res.Turns = summary.Turns
	res.CostUSD = summary.CostUSD
	res.CacheHitRatio = summary.CacheHitRatio
	promptTokens = summary.InputTokens + summary.CacheReadTokens + summary.CacheWriteTokens
	cacheReadTokens = summary.CacheReadTokens
	wasted, total := ComputeWastedTokens(events, res.Passed)
	res.WastedTokens = wasted
	res.TotalTokens = total
	if total > 0 {
		res.WastedTokenRatio = float64(wasted) / float64(total)
	}
	return
}

// CheckPrefixInvariant verifies chain integrity, byte-exact prefix monotonicity
// across request boundaries, zero byte drift on non-rendered events, and
// intra-batch tool_result prefix monotonicity.
func CheckPrefixInvariant(events []session.Event) error {
	if err := session.VerifyChain(events); err != nil {
		return err
	}
	var prevBoundary []byte
	var prevReq session.RenderedRequest
	hasBoundary := false

	for n := 1; n <= len(events); n++ {
		req, err := session.Render(events[:n])
		if err != nil {
			return fmt.Errorf("render[:%d]: %w", n, err)
		}
		if n > 1 && (events[n-1].Type == session.EventUsage || events[n-1].Type == session.EventHandoffMarker) {
			if !bytes.Equal(prevReq.Body, req.Body) {
				return fmt.Errorf("seq %d (%s) mutated rendered prompt bytes", n, events[n-1].Type)
			}
		}
		if n > 1 && len(prevReq.PendingToolIDs) > 0 && events[n-2].Type == session.EventToolResult && events[n-1].Type == session.EventToolResult {
			prevOpen := bytes.TrimSuffix(prevReq.Prefix, []byte("]}"))
			if len(prevOpen) == len(prevReq.Prefix) || !bytes.HasPrefix(req.Prefix, prevOpen) {
				return fmt.Errorf("seq %d broke intra-batch tool_result prefix", n)
			}
		}
		if len(req.PendingToolIDs) == 0 {
			if hasBoundary && !bytes.HasPrefix(req.Prefix, prevBoundary) {
				return fmt.Errorf("seq %d is not byte-prefixed by previous boundary", n)
			}
			prevBoundary = append([]byte(nil), req.Prefix...)
			hasBoundary = true
		}
		prevReq = req
	}
	return nil
}

// ComputeWastedTokens returns (wastedTokens, totalTokens). If the task failed
// its oracle, all tokens are wasted; otherwise tokens from any assistant step
// whose tool result reported IsError=true count as wasted.
func ComputeWastedTokens(events []session.Event, passed bool) (wasted, total int) {
	for i := 0; i < len(events); i++ {
		ev := events[i]
		if ev.Type != session.EventUsage || ev.Usage == nil {
			continue
		}
		u := ev.Usage
		stepTokens := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.OutputTokens
		total += stepTokens
		if !passed {
			wasted += stepTokens
			continue
		}
		// Inspect tool results emitted right after this usage record.
		stepFailed := false
		for j := i + 1; j < len(events); j++ {
			if events[j].Type == session.EventToolResult && events[j].ToolResult != nil {
				if events[j].ToolResult.IsError {
					stepFailed = true
				}
				continue
			}
			if events[j].Type == session.EventAssistantMessage || events[j].Type == session.EventUserMessage || events[j].Type == session.EventUsage {
				break
			}
		}
		if stepFailed {
			wasted += stepTokens
		}
	}
	return wasted, total
}

// FormatTable renders Report as a compact monochrome terminal table.
func FormatTable(r Report) string {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "TASK\tMODE\tRESULT\tPREFIX\tTURNS\tCOST\tCACHE\tWASTED\tTIME")
	for _, t := range r.Tasks {
		status := "PASS"
		if !t.Passed {
			status = "FAIL"
		}
		prefix := "OK"
		if !t.PrefixOK {
			prefix = "DRIFT"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t$%.4f\t%.0f%%\t%.0f%%\t%dms\n",
			t.ID, t.Mode, status, prefix, t.Turns, t.CostUSD,
			t.CacheHitRatio*100, t.WastedTokenRatio*100, t.DurationMS)
	}
	_ = tw.Flush()
	fmt.Fprintf(&b, "\nsummary (%s): %d/%d passed | prefix_failures=%d | avg_turns=%.1f | cost=$%.4f | cache_hit=%.0f%% | wasted=%.0f%%\n",
		r.Mode, r.Passed, len(r.Tasks), r.PrefixFailures, r.AvgTurns, r.TotalCostUSD, r.CacheHitRatio*100, r.WastedTokenRatio*100)
	for _, g := range r.GateFailures {
		fmt.Fprintf(&b, "gate failed: %s\n", g)
	}
	for _, t := range r.Tasks {
		if t.Error != "" {
			fmt.Fprintf(&b, "error [%s]: %s\n", t.ID, t.Error)
		}
	}
	return b.String()
}

// FormatJSON renders Report as indented JSON with HTML escaping disabled.
func FormatJSON(r Report) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func runOracle(parentCtx context.Context, workDir, command string) (string, error) {
	ctx, cancel := context.WithTimeout(parentCtx, oracleTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = workDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second

	out, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(out))
	if len(trimmed) > 2000 {
		trimmed = trimmed[:2000] + "\n...[truncated]"
	}
	return trimmed, err
}

func readSessionFile(path string) ([]session.Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return session.ReadEvents(f)
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(path, target, info.Mode().Perm())
	})
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
