package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Codec reads and writes line-delimited JSON-RPC 2.0 messages without a 64KB line limit.
type Codec struct {
	br *bufio.Reader
	w  io.Writer
	mu sync.Mutex
}

// NewCodec returns a thread-safe NDJSON codec over r and w.
func NewCodec(r io.Reader, w io.Writer) *Codec {
	return &Codec{
		br: bufio.NewReaderSize(r, 64*1024),
		w:  w,
	}
}

// Read decodes one NDJSON line into a Message.
func (c *Codec) Read() (Message, error) {
	for {
		line, err := c.br.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				var msg Message
				if uerr := json.Unmarshal(trimmed, &msg); uerr != nil {
					return Message{}, fmt.Errorf("decode protocol message: %w", uerr)
				}
				return msg, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return Message{}, io.EOF
		}
		if err != nil {
			return Message{}, err
		}
	}
}

// Write encodes msg as one compact JSON line with HTML escaping disabled.
func (c *Codec) Write(msg Message) error {
	if msg.JSONRPC == "" {
		msg.JSONRPC = Version
	}
	raw, err := MarshalJSON(msg)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.w.Write(raw)
	return err
}

// MarshalJSON encodes v canonically with SetEscapeHTML(false) and no trailing newline.
func MarshalJSON(v any) ([]byte, error) {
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

// NewResponse builds a JSON-RPC success response message.
func NewResponse(id *int64, result any) (Message, error) {
	var raw json.RawMessage
	if result != nil {
		b, err := MarshalJSON(result)
		if err != nil {
			return Message{}, err
		}
		raw = json.RawMessage(b)
	}
	return Message{JSONRPC: Version, ID: id, Result: raw}, nil
}

// NewErrorResponse builds a JSON-RPC error response message.
func NewErrorResponse(id *int64, code int, msg string) Message {
	return Message{
		JSONRPC: Version,
		ID:      id,
		Error:   &RPCError{Code: code, Message: msg},
	}
}

// NewNotification builds a JSON-RPC notification message (no ID).
func NewNotification(method string, params any) (Message, error) {
	var raw json.RawMessage
	if params != nil {
		b, err := MarshalJSON(params)
		if err != nil {
			return Message{}, err
		}
		raw = json.RawMessage(b)
	}
	return Message{JSONRPC: Version, Method: method, Params: raw}, nil
}
