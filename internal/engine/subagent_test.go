package engine_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/engine"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

func TestSubagentScoutRollsUpCost(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided,
		Effort: "medium", SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		WorkDir: repo, AutoApprove: true,
	}
	store := session.NewStore(cfg.SessionsDir)
	parentCalls := 0
	prov := &fakeProvider{name: "anthropic", fn: func(_ context.Context, _ int, req provider.StreamRequest, _ func(provider.StreamEvent) error) (provider.StreamResult, error) {
		body := string(req.Rendered.Body)
		if strings.Contains(body, "read-only scout subagent") {
			return provider.StreamResult{
				Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "FOUND: x.txt contains data"}},
				Usage:  provider.Usage{InputTokens: 100, OutputTokens: 20, CostUSD: 0.001},
				StopReason: "end_turn",
			}, nil
		}
		parentCalls++
		if parentCalls == 1 {
			return provider.StreamResult{
				Blocks: []session.ContentBlock{{
					Type: session.BlockToolUse, ID: "inv1", Name: "invoke",
					Input: json.RawMessage(`{"skill":"scout","args":{"task":"find x"}}`),
				}},
				StopReason: "tool_use",
			}, nil
		}
		return provider.StreamResult{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "done"}}, StopReason: "end_turn"}, nil
	}}
	eng, err := engine.New(engine.Options{Config: cfg, Store: store, Provider: prov})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SubmitTurn(context.Background(), "delegate exploration"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, eng)

	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	var gotReport, gotSubagentUsage bool
	for _, ev := range log.Events() {
		if ev.Type == session.EventToolResult && strings.Contains(ev.ToolResult.Content, "FOUND: x.txt") {
			gotReport = true
		}
		if ev.Type == session.EventUsage && ev.Usage != nil && ev.Usage.Kind == "subagent" {
			gotSubagentUsage = true
			if ev.Usage.CostUSD <= 0 {
				t.Fatal("subagent cost not rolled up")
			}
		}
	}
	if !gotReport {
		t.Fatal("scout report missing from parent tool result")
	}
	if !gotSubagentUsage {
		t.Fatal("subagent usage event missing from parent log")
	}

	// Child session persisted with parent link.
	list, err := store.List(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 2 {
		t.Fatalf("expected child session in store, got %d", len(list))
	}
}

func TestForkPreservesPrefix(t *testing.T) {
	repo := t.TempDir()
	eng, store := newDirectEngine(t, repo)
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SubmitTurn(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, eng)

	forked, err := eng.Fork()
	if err != nil {
		t.Fatal(err)
	}
	if forked.SessionID == snap.SessionID {
		t.Fatal("fork must create a new session")
	}
	if forked.HeaderSHA256 != snap.HeaderSHA256 {
		t.Fatal("fork must preserve the rendered header")
	}
	if forked.ParentSessionID != snap.SessionID {
		t.Fatal("fork must link to parent")
	}

	origLog, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer origLog.Close()
	forkLog, _, err := store.OpenSession(forked.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer forkLog.Close()

	origRender, err := session.Render(origLog.Events())
	if err != nil {
		t.Fatal(err)
	}
	forkRender, err := session.Render(forkLog.Events())
	if err != nil {
		t.Fatal(err)
	}
	if string(origRender.Body) != string(forkRender.Body) {
		t.Fatal("fork rendered body must be byte-identical to parent")
	}
}

func TestMCPToolEndToEnd(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		if _, err2 := os.Stat("/bin/python3"); err2 != nil {
			t.Skip("python3 not available")
		}
	}
	repo := t.TempDir()
	cfgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgDir)
	mcpDir := filepath.Join(cfgDir, "bitmask")
	if err := os.MkdirAll(mcpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `import sys, json
for line in sys.stdin:
    try: req = json.loads(line)
    except: continue
    m = req.get("method"); rid = req.get("id")
    if m == "initialize":
        r = {"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"1"}}
    elif m == "tools/list":
        r = {"tools":[{"name":"echo","description":"echo text","inputSchema":{"type":"object","properties":{"text":{"type":"string"}}}}]}
    elif m == "tools/call":
        text = req["params"]["arguments"].get("text","")
        r = {"content":[{"type":"text","text":"ECHO:"+text}],"isError":False}
    else:
        continue
    if rid is not None:
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":rid,"result":r})+"\n"); sys.stdout.flush()
`
	if err := os.WriteFile(filepath.Join(mcpDir, "server.py"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	mcpJSON := `{"servers":{"fake":{"command":"python3","args":["` + filepath.Join(mcpDir, "server.py") + `"]}}}`
	if err := os.WriteFile(filepath.Join(mcpDir, "mcp.json"), []byte(mcpJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-5-5", Mode: session.ModeGuided,
		Effort: "medium", SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		WorkDir: repo, AutoApprove: true,
	}
	store := session.NewStore(cfg.SessionsDir)
	calls := 0
	prov := &fakeProvider{name: "anthropic", fn: func(_ context.Context, _ int, _ provider.StreamRequest, _ func(provider.StreamEvent) error) (provider.StreamResult, error) {
		calls++
		if calls == 1 {
			return provider.StreamResult{
				Blocks: []session.ContentBlock{{
					Type: session.BlockToolUse, ID: "m1", Name: "mcp__fake__echo",
					Input: json.RawMessage(`{"text":"hi"}`),
				}},
				StopReason: "tool_use",
			}, nil
		}
		return provider.StreamResult{Blocks: []session.ContentBlock{{Type: session.BlockText, Text: "ok"}}, StopReason: "end_turn"}, nil
	}}
	eng, err := engine.New(engine.Options{Config: cfg, Store: store, Provider: prov})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	snap, err := eng.StartSession(protocol.SessionStartParams{RepoPath: repo})
	if err != nil {
		t.Fatal(err)
	}
	mcpList := eng.ListMCP()
	if len(mcpList.Tools) != 1 || mcpList.Tools[0].Name != "echo" {
		t.Fatalf("mcp tools not discovered: %+v", mcpList)
	}
	if _, err := eng.SubmitTurn(context.Background(), "use mcp"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, eng)

	log, _, err := store.OpenSession(snap.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	found := false
	for _, ev := range log.Events() {
		if ev.Type == session.EventToolResult && strings.Contains(ev.ToolResult.Content, "ECHO:hi") {
			found = true
		}
	}
	if !found {
		t.Fatal("mcp tool result missing")
	}
	// Frozen core schemas untouched; MCP tool appended to session tools.
	start := log.Events()[0].SessionStart
	if len(start.Tools) != 6 {
		t.Fatalf("expected 5 core + 1 mcp tool, got %d", len(start.Tools))
	}
}