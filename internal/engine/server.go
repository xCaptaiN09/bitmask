package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/xCaptaiN09/bitmask/internal/protocol"
)

// Server exposes Engine over NDJSON / JSON-RPC 2.0 on stdio or io.Pipe.
type Server struct {
	engine *Engine
}

// NewServer wraps engine for protocol serving.
func NewServer(engine *Engine) *Server {
	return &Server{engine: engine}
}

// Serve runs the JSON-RPC read loop until shutdown, EOF, or ctx cancellation.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	codec := protocol.NewCodec(r, w)
	s.engine.SetNotifier(func(method string, params any) {
		msg, err := protocol.NewNotification(method, params)
		if err != nil {
			return
		}
		_ = codec.Write(msg)
	})
	defer func() {
		s.engine.SetNotifier(nil)
		_ = s.engine.Close()
	}()

	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		msg, err := codec.Read()
		if err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return nil
			}
			_ = codec.Write(protocol.NewErrorResponse(nil, protocol.CodeParseError, err.Error()))
			continue
		}
		if msg.Method == "" {
			continue
		}
		resp, shouldExit := s.dispatch(ctx, msg)
		if msg.ID != nil {
			_ = codec.Write(resp)
		}
		if shouldExit {
			return nil
		}
	}
}

func (s *Server) dispatch(ctx context.Context, msg protocol.Message) (protocol.Message, bool) {
	okResp := func(v any) protocol.Message {
		r, err := protocol.NewResponse(msg.ID, v)
		if err != nil {
			return protocol.NewErrorResponse(msg.ID, protocol.CodeInternalError, err.Error())
		}
		return r
	}
	errResp := func(code int, err error) protocol.Message {
		return protocol.NewErrorResponse(msg.ID, code, err.Error())
	}

	switch msg.Method {
	case protocol.MethodSessionStart, protocol.MethodSessionNew:
		var p protocol.SessionStartParams
		if err := unmarshalOptional(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		snap, err := s.engine.StartSession(p)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(snap), false

	case protocol.MethodSessionResume:
		var p protocol.SessionResumeParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		snap, err := s.engine.ResumeSession(p.SessionID)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(snap), false

	case protocol.MethodSessionList:
		var p protocol.SessionListParams
		if err := unmarshalOptional(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		list, err := s.engine.ListSessions(p.RepoPath)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(protocol.SessionListResult{Sessions: list}), false

	case protocol.MethodTurnSubmit:
		var p protocol.TurnSubmitParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.SubmitTurn(ctx, p.Text)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodTurnCancel:
		cancelled := s.engine.CancelTurn()
		return okResp(protocol.AckResult{OK: cancelled}), false

	case protocol.MethodEffortSet:
		var p protocol.EffortSetParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.SetEffort(p.Effort, p.Confirm)
		if err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		return okResp(res), false

	case protocol.MethodModelSet:
		var p protocol.ModelSetParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.SetModel(p.Model, p.Confirm)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodModeSet:
		var p protocol.ModeSetParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		snap, err := s.engine.SetMode(p.Mode)
		if err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		return okResp(snap), false

	case protocol.MethodHandoffCreate:
		var p protocol.HandoffParams
		if err := unmarshalOptional(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.Handoff(p)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodCostGet:
		cost, err := s.engine.GetCost()
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(cost), false

	case protocol.MethodApprovalsList:
		return okResp(protocol.ApprovalsListResult{Approvals: s.engine.ListApprovals()}), false

	case protocol.MethodApprovalsClear:
		s.engine.ClearApprovals()
		return okResp(protocol.AckResult{OK: true}), false

	case protocol.MethodApprovalRespond:
		var p protocol.ApprovalRespondParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		if err := s.engine.RespondApproval(p.RequestID, p.Approved, p.Cache); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		return okResp(protocol.AckResult{OK: true}), false

	case protocol.MethodShellRun:
		var p protocol.ShellRunParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.RunUserShell(ctx, p.Command)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodAgentsInit:
		res, err := s.engine.InitAgentsDoc()
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodSessionExport:
		var p protocol.ExportParams
		if err := unmarshalOptional(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.ExportMarkdown(p.Path)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodCheckpointList:
		res, err := s.engine.ListCheckpoints()
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodCheckpointUndo:
		res, err := s.engine.Undo()
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodSandboxSet:
		var p protocol.SandboxSetParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.SetSandbox(p.Mode)
		if err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		return okResp(res), false

	case protocol.MethodSessionFork:
		snap, err := s.engine.Fork()
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(snap), false

	case protocol.MethodMCPList:
		return okResp(s.engine.ListMCP()), false

	case protocol.MethodModelsList:
		return okResp(s.engine.ListModels(ctx)), false

	case protocol.MethodEffortsList:
		return okResp(s.engine.ListEfforts(ctx)), false

	case protocol.MethodProviderList:
		return okResp(s.engine.ListProviders()), false

	case protocol.MethodProviderSet:
		var p protocol.ProviderSetParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.SwitchProvider(p.Provider)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodPermissionsSet:
		var p protocol.PermissionsSetParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.SetPermissions(p.Level)
		if err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		return okResp(res), false

	case protocol.MethodThinkingSet:
		var p protocol.ThinkingSetParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.SetThinking(p.Show)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodSessionTrace:
		res, err := s.engine.Trace()
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodSessionPs:
		var p protocol.PsParams
		if err := unmarshalOptional(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.Ps(p.ID)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodSessionDiff:
		var p protocol.DiffParams
		if err := unmarshalOptional(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.Diff(p.ID)
		if err != nil {
			return errResp(protocol.CodeInternalError, err), false
		}
		return okResp(res), false

	case protocol.MethodAuthLogin:
		var p protocol.LoginParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		res, err := s.engine.Login(p.Provider)
		if err != nil {
			return errResp(protocol.CodeInvalidParams, err), false
		}
		return okResp(res), false

	case protocol.MethodStatusGet:
		return okResp(s.engine.Status()), false

	case protocol.MethodShutdown:
		s.engine.CancelTurn()
		return okResp(protocol.AckResult{OK: true}), true

	default:
		return protocol.NewErrorResponse(msg.ID, protocol.CodeMethodNotFound, "unknown method: "+msg.Method), false
	}
}

func unmarshalOptional(raw json.RawMessage, out any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, out)
}
