package protocol_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/protocol"
)

func TestCodecRoundTripLargeAndNoHTMLEscape(t *testing.T) {
	var buf bytes.Buffer
	codec := protocol.NewCodec(&buf, &buf)

	id := int64(42)
	big := strings.Repeat("a < b && c > d\n", 8000) // >100KB
	params, err := protocol.MarshalJSON(protocol.TurnSubmitParams{Text: big})
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	if err := codec.Write(protocol.Message{
		JSONRPC: protocol.Version,
		ID:      &id,
		Method:  protocol.MethodTurnSubmit,
		Params:  json.RawMessage(params),
	}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if !bytes.Contains(buf.Bytes(), []byte("a < b && c > d")) {
		t.Fatalf("expected HTML characters unescaped")
	}

	got, err := codec.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.ID == nil || *got.ID != 42 || got.Method != protocol.MethodTurnSubmit {
		t.Fatalf("unexpected message: %+v", got)
	}
	var decoded protocol.TurnSubmitParams
	if err := json.Unmarshal(got.Params, &decoded); err != nil {
		t.Fatalf("unmarshal params: %v", err)
	}
	if decoded.Text != big {
		t.Fatalf("large payload mismatch: got %d want %d", len(decoded.Text), len(big))
	}
}
