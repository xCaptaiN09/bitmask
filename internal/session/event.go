package session

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Mode identifies the immutable toolset mode locked at session.start.
type Mode string

const (
	ModeFrontier Mode = "frontier" // bash + invoke
	ModeGuided   Mode = "guided"   // bash, read, edit, write + invoke
)

// EventType identifies an append-only event record in the session log.
type EventType string

const (
	EventSessionStart     EventType = "session.start"
	EventUserMessage      EventType = "message.user"
	EventAssistantMessage EventType = "message.assistant"
	EventToolResult       EventType = "tool.result"
	EventUsage            EventType = "usage.recorded"
	EventHandoffMarker    EventType = "handoff.marker"
)

// Role identifies a message role in the rendered conversation.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// BlockType identifies a typed content block in a message.
type BlockType string

const (
	BlockText             BlockType = "text"
	BlockThinking         BlockType = "thinking"
	BlockRedactedThinking BlockType = "redacted_thinking"
	BlockToolUse          BlockType = "tool_use"
	BlockToolResult       BlockType = "tool_result"
	BlockImage            BlockType = "image"
	BlockDocument         BlockType = "document"
)

// Event is one immutable, hash-chained record in the NDJSON session log.
// Exactly the payload pointer matching Type must be non-nil.
type Event struct {
	Seq              int64                `json:"seq"`
	PrevHash         string               `json:"prev_hash"`
	Hash             string               `json:"hash"`
	TS               string               `json:"ts"`
	Type             EventType            `json:"type"`
	SessionStart     *SessionStartPayload `json:"session_start,omitempty"`
	UserMessage      *MessagePayload      `json:"user_message,omitempty"`
	AssistantMessage *MessagePayload      `json:"assistant_message,omitempty"`
	ToolResult       *ToolResultPayload   `json:"tool_result,omitempty"`
	Usage            *UsagePayload        `json:"usage,omitempty"`
	Handoff          *HandoffPayload      `json:"handoff,omitempty"`
}

// SessionStartPayload stores the immutable configuration of a thread.
// Nothing here may contain volatile data such as timestamps or git status.
// RepoPath and SessionID are persisted for local resume/listing but never
// serialized into rendered model requests.
type SessionStartPayload struct {
	SessionID       string      `json:"session_id"`
	RepoPath        string      `json:"repo_path,omitempty"`
	Mode            Mode        `json:"mode"`
	Provider        string      `json:"provider"`
	Model           string      `json:"model"`
	MaxTokens       int         `json:"max_tokens,omitempty"`
	System          []TextBlock `json:"system"`
	Tools           []ToolDef   `json:"tools"`
	ParentSessionID string      `json:"parent_session_id,omitempty"`
	ParentEventHash string      `json:"parent_event_hash,omitempty"`
}

// TextBlock is a deterministic text block used in immutable system prompts.
type TextBlock struct {
	Type BlockType `json:"type"`
	Text string    `json:"text"`
}

// ToolDef defines one frozen tool declaration.
type ToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// MessagePayload holds ordered content blocks for a user or assistant message.
type MessagePayload struct {
	Blocks []ContentBlock `json:"blocks"`
}

// ContentBlock represents one ordered content block.
// MarshalJSON emits a minimal explicit struct per Type so JSON keys stay
// byte-deterministic and empty strings on text/tool_result are preserved.
type ContentBlock struct {
	Type      BlockType       `json:"type"`
	Text      string          `json:"text,omitempty"`
	Thinking  string          `json:"thinking,omitempty"`
	Signature string          `json:"signature,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
	MediaType string          `json:"media_type,omitempty"`
	ImageData string          `json:"image_data,omitempty"`
}

type textBlockWire struct {
	Type BlockType `json:"type"`
	Text string    `json:"text"`
}

type thinkingBlockWire struct {
	Type      BlockType `json:"type"`
	Thinking  string    `json:"thinking"`
	Signature string    `json:"signature,omitempty"`
}

type redactedThinkingBlockWire struct {
	Type BlockType       `json:"type"`
	Data json.RawMessage `json:"data"`
}

type toolUseBlockWire struct {
	Type      BlockType       `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	Signature string          `json:"signature,omitempty"`
}

type toolResultBlockWire struct {
	Type      BlockType `json:"type"`
	ToolUseID string    `json:"tool_use_id"`
	Content   string    `json:"content"`
	IsError   bool      `json:"is_error,omitempty"`
}

type imageBlockWire struct {
	Type      BlockType `json:"type"`
	MediaType string    `json:"media_type"`
	Data      string    `json:"data"`
}

type documentBlockWire struct {
	Type      BlockType `json:"type"`
	MediaType string    `json:"media_type"`
	Data      string    `json:"data"`
	Name      string    `json:"name,omitempty"`
}

// MarshalJSON serializes each content block with an explicit wire struct.
func (b ContentBlock) MarshalJSON() ([]byte, error) {
	switch b.Type {
	case BlockText:
		return marshalCanonicalJSON(textBlockWire{Type: b.Type, Text: b.Text})
	case BlockThinking:
		return marshalCanonicalJSON(thinkingBlockWire{Type: b.Type, Thinking: b.Thinking, Signature: b.Signature})
	case BlockRedactedThinking:
		if len(b.Data) == 0 {
			return nil, errors.New("redacted_thinking block missing data")
		}
		return marshalCanonicalJSON(redactedThinkingBlockWire{Type: b.Type, Data: b.Data})
	case BlockToolUse:
		input, err := compactJSONObject(b.Input)
		if err != nil {
			return nil, fmt.Errorf("tool_use block %q input: %w", b.ID, err)
		}
		return marshalCanonicalJSON(toolUseBlockWire{Type: b.Type, ID: b.ID, Name: b.Name, Input: input, Signature: b.Signature})
	case BlockToolResult:
		return marshalCanonicalJSON(toolResultBlockWire{
			Type:      b.Type,
			ToolUseID: b.ToolUseID,
			Content:   b.Content,
			IsError:   b.IsError,
		})
	case BlockImage:
		return marshalCanonicalJSON(imageBlockWire{Type: b.Type, MediaType: b.MediaType, Data: b.ImageData})
	case BlockDocument:
		return marshalCanonicalJSON(documentBlockWire{Type: b.Type, MediaType: b.MediaType, Data: b.ImageData, Name: b.Name})
	default:
		return nil, fmt.Errorf("unknown content block type %q", b.Type)
	}
}

// UnmarshalJSON decodes the explicit per-type wire structs back into a
// ContentBlock so image/document base64 payloads survive log reads.
func (b *ContentBlock) UnmarshalJSON(raw []byte) error {
	var probe struct {
		Type BlockType `json:"type"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return err
	}
	switch probe.Type {
	case BlockText:
		var w textBlockWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return err
		}
		*b = ContentBlock{Type: w.Type, Text: w.Text}
	case BlockThinking:
		var w thinkingBlockWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return err
		}
		*b = ContentBlock{Type: w.Type, Thinking: w.Thinking, Signature: w.Signature}
	case BlockRedactedThinking:
		var w redactedThinkingBlockWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return err
		}
		*b = ContentBlock{Type: w.Type, Data: w.Data}
	case BlockToolUse:
		var w toolUseBlockWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return err
		}
		*b = ContentBlock{Type: w.Type, ID: w.ID, Name: w.Name, Input: w.Input, Signature: w.Signature}
	case BlockToolResult:
		var w toolResultBlockWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return err
		}
		*b = ContentBlock{Type: w.Type, ToolUseID: w.ToolUseID, Content: w.Content, IsError: w.IsError}
	case BlockImage:
		var w imageBlockWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return err
		}
		*b = ContentBlock{Type: w.Type, MediaType: w.MediaType, ImageData: w.Data}
	case BlockDocument:
		var w documentBlockWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return err
		}
		*b = ContentBlock{Type: w.Type, MediaType: w.MediaType, ImageData: w.Data, Name: w.Name}
	default:
		return fmt.Errorf("unknown content block type %q", probe.Type)
	}
	return nil
}

// ToolResultPayload stores a single tool execution result.
// Meta is persisted for replay, residency seeding, and TUI diffs, but never
// serialized into rendered model requests.
type ToolResultPayload struct {
	ToolUseID string          `json:"tool_use_id"`
	ToolName  string          `json:"tool_name"`
	Content   string          `json:"content"`
	IsError   bool            `json:"is_error,omitempty"`
	Meta      *ToolResultMeta `json:"meta,omitempty"`
}

// ToolResultMeta stores non-rendered execution metadata.
type ToolResultMeta struct {
	ArgsHash  string `json:"args_hash,omitempty"`
	Path      string `json:"path,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Range     string `json:"range,omitempty"`
	SpillPath string `json:"spill_path,omitempty"`
	Diff      string `json:"diff,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Deduped   bool   `json:"deduped,omitempty"`
	Volatile  bool   `json:"volatile,omitempty"`
}

// UsagePayload stores normalized per-turn token usage and cost accounting.
// InputTokens is strictly uncached input tokens across all providers;
// CacheReadTokens and CacheWriteTokens are tracked separately.
type UsagePayload struct {
	Turn                 int     `json:"turn"`
	Model                string  `json:"model"`
	RequestPrefixHash    string  `json:"request_prefix_hash,omitempty"`
	InputTokens          int     `json:"input_tokens"`
	OutputTokens         int     `json:"output_tokens"`
	CacheReadTokens      int     `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens     int     `json:"cache_write_tokens,omitempty"`
	EstimatedInputTokens int     `json:"estimated_input_tokens,omitempty"`
	CostUSD              float64 `json:"cost_usd,omitempty"`
	CacheStatus          string  `json:"cache_status,omitempty"`
	Kind                 string  `json:"kind,omitempty"` // "" | keepalive | subagent
}

// HandoffPayload records a handoff boundary without mutating prior messages.
type HandoffPayload struct {
	TargetSessionID string `json:"target_session_id,omitempty"`
	Reason          string `json:"reason"`
	SummaryRef      string `json:"summary_ref,omitempty"`
}

// ComputeEventHash returns the lowercase hex SHA-256 of ev with Hash cleared.
func ComputeEventHash(ev Event) (string, error) {
	ev.Hash = ""
	raw, err := marshalCanonicalJSON(ev)
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}

// ValidateEvent checks event payload presence and structural invariants.
func ValidateEvent(ev Event) error {
	present := 0
	if ev.SessionStart != nil {
		present++
	}
	if ev.UserMessage != nil {
		present++
	}
	if ev.AssistantMessage != nil {
		present++
	}
	if ev.ToolResult != nil {
		present++
	}
	if ev.Usage != nil {
		present++
	}
	if ev.Handoff != nil {
		present++
	}
	if present != 1 {
		return fmt.Errorf("event type %q must have exactly 1 payload set, got %d", ev.Type, present)
	}

	switch ev.Type {
	case EventSessionStart:
		p := ev.SessionStart
		if p == nil {
			return errors.New("session.start missing payload")
		}
		if strings.TrimSpace(p.SessionID) == "" {
			return errors.New("session.start missing session_id")
		}
		if p.Mode != ModeFrontier && p.Mode != ModeGuided {
			return fmt.Errorf("session.start invalid mode %q", p.Mode)
		}
		if strings.TrimSpace(p.Provider) == "" || strings.TrimSpace(p.Model) == "" {
			return errors.New("session.start missing provider or model")
		}
		for i, blk := range p.System {
			if blk.Type != BlockText {
				return fmt.Errorf("session.start system[%d] must have type %q, got %q", i, BlockText, blk.Type)
			}
		}
		for i, tool := range p.Tools {
			if strings.TrimSpace(tool.Name) == "" {
				return fmt.Errorf("session.start tools[%d] missing name", i)
			}
			if _, err := compactJSONObject(tool.InputSchema); err != nil {
				return fmt.Errorf("session.start tools[%d] (%s) schema: %w", i, tool.Name, err)
			}
		}
		return nil

	case EventUserMessage:
		if ev.UserMessage == nil {
			return errors.New("message.user missing payload")
		}
		return validateMessageBlocks(RoleUser, ev.UserMessage.Blocks)

	case EventAssistantMessage:
		if ev.AssistantMessage == nil {
			return errors.New("message.assistant missing payload")
		}
		return validateMessageBlocks(RoleAssistant, ev.AssistantMessage.Blocks)

	case EventToolResult:
		p := ev.ToolResult
		if p == nil {
			return errors.New("tool.result missing payload")
		}
		if strings.TrimSpace(p.ToolUseID) == "" {
			return errors.New("tool.result missing tool_use_id")
		}
		if strings.TrimSpace(p.ToolName) == "" {
			return errors.New("tool.result missing tool_name")
		}
		return nil

	case EventUsage:
		p := ev.Usage
		if p == nil {
			return errors.New("usage.recorded missing payload")
		}
		if p.Turn < 0 || p.InputTokens < 0 || p.OutputTokens < 0 || p.CacheReadTokens < 0 || p.CacheWriteTokens < 0 || p.EstimatedInputTokens < 0 {
			return errors.New("usage.recorded counts must be non-negative")
		}
		if p.CostUSD < 0 {
			return errors.New("usage.recorded cost_usd must be non-negative")
		}
		return nil

	case EventHandoffMarker:
		p := ev.Handoff
		if p == nil {
			return errors.New("handoff.marker missing payload")
		}
		if strings.TrimSpace(p.Reason) == "" {
			return errors.New("handoff.marker missing reason")
		}
		return nil

	default:
		return fmt.Errorf("unknown event type %q", ev.Type)
	}
}

func validateMessageBlocks(role Role, blocks []ContentBlock) error {
	if len(blocks) == 0 {
		return fmt.Errorf("%s message must contain at least one block", role)
	}
	for i, b := range blocks {
		switch b.Type {
		case BlockText:
			continue
		case BlockThinking:
			if role != RoleAssistant {
				return fmt.Errorf("%s message block[%d]: thinking only allowed for assistant", role, i)
			}
		case BlockRedactedThinking:
			if role != RoleAssistant {
				return fmt.Errorf("%s message block[%d]: redacted_thinking only allowed for assistant", role, i)
			}
			if len(bytes.TrimSpace(b.Data)) == 0 || !json.Valid(b.Data) {
				return fmt.Errorf("%s message block[%d]: redacted_thinking data must be valid JSON", role, i)
			}
		case BlockToolUse:
			if role != RoleAssistant {
				return fmt.Errorf("%s message block[%d]: tool_use only allowed for assistant", role, i)
			}
			if strings.TrimSpace(b.ID) == "" || strings.TrimSpace(b.Name) == "" {
				return fmt.Errorf("%s message block[%d]: tool_use missing id or name", role, i)
			}
			if _, err := compactJSONObject(b.Input); err != nil {
				return fmt.Errorf("%s message block[%d]: tool_use input: %w", role, i, err)
			}
		case BlockToolResult:
			if role != RoleUser {
				return fmt.Errorf("%s message block[%d]: tool_result only allowed for user", role, i)
			}
			if strings.TrimSpace(b.ToolUseID) == "" {
				return fmt.Errorf("%s message block[%d]: tool_result missing tool_use_id", role, i)
			}
		case BlockImage:
			if role != RoleUser {
				return fmt.Errorf("%s message block[%d]: image only allowed for user", role, i)
			}
			switch b.MediaType {
			case "image/png", "image/jpeg", "image/gif", "image/webp":
			default:
				return fmt.Errorf("%s message block[%d]: unsupported image media_type %q", role, i, b.MediaType)
			}
			if strings.TrimSpace(b.ImageData) == "" {
				return fmt.Errorf("%s message block[%d]: image missing data", role, i)
			}
		case BlockDocument:
			if role != RoleUser {
				return fmt.Errorf("%s message block[%d]: document only allowed for user", role, i)
			}
			if b.MediaType != "application/pdf" {
				return fmt.Errorf("%s message block[%d]: unsupported document media_type %q", role, i, b.MediaType)
			}
			if strings.TrimSpace(b.ImageData) == "" {
				return fmt.Errorf("%s message block[%d]: document missing data", role, i)
			}
		default:
			return fmt.Errorf("%s message block[%d]: unknown type %q", role, i, b.Type)
		}
	}
	return nil
}

// normalizeEvent copies mutable raw JSON slices into compacted canonical form
// while preserving exact JSON key order.
func normalizeEvent(ev Event) (Event, error) {
	switch ev.Type {
	case EventSessionStart:
		if ev.SessionStart == nil {
			break
		}
		cp := *ev.SessionStart
		if cp.System == nil {
			cp.System = []TextBlock{}
		} else {
			sys := make([]TextBlock, len(cp.System))
			copy(sys, cp.System)
			cp.System = sys
		}
		if cp.Tools == nil {
			cp.Tools = []ToolDef{}
		} else {
			tools := make([]ToolDef, len(cp.Tools))
			for i, t := range cp.Tools {
				schema, err := compactJSONObject(t.InputSchema)
				if err != nil {
					return Event{}, fmt.Errorf("tools[%d] (%s) schema: %w", i, t.Name, err)
				}
				t.InputSchema = schema
				tools[i] = t
			}
			cp.Tools = tools
		}
		ev.SessionStart = &cp

	case EventUserMessage:
		if ev.UserMessage != nil {
			blocks, err := normalizeBlocks(ev.UserMessage.Blocks)
			if err != nil {
				return Event{}, err
			}
			ev.UserMessage = &MessagePayload{Blocks: blocks}
		}

	case EventAssistantMessage:
		if ev.AssistantMessage != nil {
			blocks, err := normalizeBlocks(ev.AssistantMessage.Blocks)
			if err != nil {
				return Event{}, err
			}
			ev.AssistantMessage = &MessagePayload{Blocks: blocks}
		}
	}
	return ev, nil
}

func normalizeBlocks(src []ContentBlock) ([]ContentBlock, error) {
	out := make([]ContentBlock, len(src))
	for i, b := range src {
		switch b.Type {
		case BlockToolUse:
			input, err := compactJSONObject(b.Input)
			if err != nil {
				return nil, fmt.Errorf("blocks[%d] tool_use input: %w", i, err)
			}
			b.Input = input
		case BlockRedactedThinking:
			if len(bytes.TrimSpace(b.Data)) > 0 {
				var buf bytes.Buffer
				if err := json.Compact(&buf, b.Data); err != nil {
					return nil, fmt.Errorf("blocks[%d] redacted_thinking data: %w", i, err)
				}
				b.Data = json.RawMessage(buf.Bytes())
			}
		}
		out[i] = b
	}
	return out, nil
}

func compactJSONObject(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage(`{}`), nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if len(out) == 0 || out[0] != '{' {
		return nil, errors.New("expected JSON object")
	}
	return json.RawMessage(out), nil
}

func marshalCanonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if len(out) > 0 && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
	}
	return out, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
