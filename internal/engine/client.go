package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/xCaptaiN09/bitmask/internal/crash"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// Client connects to a headless Server over stdio or io.Pipe using JSON-RPC 2.0 NDJSON.
type Client struct {
	codec  *protocol.Codec
	nextID atomic.Int64

	mu       sync.Mutex
	pending  map[int64]chan protocol.Message
	notify   func(protocol.Message)
	closed   bool
	closeErr error
	done     chan struct{}
}

// NewClient starts a background read loop over r and sends requests on w.
func NewClient(r io.Reader, w io.Writer, onNotify func(protocol.Message)) *Client {
	c := &Client{
		codec:   protocol.NewCodec(r, w),
		pending: make(map[int64]chan protocol.Message),
		notify:  onNotify,
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func (c *Client) readLoop() {
	defer close(c.done)
	defer func() {
		if r := recover(); r != nil {
			path := crash.Capture(r, "protocol client readLoop")
			c.fail(fmt.Errorf("client read loop crashed: %v (crash log: %s)", r, path))
		}
	}()
	for {
		msg, err := c.codec.Read()
		if err != nil {
			c.fail(err)
			return
		}
		if msg.ID != nil {
			c.mu.Lock()
			ch, ok := c.pending[*msg.ID]
			if ok {
				delete(c.pending, *msg.ID)
			}
			c.mu.Unlock()
			if ok {
				ch <- msg
			}
			continue
		}
		c.mu.Lock()
		fn := c.notify
		c.mu.Unlock()
		if fn != nil {
			fn(msg)
		}
	}
}

// fail marks the client closed and releases every pending RPC so callers
// never block forever on a dead connection.
func (c *Client) fail(err error) {
	c.mu.Lock()
	c.closed = true
	c.closeErr = err
	for id, ch := range c.pending {
		delete(c.pending, id)
		close(ch)
	}
	c.mu.Unlock()
}

// SetNotifier replaces the notification handler.
func (c *Client) SetNotifier(fn func(protocol.Message)) {
	c.mu.Lock()
	c.notify = fn
	c.mu.Unlock()
}

// Done is closed when the server stream ends.
func (c *Client) Done() <-chan struct{} {
	return c.done
}

// Call invokes one JSON-RPC method and decodes the result into out (if non-nil).
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	id := c.nextID.Add(1)
	var rawParams json.RawMessage
	if params != nil {
		b, err := protocol.MarshalJSON(params)
		if err != nil {
			return err
		}
		rawParams = json.RawMessage(b)
	}

	ch := make(chan protocol.Message, 1)
	c.mu.Lock()
	if c.closed {
		err := c.closeErr
		c.mu.Unlock()
		if err == nil {
			err = io.EOF
		}
		return fmt.Errorf("client closed: %w", err)
	}
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.codec.Write(protocol.Message{
		JSONRPC: protocol.Version,
		ID:      &id,
		Method:  method,
		Params:  rawParams,
	}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return errors.New("connection closed before response")
		}
		if resp.Error != nil {
			return fmt.Errorf("rpc error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		if out != nil && len(resp.Result) > 0 {
			return json.Unmarshal(resp.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *Client) StartSession(ctx context.Context, p protocol.SessionStartParams) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MethodSessionStart, p, &out)
	return out, err
}

func (c *Client) NewSession(ctx context.Context, p protocol.SessionStartParams) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MethodSessionNew, p, &out)
	return out, err
}

func (c *Client) ResumeSession(ctx context.Context, sessionID string) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MethodSessionResume, protocol.SessionResumeParams{SessionID: sessionID}, &out)
	return out, err
}

func (c *Client) ListSessions(ctx context.Context, repoPath string) ([]session.SessionMeta, error) {
	var out protocol.SessionListResult
	err := c.Call(ctx, protocol.MethodSessionList, protocol.SessionListParams{RepoPath: repoPath}, &out)
	return out.Sessions, err
}

func (c *Client) SubmitTurn(ctx context.Context, text string) (protocol.TurnSubmitResult, error) {
	var out protocol.TurnSubmitResult
	err := c.Call(ctx, protocol.MethodTurnSubmit, protocol.TurnSubmitParams{Text: text}, &out)
	return out, err
}

func (c *Client) CancelTurn(ctx context.Context) error {
	return c.Call(ctx, protocol.MethodTurnCancel, nil, nil)
}

func (c *Client) SetEffort(ctx context.Context, effort string, confirm bool) (protocol.EffortSetResult, error) {
	var out protocol.EffortSetResult
	err := c.Call(ctx, protocol.MethodEffortSet, protocol.EffortSetParams{Effort: effort, Confirm: confirm}, &out)
	return out, err
}

func (c *Client) SetModel(ctx context.Context, model string, confirm bool) (protocol.ModelSetResult, error) {
	var out protocol.ModelSetResult
	err := c.Call(ctx, protocol.MethodModelSet, protocol.ModelSetParams{Model: model, Confirm: confirm}, &out)
	return out, err
}

func (c *Client) SetMode(ctx context.Context, mode session.Mode) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MethodModeSet, protocol.ModeSetParams{Mode: mode}, &out)
	return out, err
}

func (c *Client) Handoff(ctx context.Context, p protocol.HandoffParams) (protocol.HandoffResult, error) {
	var out protocol.HandoffResult
	err := c.Call(ctx, protocol.MethodHandoffCreate, p, &out)
	return out, err
}

func (c *Client) GetCost(ctx context.Context) (protocol.CostStatus, error) {
	var out protocol.CostStatus
	err := c.Call(ctx, protocol.MethodCostGet, nil, &out)
	return out, err
}

func (c *Client) ListApprovals(ctx context.Context) ([]protocol.ApprovalEntry, error) {
	var out protocol.ApprovalsListResult
	err := c.Call(ctx, protocol.MethodApprovalsList, nil, &out)
	return out.Approvals, err
}

func (c *Client) ClearApprovals(ctx context.Context) error {
	return c.Call(ctx, protocol.MethodApprovalsClear, nil, nil)
}

func (c *Client) RespondApproval(ctx context.Context, reqID string, approved, cache bool) error {
	return c.Call(ctx, protocol.MethodApprovalRespond, protocol.ApprovalRespondParams{
		RequestID: reqID,
		Approved:  approved,
		Cache:     cache,
	}, nil)
}

func (c *Client) RunShell(ctx context.Context, command string) (protocol.ShellRunResult, error) {
	var out protocol.ShellRunResult
	err := c.Call(ctx, protocol.MethodShellRun, protocol.ShellRunParams{Command: command}, &out)
	return out, err
}

func (c *Client) InitAgentsDoc(ctx context.Context) (protocol.InitDocResult, error) {
	var out protocol.InitDocResult
	err := c.Call(ctx, protocol.MethodAgentsInit, nil, &out)
	return out, err
}

func (c *Client) ExportSession(ctx context.Context, path string) (protocol.ExportResult, error) {
	var out protocol.ExportResult
	err := c.Call(ctx, protocol.MethodSessionExport, protocol.ExportParams{Path: path}, &out)
	return out, err
}

func (c *Client) ListCheckpoints(ctx context.Context) (protocol.CheckpointListResult, error) {
	var out protocol.CheckpointListResult
	err := c.Call(ctx, protocol.MethodCheckpointList, nil, &out)
	return out, err
}

func (c *Client) Undo(ctx context.Context) (protocol.UndoResult, error) {
	var out protocol.UndoResult
	err := c.Call(ctx, protocol.MethodCheckpointUndo, nil, &out)
	return out, err
}

func (c *Client) SetSandbox(ctx context.Context, mode string) (protocol.SandboxSetResult, error) {
	var out protocol.SandboxSetResult
	err := c.Call(ctx, protocol.MethodSandboxSet, protocol.SandboxSetParams{Mode: mode}, &out)
	return out, err
}

func (c *Client) Fork(ctx context.Context) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MethodSessionFork, nil, &out)
	return out, err
}

func (c *Client) ListMCP(ctx context.Context) (protocol.MCPListResult, error) {
	var out protocol.MCPListResult
	err := c.Call(ctx, protocol.MethodMCPList, nil, &out)
	return out, err
}

func (c *Client) ListModels(ctx context.Context) (protocol.ModelsListResult, error) {
	var out protocol.ModelsListResult
	err := c.Call(ctx, protocol.MethodModelsList, nil, &out)
	return out, err
}

func (c *Client) ListEfforts(ctx context.Context) (protocol.EffortsListResult, error) {
	var out protocol.EffortsListResult
	err := c.Call(ctx, protocol.MethodEffortsList, nil, &out)
	return out, err
}

func (c *Client) ListProviders(ctx context.Context) (protocol.ProvidersListResult, error) {
	var out protocol.ProvidersListResult
	err := c.Call(ctx, protocol.MethodProviderList, nil, &out)
	return out, err
}

func (c *Client) SwitchProvider(ctx context.Context, id string) (protocol.ProviderSetResult, error) {
	var out protocol.ProviderSetResult
	err := c.Call(ctx, protocol.MethodProviderSet, protocol.ProviderSetParams{Provider: id}, &out)
	return out, err
}

func (c *Client) SetPermissions(ctx context.Context, level string) (protocol.PermissionsSetResult, error) {
	var out protocol.PermissionsSetResult
	err := c.Call(ctx, protocol.MethodPermissionsSet, protocol.PermissionsSetParams{Level: level}, &out)
	return out, err
}

func (c *Client) SetThinking(ctx context.Context, show bool) error {
	var out protocol.AckResult
	return c.Call(ctx, protocol.MethodThinkingSet, protocol.ThinkingSetParams{Show: show}, &out)
}

func (c *Client) Trace(ctx context.Context) (protocol.TraceResult, error) {
	var out protocol.TraceResult
	err := c.Call(ctx, protocol.MethodSessionTrace, nil, &out)
	return out, err
}

func (c *Client) Ps(ctx context.Context, id string) (protocol.PsResult, error) {
	var out protocol.PsResult
	err := c.Call(ctx, protocol.MethodSessionPs, protocol.PsParams{ID: id}, &out)
	return out, err
}

func (c *Client) Diff(ctx context.Context, id string) (protocol.DiffResult, error) {
	var out protocol.DiffResult
	err := c.Call(ctx, protocol.MethodSessionDiff, protocol.DiffParams{ID: id}, &out)
	return out, err
}

func (c *Client) Login(ctx context.Context, provider string) error {
	return c.Call(ctx, protocol.MethodAuthLogin, protocol.LoginParams{Provider: provider}, nil)
}

func (c *Client) Status(ctx context.Context) (protocol.StatusResult, error) {
	var out protocol.StatusResult
	err := c.Call(ctx, protocol.MethodStatusGet, nil, &out)
	return out, err
}

func (c *Client) Shutdown(ctx context.Context) error {
	return c.Call(ctx, protocol.MethodShutdown, nil, nil)
}
