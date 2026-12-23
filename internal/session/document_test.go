package session

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestImageBlockRoundTrip(t *testing.T) {
	b := ContentBlock{Type: BlockImage, MediaType: "image/png", ImageData: "aGVsbG8="}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var back ContentBlock
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Type != BlockImage || back.MediaType != "image/png" || back.ImageData != "aGVsbG8=" {
		t.Fatalf("image round-trip lost data: %+v", back)
	}
}

func TestDocumentBlockWireAndValidation(t *testing.T) {
	b := ContentBlock{Type: BlockDocument, MediaType: "application/pdf", ImageData: "aGVsbG8=", Name: "spec.pdf"}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"document","media_type":"application/pdf","data":"aGVsbG8=","name":"spec.pdf"}`
	if string(raw) != want {
		t.Fatalf("document wire wrong:\n got %s\nwant %s", raw, want)
	}
	var back ContentBlock
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Type != BlockDocument || back.MediaType != "application/pdf" || back.ImageData != "aGVsbG8=" || back.Name != "spec.pdf" {
		t.Fatalf("document round-trip wrong: %+v", back)
	}
	ev := Event{
		Seq: 2, Type: EventUserMessage,
		UserMessage: &MessagePayload{Blocks: []ContentBlock{
			{Type: BlockText, Text: "read this"},
			b,
		}},
	}
	if err := ValidateEvent(ev); err != nil {
		t.Fatalf("document block must validate: %v", err)
	}
	bad := b
	bad.MediaType = "application/zip"
	evBad := ev
	evBad.UserMessage = &MessagePayload{Blocks: []ContentBlock{bad}}
	if err := ValidateEvent(evBad); err == nil || !strings.Contains(err.Error(), "unsupported document media_type") {
		t.Fatalf("unsupported document media must fail validation, got %v", err)
	}
}