package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/engine"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
	"github.com/xCaptaiN09/bitmask/internal/provider"
	"github.com/xCaptaiN09/bitmask/internal/session"
)

// TestPDFEndToEndThroughTUI wires the real engine + real Gemini/Antigravity
// adapter + real TUI model over io.Pipe (the production path) and drives a
// dropped-PDF turn through Update and View. It guards against panics in either
// the turn pipeline or the transcript rendering. Test-only imports of engine
// and provider do not affect the production protocol-separation invariant.
func TestPDFEndToEndThroughTUI(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"let me look\",\"thought\":true,\"thoughtSignature\":\"sig\"}]}}],\"modelVersion\":\"gemini-helium-xhigh\"}}\n\n")
		fmt.Fprint(w, "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Yes, I can see the PDF you attached.\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":1200,\"candidatesTokenCount\":20,\"thoughtsTokenCount\":8},\"modelVersion\":\"gemini-helium-xhigh\"}}\n\n")
	}))
	defer srv.Close()

	dir := t.TempDir()
	pdf := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(pdf, []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	prov := provider.NewGeminiClient(provider.GeminiConfig{BaseURL: srv.URL, Antigravity: true, ProjectID: "p"})
	eng, err := engine.New(engine.Options{
		Config: config.Config{
			Provider: "antigravity", Model: "gemini-helium-xhigh", Mode: session.ModeGuided,
			WorkDir: dir, SessionsDir: filepath.Join(dir, "sessions"), AutoApprove: true,
		},
		Provider: prov,
	})
	if err != nil {
		t.Fatal(err)
	}

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = engine.NewServer(eng).Serve(ctx, c2sR, s2cW)
		_ = s2cW.Close()
	}()
	events := make(chan protocol.Message, 512)
	client := engine.NewClient(s2cR, c2sW, func(msg protocol.Message) {
		select {
		case events <- msg:
		default:
		}
	})
	defer func() {
		_ = client.Shutdown(context.Background())
		_ = c2sW.Close()
		cancel()
		<-srvDone
	}()

	snap, err := client.StartSession(ctx, protocol.SessionStartParams{})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{Client: client, InitialSnap: snap, Events: events, RepoPath: dir})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Drop the PDF, type a prompt, submit.
	next, _ = m.Update(tea.PasteMsg{Content: pdf})
	m = next.(Model)
	m = typeText(m, "can you see this ")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(next.(Model), cmd)

	// Pump engine notifications through Update + View until the turn ends.
	deadline := time.After(8 * time.Second)
	for {
		select {
		case msg := <-events:
			next, _ := m.Update(protoMsg{msg: msg})
			m = next.(Model)
			_ = m.View() // catch rendering panics
			if msg.Method == protocol.NotifyTurnDone {
				var td protocol.TurnDoneNotification
				if err := json.Unmarshal(msg.Params, &td); err != nil {
					t.Fatal(err)
				}
				if td.Error != "" {
					t.Fatalf("turn failed: %s", td.Error)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for turn_done")
		}
	}
}