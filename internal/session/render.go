package session

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
)

// CanonicalHeader holds the immutable prompt prefix fields in wire order.
type CanonicalHeader struct {
	Tools  []ToolDef   `json:"tools"`
	System []TextBlock `json:"system"`
}

// CanonicalMessage represents one wire-order conversation message.
type CanonicalMessage struct {
	Role    Role           `json:"role"`
	Content []ContentBlock `json:"content"`
}

// CanonicalRequest enforces strict tools -> system -> messages serialization order.
type CanonicalRequest struct {
	Tools    []ToolDef          `json:"tools"`
	System   []TextBlock        `json:"system"`
	Messages []CanonicalMessage `json:"messages"`
}

// RenderedRequest is the pure deterministic output of Render(events).
type RenderedRequest struct {
	SessionID      string
	Mode           Mode
	Provider       string
	Model          string
	MaxTokens      int
	PendingToolIDs []string
	Canonical      CanonicalRequest
	HeaderBytes    []byte
	HeaderSHA256   string
	Body           []byte
	Prefix         []byte
	PrefixSHA256   string
}

// Ready reports whether the rendered request represents a complete turn
// boundary safe to send to a model API (at least one message and no pending tool results).
func (r RenderedRequest) Ready() bool {
	return len(r.Canonical.Messages) > 0 && len(r.PendingToolIDs) == 0
}

// Render projects an append-only event slice into a byte-deterministic request.
// It never mutates prior messages and rejects duplicate session.start events or
// mismatched tool_use/tool_result pairing.
func Render(events []Event) (RenderedRequest, error) {
	if len(events) == 0 {
		return RenderedRequest{}, errors.New("cannot render empty session log")
	}
	if events[0].Type != EventSessionStart || events[0].SessionStart == nil {
		return RenderedRequest{}, fmt.Errorf("first event must be %q, got %q", EventSessionStart, events[0].Type)
	}

	start, err := normalizeEvent(events[0])
	if err != nil {
		return RenderedRequest{}, err
	}
	if err := ValidateEvent(start); err != nil {
		return RenderedRequest{}, err
	}

	header := CanonicalHeader{
		Tools:  start.SessionStart.Tools,
		System: start.SessionStart.System,
	}
	headerBytes, err := marshalCanonicalJSON(header)
	if err != nil {
		return RenderedRequest{}, fmt.Errorf("marshal canonical header: %w", err)
	}

	messages := []CanonicalMessage{}
	var pending []string
	inToolResultGroup := false

	for i := 1; i < len(events); i++ {
		ev, err := normalizeEvent(events[i])
		if err != nil {
			return RenderedRequest{}, fmt.Errorf("event %d: %w", i+1, err)
		}
		if err := ValidateEvent(ev); err != nil {
			return RenderedRequest{}, fmt.Errorf("event %d: %w", i+1, err)
		}

		switch ev.Type {
		case EventSessionStart:
			return RenderedRequest{}, fmt.Errorf("event %d: duplicate %q", i+1, EventSessionStart)

		case EventUserMessage:
			if len(pending) > 0 {
				return RenderedRequest{}, fmt.Errorf("event %d: user message arrived with pending tool_use IDs %v", i+1, pending)
			}
			messages = append(messages, CanonicalMessage{
				Role:    RoleUser,
				Content: ev.UserMessage.Blocks,
			})
			inToolResultGroup = false

		case EventAssistantMessage:
			if len(pending) > 0 {
				return RenderedRequest{}, fmt.Errorf("event %d: assistant message arrived with pending tool_use IDs %v", i+1, pending)
			}
			messages = append(messages, CanonicalMessage{
				Role:    RoleAssistant,
				Content: ev.AssistantMessage.Blocks,
			})
			inToolResultGroup = false
			for _, b := range ev.AssistantMessage.Blocks {
				if b.Type == BlockToolUse {
					if slices.Contains(pending, b.ID) {
						return RenderedRequest{}, fmt.Errorf("event %d: duplicate tool_use id %q", i+1, b.ID)
					}
					pending = append(pending, b.ID)
				}
			}

		case EventToolResult:
			tr := ev.ToolResult
			idx := slices.Index(pending, tr.ToolUseID)
			if idx < 0 {
				return RenderedRequest{}, fmt.Errorf("event %d: unexpected tool_result for tool_use_id %q", i+1, tr.ToolUseID)
			}
			pending = slices.Delete(pending, idx, idx+1)
			blk := ContentBlock{
				Type:      BlockToolResult,
				ToolUseID: tr.ToolUseID,
				Content:   tr.Content,
				IsError:   tr.IsError,
			}
			if inToolResultGroup && len(messages) > 0 {
				last := &messages[len(messages)-1]
				last.Content = append(last.Content, blk)
			} else {
				messages = append(messages, CanonicalMessage{
					Role:    RoleUser,
					Content: []ContentBlock{blk},
				})
				inToolResultGroup = true
			}

		case EventUsage, EventHandoffMarker:
			// Accounting and handoff markers do not affect rendered prompt bytes.
		}
	}

	canonical := CanonicalRequest{
		Tools:    header.Tools,
		System:   header.System,
		Messages: messages,
	}
	body, err := marshalCanonicalJSON(canonical)
	if err != nil {
		return RenderedRequest{}, fmt.Errorf("marshal canonical request: %w", err)
	}
	prefix, err := CanonicalPrefix(body)
	if err != nil {
		return RenderedRequest{}, err
	}

	return RenderedRequest{
		SessionID:      start.SessionStart.SessionID,
		Mode:           start.SessionStart.Mode,
		Provider:       start.SessionStart.Provider,
		Model:          start.SessionStart.Model,
		MaxTokens:      start.SessionStart.MaxTokens,
		PendingToolIDs: pending,
		Canonical:      canonical,
		HeaderBytes:    headerBytes,
		HeaderSHA256:   sha256Hex(headerBytes),
		Body:           body,
		Prefix:         prefix,
		PrefixSHA256:   sha256Hex(prefix),
	}, nil
}

// CanonicalPrefix strips only the trailing "]}" delimiters closing the messages
// array and root object so prefix monotonicity can be asserted with bytes.HasPrefix.
func CanonicalPrefix(body []byte) ([]byte, error) {
	suffix := []byte("]}")
	if !bytes.HasSuffix(body, suffix) {
		return nil, errors.New("canonical body does not end with \"]}\"")
	}
	return body[:len(body)-len(suffix)], nil
}
