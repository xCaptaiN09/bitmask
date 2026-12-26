package tui

import (
	"runtime"
	"strings"
	"testing"

	"github.com/xCaptaiN09/bitmask/internal/protocol"
)

// TestStreamBuilderSurvivesModelCopies regression-tests the heap-corruption /
// "strings.Builder copied by value" crash that occurred when a large reply
// (e.g. an echoed PDF/image) streamed while Bubble Tea copied the value Model
// on every Update. The stream/thinking buffers must not be embedded by value.
//
// Each iteration copies the Model to a distinct heap location (as the runtime
// does), writes a large delta, and forces GC so any dangling Builder.addr
// pointer would be scanned. With a value strings.Builder this panics or
// corrupts the heap; with a pointer it is stable.
func TestStreamBuilderSurvivesModelCopies(t *testing.T) {
	m := New(Config{Client: &fakeClient{}})

	chunk := strings.Repeat("x", 8*1024)
	var want strings.Builder
	// Keep prior copies alive briefly on the heap, then drop them so their
	// spans are freed and reused — the exact condition that exposed the bug.
	var graveyard []Model
	for i := 0; i < 12; i++ {
		msg, err := protocol.NewNotification(protocol.NotifyStream, protocol.StreamNotification{
			Type: "text_delta", Text: chunk,
		})
		if err != nil {
			t.Fatalf("notification: %v", err)
		}
		next, _ := m.Update(protoMsg{msg: msg})
		m = next.(Model)
		want.WriteString(chunk)
		graveyard = append(graveyard, m)
		if len(graveyard) > 3 {
			graveyard = graveyard[1:]
		}
		runtime.GC()
	}

	if got := m.streamBuf.String(); got != want.String() {
		t.Fatalf("stream buffer mismatch: got %d bytes, want %d", len(got), want.Len())
	}

	// Flush via turn completion and confirm the transcript captured the text.
	done, err := protocol.NewNotification(protocol.NotifyTurnDone, protocol.TurnDoneNotification{
		SessionID: m.snap.SessionID, StopReason: "end_turn",
	})
	if err != nil {
		t.Fatalf("turn_done: %v", err)
	}
	next, _ := m.Update(protoMsg{msg: done})
	m = next.(Model)
	runtime.GC()

	found := false
	for _, e := range m.entries {
		if e.kind == entryAssistant && e.text == want.String() {
			found = true
		}
	}
	if !found {
		t.Fatalf("assistant transcript entry missing full streamed text (%d bytes)", want.Len())
	}
	if m.streamBuf.Len() != 0 {
		t.Fatalf("stream buffer not reset after turn done: %d bytes", m.streamBuf.Len())
	}
}
