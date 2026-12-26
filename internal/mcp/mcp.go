// Package mcp implements a minimal MCP (Model Context Protocol) stdio client:
// initialize, tools/list, tools/call over newline-delimited JSON-RPC 2.0.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/crash"
)

// ServerConfig declares one MCP server process.
type ServerConfig struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// FileConfig is the on-disk mcp.json layout.
type FileConfig struct {
	Servers map[string]ServerConfig `json:"servers"`
}

// DefaultConfigPath returns $XDG_CONFIG_HOME/bitmask/mcp.json.
func DefaultConfigPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "bitmask", "mcp.json")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "bitmask", "mcp.json")
	}
	return filepath.Join(os.TempDir(), "bitmask", "mcp.json")
}

// LoadFileConfig reads mcp.json; missing file yields an empty config.
func LoadFileConfig(path string) (FileConfig, error) {
	if path == "" {
		path = DefaultConfigPath()
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return FileConfig{Servers: map[string]ServerConfig{}}, nil
	}
	if err != nil {
		return FileConfig{}, err
	}
	var fc FileConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		return FileConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if fc.Servers == nil {
		fc.Servers = map[string]ServerConfig{}
	}
	return fc, nil
}

// Tool is one discovered MCP tool.
type Tool struct {
	Server      string
	Name        string
	Description string
	InputSchema json.RawMessage
}

// rpcMessage is the JSON-RPC 2.0 envelope for MCP stdio transport.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type clientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type initializeParams struct {
	ProtocolVersion string     `json:"protocolVersion"`
	Capabilities    struct{}   `json:"capabilities"`
	ClientInfo      clientInfo `json:"clientInfo"`
}

type client struct {
	name   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	nextID atomic.Int64
	mu     sync.Mutex
	pend   map[int64]chan rpcMessage
	done   chan struct{}
}

// Manager owns running MCP server processes for one session.
type Manager struct {
	clients map[string]*client
	tools   []Tool
}

// Start launches configured servers, initializes them, and lists their tools.
// Servers that fail to start are skipped with a warning collected in warnings.
func Start(ctx context.Context, cfg FileConfig) (*Manager, []string) {
	m := &Manager{clients: map[string]*client{}}
	var warnings []string
	for name, sc := range cfg.Servers {
		if strings.TrimSpace(sc.Command) == "" {
			continue
		}
		c, err := startClient(ctx, name, sc)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("mcp %s: %v", name, err))
			continue
		}
		m.clients[name] = c
		tools, err := c.listTools(ctx)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("mcp %s tools/list: %v", name, err))
			continue
		}
		m.tools = append(m.tools, tools...)
	}
	return m, warnings
}

func startClient(ctx context.Context, name string, sc ServerConfig) (*client, error) {
	cmd := exec.Command(sc.Command, sc.Args...)
	cmd.Env = os.Environ()
	for k, v := range sc.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stderr = io.Discard
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &client{
		name: name, cmd: cmd, stdin: stdin,
		pend: map[int64]chan rpcMessage{},
		done: make(chan struct{}),
	}
	crash.Go("mcp readLoop "+name, func() { c.readLoop(stdout) })

	initCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	params, _ := json.Marshal(initializeParams{
		ProtocolVersion: "2024-11-05",
		Capabilities:    struct{}{},
		ClientInfo:      clientInfo{Name: "bitmask", Version: "0.2.0"},
	})
	if _, err := c.call(initCtx, "initialize", params); err != nil {
		_ = c.close()
		return nil, fmt.Errorf("initialize: %w", err)
	}
	_ = c.notify("notifications/initialized", nil)
	return c, nil
}

func (c *client) readLoop(stdout io.Reader) {
	defer close(c.done)
	br := bufio.NewReaderSize(stdout, 256*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var msg rpcMessage
			if json.Unmarshal(line, &msg) == nil && msg.ID != nil {
				c.mu.Lock()
				ch, ok := c.pend[*msg.ID]
				if ok {
					delete(c.pend, *msg.ID)
				}
				c.mu.Unlock()
				if ok {
					ch <- msg
				}
			}
		}
		if err != nil {
			c.mu.Lock()
			for id, ch := range c.pend {
				delete(c.pend, id)
				close(ch)
			}
			c.mu.Unlock()
			return
		}
	}
}

func (c *client) write(msg rpcMessage) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.stdin.Write(append(raw, '\n'))
	return err
}

func (c *client) notify(method string, params json.RawMessage) error {
	return c.write(rpcMessage{JSONRPC: "2.0", Method: method, Params: params})
}

func (c *client) call(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan rpcMessage, 1)
	c.mu.Lock()
	c.pend[id] = ch
	c.mu.Unlock()
	if err := c.write(rpcMessage{JSONRPC: "2.0", ID: &id, Method: method, Params: params}); err != nil {
		c.mu.Lock()
		delete(c.pend, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case msg, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("mcp server %s exited", c.name)
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("mcp error %d: %s", msg.Error.Code, msg.Error.Message)
		}
		return msg.Result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pend, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

type toolListResult struct {
	Tools []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"inputSchema"`
	} `json:"tools"`
}

func (c *client) listTools(ctx context.Context) ([]Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := c.call(ctx, "tools/list", nil)
	if err != nil {
		return nil, err
	}
	var res toolListResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	out := make([]Tool, 0, len(res.Tools))
	for _, t := range res.Tools {
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		out = append(out, Tool{Server: c.name, Name: t.Name, Description: t.Description, InputSchema: schema})
	}
	return out, nil
}

type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type callResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// Tools returns all discovered tools.
func (m *Manager) Tools() []Tool { return m.tools }

// Call invokes one MCP tool by server and tool name.
func (m *Manager) Call(ctx context.Context, server, tool string, args json.RawMessage) (string, bool, error) {
	c, ok := m.clients[server]
	if !ok {
		return "", true, fmt.Errorf("unknown mcp server %q", server)
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	params, _ := json.Marshal(callParams{Name: tool, Arguments: args})
	raw, err := c.call(ctx, "tools/call", params)
	if err != nil {
		return "", true, err
	}
	var res callResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", true, err
	}
	var b strings.Builder
	for _, part := range res.Content {
		if part.Type == "text" {
			b.WriteString(part.Text)
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n"), res.IsError, nil
}

func (c *client) close() error {
	_ = c.stdin.Close()
	done := make(chan struct{})
	crash.Go("mcp wait", func() {
		_ = c.cmd.Wait()
		close(done)
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
	}
	return nil
}

// Close shuts down all server processes.
func (m *Manager) Close() {
	for _, c := range m.clients {
		_ = c.close()
	}
}