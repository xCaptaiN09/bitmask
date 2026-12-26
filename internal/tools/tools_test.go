package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/proc"
	"github.com/xCaptaiN09/bitmask/internal/session"
	"github.com/xCaptaiN09/bitmask/internal/tools"
)

func newTestRegistry(t *testing.T, mode session.Mode, workDir string, approver tools.Approver) (*tools.Registry, string) {
	t.Helper()
	spillBase := t.TempDir()
	reg, err := tools.NewRegistry(tools.Config{
		Mode:      mode,
		WorkDir:   workDir,
		SessionID: "sess-tool-test",
		Approver:  approver,
		Spill: tools.NewSpiller(tools.SpillConfig{
			SessionID: "sess-tool-test",
			WorkDir:   workDir,
			BaseDir:   spillBase,
		}),
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	return reg, spillBase
}

func TestFrozenSchemaAndHeaderSHA256(t *testing.T) {
	goldenPath := filepath.Join("..", "..", "testdata", "prefix", "tools_golden.sha256")
	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read tools golden file: %v", err)
	}
	want := make(map[string]string)
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 2 {
			t.Fatalf("invalid golden line: %q", line)
		}
		want[parts[0]] = parts[1]
	}

	checks := []struct {
		key  string
		fn   func() (string, error)
		mode session.Mode
	}{
		{"frontier_schema", func() (string, error) { return tools.SchemaSHA256(session.ModeFrontier) }, session.ModeFrontier},
		{"frontier_header", func() (string, error) { return tools.HeaderSHA256(session.ModeFrontier) }, session.ModeFrontier},
		{"guided_schema", func() (string, error) { return tools.SchemaSHA256(session.ModeGuided) }, session.ModeGuided},
		{"guided_header", func() (string, error) { return tools.HeaderSHA256(session.ModeGuided) }, session.ModeGuided},
	}
	for _, c := range checks {
		got, err := c.fn()
		if err != nil {
			t.Fatalf("%s: %v", c.key, err)
		}
		if got != want[c.key] {
			t.Fatalf("%s drift:\n got: %s\nwant: %s", c.key, got, want[c.key])
		}
	}
}

func TestModeToolsetsAndInvokeStub(t *testing.T) {
	workDir := t.TempDir()
	frontier, _ := newTestRegistry(t, session.ModeFrontier, workDir, tools.AutoApprover{})
	if got := len(frontier.Definitions()); got != 2 {
		t.Fatalf("frontier expected 2 tools (bash+invoke), got %d", got)
	}
	for _, blocked := range []string{"read", "edit", "write"} {
		res := frontier.Execute(context.Background(), tools.CallRequest{
			ToolUseID: "c",
			Name:      blocked,
			Input:     json.RawMessage(`{"path":"x"}`),
		})
		if !res.IsError || !strings.Contains(res.Content, "not enabled") {
			t.Fatalf("expected frontier to reject %s, got %+v", blocked, res)
		}
	}

	guided, _ := newTestRegistry(t, session.ModeGuided, workDir, tools.AutoApprover{})
	if got := len(guided.Definitions()); got != 5 {
		t.Fatalf("guided expected 5 tools (bash+read+edit+write+invoke), got %d", got)
	}

	inv := guided.Execute(context.Background(), tools.CallRequest{
		ToolUseID: "c1",
		Name:      "invoke",
		Input:     json.RawMessage(`{"skill":"lint","args":{"strict":true}}`),
	})
	if !inv.IsError || !strings.Contains(inv.Content, "not enabled: lint") {
		t.Fatalf("unexpected invoke result: %+v", inv)
	}

	badInv := guided.Execute(context.Background(), tools.CallRequest{
		ToolUseID: "c2",
		Name:      "invoke",
		Input:     json.RawMessage(`{"skill":"lint","args":[1,2]}`),
	})
	if !badInv.IsError || !strings.Contains(badInv.Content, "JSON object") {
		t.Fatalf("expected object validation error, got %+v", badInv)
	}
}

func TestCachedApproverGate(t *testing.T) {
	prompts := 0
	allow := false
	approver := tools.NewCachedApprover(func(_ context.Context, cmd, hash string) (bool, error) {
		prompts++
		if hash != tools.CommandHash(cmd) {
			t.Fatalf("hash mismatch for %q", cmd)
		}
		return allow, nil
	})

	workDir := t.TempDir()
	reg, _ := newTestRegistry(t, session.ModeFrontier, workDir, approver)

	// Denied command is not cached.
	res1 := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "1", Name: "bash", Input: json.RawMessage(`{"command":"echo hi"}`)})
	if !res1.IsError || !strings.Contains(res1.Content, "denied") {
		t.Fatalf("expected denial, got %+v", res1)
	}
	allow = true
	res2 := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "2", Name: "bash", Input: json.RawMessage(`{"command":"echo hi"}`)})
	if res2.IsError || strings.TrimSpace(res2.Content) != "hi" {
		t.Fatalf("expected approved execution, got %+v", res2)
	}
	// Second run hits cache without prompting.
	res3 := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "3", Name: "bash", Input: json.RawMessage(`{"command":"echo hi"}`)})
	if res3.IsError || prompts != 2 {
		t.Fatalf("expected cached approval (prompts=2), got prompts=%d res=%+v", prompts, res3)
	}
	if got := len(approver.List()); got != 1 {
		t.Fatalf("expected 1 cached approval, got %d", got)
	}
	approver.Clear()
	if got := len(approver.List()); got != 0 {
		t.Fatalf("expected 0 cached approvals after Clear, got %d", got)
	}
}

func TestBashKillsProcessGroupOnTimeoutAndCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process-group semantics are POSIX-specific")
	}
	workDir := t.TempDir()
	reg, _ := newTestRegistry(t, session.ModeFrontier, workDir, tools.AutoApprover{})

	// Timeout case: spawn a child process that records its PID and sleeps long.
	pidFile := filepath.Join(workDir, "child.pid")
	cmd := `sleep 30 & echo $! > "` + pidFile + `"; wait`
	raw, _ := json.Marshal(struct {
		Command    string `json:"command"`
		TimeoutSec int    `json:"timeout_sec"`
	}{Command: cmd, TimeoutSec: 1})

	start := time.Now()
	res := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "t1", Name: "bash", Input: raw})
	elapsed := time.Since(start)
	if !res.IsError || !strings.Contains(res.Content, "timed out") {
		t.Fatalf("expected timeout error, got %+v", res)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("bash timeout hung too long: %s", elapsed)
	}
	assertPIDDead(t, pidFile)

	// Context cancel case.
	pidFile2 := filepath.Join(workDir, "child2.pid")
	cmd2 := `sleep 30 & echo $! > "` + pidFile2 + `"; wait`
	raw2, _ := json.Marshal(struct {
		Command    string `json:"command"`
		TimeoutSec int    `json:"timeout_sec"`
	}{Command: cmd2, TimeoutSec: 30})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(250 * time.Millisecond)
		cancel()
	}()
	res2 := reg.Execute(ctx, tools.CallRequest{ToolUseID: "t2", Name: "bash", Input: raw2})
	if !res2.IsError || !strings.Contains(res2.Content, "cancelled") {
		t.Fatalf("expected cancelled error, got %+v", res2)
	}
	assertPIDDead(t, pidFile2)
}

func TestBashExitCodeRecorded(t *testing.T) {
	reg, _ := newTestRegistry(t, session.ModeFrontier, t.TempDir(), tools.AutoApprover{})
	res := reg.Execute(context.Background(), tools.CallRequest{
		ToolUseID: "e1",
		Name:      "bash",
		Input:     json.RawMessage(`{"command":"echo fail >&2; exit 7"}`),
	})
	if !res.IsError || res.Meta == nil || res.Meta.ExitCode == nil || *res.Meta.ExitCode != 7 {
		t.Fatalf("expected exit code 7 error, got %+v", res)
	}
	if !strings.Contains(res.Content, "fail") {
		t.Fatalf("expected stderr captured, got %q", res.Content)
	}
}

func TestReadDedupInvalidationAndRawBypass(t *testing.T) {
	workDir := t.TempDir()
	reg, _ := newTestRegistry(t, session.ModeGuided, workDir, tools.AutoApprover{})
	filePath := filepath.Join(workDir, "hello.txt")
	if err := os.WriteFile(filePath, []byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// First read returns full content.
	r1 := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "r1", Name: "read", Input: json.RawMessage(`{"path":"hello.txt"}`)})
	if r1.IsError || r1.Content != "line1\nline2\nline3\n" || r1.Meta.Deduped {
		t.Fatalf("unexpected first read: %+v", r1)
	}
	// Second read hits residency dedup.
	r2 := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "r2", Name: "read", Input: json.RawMessage(`{"path":"hello.txt"}`)})
	if r2.IsError || !r2.Meta.Deduped || !strings.Contains(r2.Content, "unchanged: hello.txt") {
		t.Fatalf("expected dedup stub, got %+v", r2)
	}
	// raw:true bypasses dedup.
	r3 := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "r3", Name: "read", Input: json.RawMessage(`{"path":"hello.txt","raw":true}`)})
	if r3.IsError || r3.Meta.Deduped || r3.Content != "line1\nline2\nline3\n" {
		t.Fatalf("expected raw bypass, got %+v", r3)
	}
	// Range read is independent from full read.
	rr := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "rr", Name: "read", Input: json.RawMessage(`{"path":"hello.txt","offset":2,"limit":1}`)})
	if rr.IsError || rr.Meta.Deduped || rr.Content != "line2\n" {
		t.Fatalf("unexpected ranged read: %+v", rr)
	}
	// External disk change invalidates dedup via live SHA-256 check.
	if err := os.WriteFile(filePath, []byte("line1\nchanged\nline3\n"), 0o644); err != nil {
		t.Fatalf("modify file: %v", err)
	}
	r4 := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "r4", Name: "read", Input: json.RawMessage(`{"path":"hello.txt"}`)})
	if r4.IsError || r4.Meta.Deduped || !strings.Contains(r4.Content, "changed") {
		t.Fatalf("expected external mutation to bypass dedup, got %+v", r4)
	}
	// edit invalidates residency and emits unified diff.
	ed := reg.Execute(context.Background(), tools.CallRequest{
		ToolUseID: "ed",
		Name:      "edit",
		Input:     json.RawMessage(`{"path":"hello.txt","old_string":"changed","new_string":"edited"}`),
	})
	if ed.IsError || !strings.Contains(ed.Meta.Diff, "-changed") || !strings.Contains(ed.Meta.Diff, "+edited") {
		t.Fatalf("unexpected edit result: %+v", ed)
	}
	r5 := reg.Execute(context.Background(), tools.CallRequest{ToolUseID: "r5", Name: "read", Input: json.RawMessage(`{"path":"hello.txt"}`)})
	if r5.IsError || r5.Meta.Deduped || !strings.Contains(r5.Content, "edited") {
		t.Fatalf("expected read after edit not to dedup, got %+v", r5)
	}
}

func TestWriteAndEditEdgeCases(t *testing.T) {
	workDir := t.TempDir()
	reg, _ := newTestRegistry(t, session.ModeGuided, workDir, tools.AutoApprover{})

	w := reg.Execute(context.Background(), tools.CallRequest{
		ToolUseID: "w1",
		Name:      "write",
		Input:     json.RawMessage(`{"path":"sub/new.txt","content":"dup\ndup\n"}`),
	})
	if w.IsError || !strings.Contains(w.Meta.Diff, "+dup") {
		t.Fatalf("unexpected write result: %+v", w)
	}
	// Duplicate match must fail.
	eDup := reg.Execute(context.Background(), tools.CallRequest{
		ToolUseID: "e1",
		Name:      "edit",
		Input:     json.RawMessage(`{"path":"sub/new.txt","old_string":"dup","new_string":"one"}`),
	})
	if !eDup.IsError || !strings.Contains(eDup.Content, "matched 2 times") {
		t.Fatalf("expected duplicate-match error, got %+v", eDup)
	}
	// Missing match must fail.
	eMiss := reg.Execute(context.Background(), tools.CallRequest{
		ToolUseID: "e2",
		Name:      "edit",
		Input:     json.RawMessage(`{"path":"sub/new.txt","old_string":"nope","new_string":"one"}`),
	})
	if !eMiss.IsError || !strings.Contains(eMiss.Content, "not found") {
		t.Fatalf("expected not-found error, got %+v", eMiss)
	}
}

func TestSpillScalingOutsideRepoAndNotMarkedResident(t *testing.T) {
	if tools.SpillThresholdBytes(10_000) != 16*1024 ||
		tools.SpillThresholdBytes(40_000) != 24*1024 ||
		tools.SpillThresholdBytes(90_000) != 40*1024 ||
		tools.SpillThresholdBytes(150_000) != 64*1024 {
		t.Fatalf("unexpected spill thresholds")
	}

	// Simulate a git repository and confirm spill dir inside it is rejected.
	repoDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	badSpiller := tools.NewSpiller(tools.SpillConfig{
		SessionID: "../escape",
		WorkDir:   repoDir,
		BaseDir:   repoDir,
	})
	if _, _, err := badSpiller.Apply("bash", 0, strings.Repeat("a", 20*1024)); err == nil {
		t.Fatalf("expected spiller to refuse dir inside git repo")
	}

	// Valid external spill dir + spilled read must NOT mark file resident.
	reg, spillBase := newTestRegistry(t, session.ModeGuided, repoDir, tools.AutoApprover{})
	bigFile := filepath.Join(repoDir, "big.txt")
	bigContent := strings.Repeat("0123456789abcdef\n", 1500) // ~25.5KB
	if err := os.WriteFile(bigFile, []byte(bigContent), 0o644); err != nil {
		t.Fatalf("WriteFile big: %v", err)
	}

	r1 := reg.Execute(context.Background(), tools.CallRequest{
		ToolUseID:     "b1",
		Name:          "read",
		Input:         json.RawMessage(`{"path":"big.txt"}`),
		ContextTokens: 10_000, // 16KB threshold -> spills
	})
	if r1.IsError || r1.Meta.SpillPath == "" {
		t.Fatalf("expected spilled read, got %+v", r1)
	}
	if !strings.HasPrefix(r1.Meta.SpillPath, filepath.Join(spillBase, "bitmask-spill", "sess-tool-test")) {
		t.Fatalf("spill path outside expected dir: %s", r1.Meta.SpillPath)
	}
	// Reading again at large context (64KB threshold) must return full text, not a dedup stub.
	r2 := reg.Execute(context.Background(), tools.CallRequest{
		ToolUseID:     "b2",
		Name:          "read",
		Input:         json.RawMessage(`{"path":"big.txt"}`),
		ContextTokens: 150_000,
	})
	if r2.IsError || r2.Meta.Deduped || r2.Meta.SpillPath != "" || len(r2.Content) != len(bigContent) {
		t.Fatalf("expected full unspilled read at high context, got deduped=%v spill=%q len=%d", r2.Meta.Deduped, r2.Meta.SpillPath, len(r2.Content))
	}
}

func TestResidencySeedFromEvents(t *testing.T) {
	res := tools.NewResidency()
	events := []session.Event{
		{
			Type: session.EventToolResult,
			ToolResult: &session.ToolResultPayload{
				ToolUseID: "r1",
				ToolName:  "read",
				Content:   "a\nb\n",
				Meta:      &session.ToolResultMeta{Path: "/repo/a.go", SHA256: "h1", Range: "full"},
			},
		},
		{
			Type: session.EventToolResult,
			ToolResult: &session.ToolResultPayload{
				ToolUseID: "r2",
				ToolName:  "read",
				Content:   "x\n",
				Meta:      &session.ToolResultMeta{Path: "/repo/b.go", SHA256: "h2", Range: "full"},
			},
		},
		{
			Type: session.EventToolResult,
			ToolResult: &session.ToolResultPayload{
				ToolUseID: "e1",
				ToolName:  "edit",
				Content:   "edited",
				Meta:      &session.ToolResultMeta{Path: "/repo/a.go", SHA256: "h3"},
			},
		},
	}
	res.SeedFromEvents(events)
	if _, ok := res.Lookup("/repo/a.go", "h1", "full"); ok {
		t.Fatalf("expected edited file residency cleared")
	}
	rec, ok := res.Lookup("/repo/b.go", "h2", "full")
	if !ok || rec.Lines != 1 {
		t.Fatalf("expected b.go resident with 1 line, got ok=%v rec=%+v", ok, rec)
	}
}

func assertPIDDead(t *testing.T, pidFile string) {
	t.Helper()
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		// Child may have been killed before writing PID; nothing leaked.
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid pid in %s: %q", pidFile, string(raw))
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !proc.Alive(pid) {
			return
		}
		if stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
			if idx := strings.LastIndex(string(stat), ") "); idx > 0 && idx+2 < len(stat) {
				if stat[idx+2] == 'Z' {
					return
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	stat, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	proc.KillPID(pid)
	t.Fatalf("child process %d survived process-group kill (stat=%q)", pid, strings.TrimSpace(string(stat)))
}
