package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// TestPDFSubmitAntigravityNoPanic reproduces the drag&drop PDF crash:
// a real PDF mention through the antigravity envelope must complete a turn.
func TestPDFSubmitAntigravityNoPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Yes, I can see the PDF.\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":900,\"candidatesTokenCount\":12,\"thoughtsTokenCount\":0},\"modelVersion\":\"gemini-helium-xhigh\"}}\n\n")
	}))
	defer srv.Close()

	dir := t.TempDir()
	pdf := filepath.Join(dir, "my report.pdf")
	// minimal valid-ish PDF bytes
	if err := os.WriteFile(pdf, []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	prov := provider.NewGeminiClient(provider.GeminiConfig{
		BaseURL: srv.URL, Antigravity: true, ProjectID: "test-project",
	})

	var mu sync.Mutex
	var doneErr string
	doneCh := make(chan struct{}, 1)
	e, err := New(Options{
		Config: config.Config{
			Provider: "antigravity", Model: "gemini-helium-xhigh", Mode: session.ModeGuided,
			WorkDir: dir, SessionsDir: filepath.Join(dir, "sessions"), AutoApprove: true,
		},
		Provider: prov,
		Notify: func(method string, params any) {
			if method == protocol.NotifyTurnDone {
				if td, ok := params.(protocol.TurnDoneNotification); ok {
					mu.Lock()
					doneErr = td.Error
					mu.Unlock()
					select {
					case doneCh <- struct{}{}:
					default:
					}
				}
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if _, err := e.StartSession(protocol.SessionStartParams{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SubmitTurn(context.Background(), "can you see this @\""+pdf+"\""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneCh:
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	if doneErr != "" {
		t.Fatalf("turn error: %s", doneErr)
	}
}