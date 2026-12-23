package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/mcp"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// startMCP launches configured MCP servers and returns their tool definitions.
// The previous manager (if any) is closed. Failures are non-fatal warnings.
func (e *Engine) startMCP() []session.ToolDef {
	if e.mcpMgr != nil {
		e.mcpMgr.Close()
		e.mcpMgr = nil
	}
	fc, err := mcp.LoadFileConfig("")
	if err != nil || len(fc.Servers) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mgr, warnings := mcp.Start(ctx, fc)
	e.mcpMgr = mgr
	for _, w := range warnings {
		e.emit(protocol.NotifyNote, protocol.NoteNotification{SessionID: e.sessionID, Text: w})
	}
	var defs []session.ToolDef
	for _, t := range mgr.Tools() {
		defs = append(defs, session.ToolDef{
			Name:        fmt.Sprintf("mcp__%s__%s", t.Server, t.Name),
			Description: t.Description,
			InputSchema: t.InputSchema,
		})
	}
	return defs
}

// mcpCall returns the registry callback routing mcp__ tool calls, or nil.
func (e *Engine) mcpCall() func(ctx context.Context, server, tool string, args json.RawMessage) (string, bool, error) {
	if e.mcpMgr == nil {
		return nil
	}
	mgr := e.mcpMgr
	return func(ctx context.Context, server, tool string, args json.RawMessage) (string, bool, error) {
		return mgr.Call(ctx, server, tool, args)
	}
}

// ListMCP reports configured servers and discovered tools.
func (e *Engine) ListMCP() protocol.MCPListResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := protocol.MCPListResult{}
	if e.mcpMgr == nil {
		return out
	}
	for _, t := range e.mcpMgr.Tools() {
		out.Tools = append(out.Tools, protocol.MCPToolEntry{
			Server: t.Server, Name: t.Name, Description: t.Description,
		})
	}
	return out
}