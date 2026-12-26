package provider

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/crash"
)

type sseEvent struct {
	Event string
	Data  string
}

// readSSE consumes an SSE byte stream using bufio.Reader (no 64KB line limit),
// closes body immediately on context cancellation, and stops on [DONE].
func readSSE(ctx context.Context, body io.ReadCloser, handle func(sseEvent) error) error {
	done := make(chan struct{})
	defer close(done)
	crash.Go("sse cancel watcher", func() {
		select {
		case <-ctx.Done():
			_ = body.Close()
		case <-done:
		}
	})

	br := bufio.NewReaderSize(body, 64*1024)
	var eventName string
	var dataLines []string

	flush := func() (stop bool, err error) {
		if eventName == "" && len(dataLines) == 0 {
			return false, nil
		}
		data := strings.Join(dataLines, "\n")
		ev := sseEvent{Event: eventName, Data: data}
		eventName = ""
		dataLines = dataLines[:0]
		if data == "[DONE]" {
			return true, nil
		}
		if err := handle(ev); err != nil {
			return false, err
		}
		return false, nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			switch {
			case trimmed == "":
				stop, ferr := flush()
				if ferr != nil {
					return ferr
				}
				if stop {
					return nil
				}
			case strings.HasPrefix(trimmed, ":"):
				// SSE comment / heartbeat.
			default:
				field, val, hasColon := strings.Cut(trimmed, ":")
				if !hasColon {
					continue
				}
				if strings.HasPrefix(val, " ") {
					val = val[1:]
				}
				switch field {
				case "event":
					eventName = val
				case "data":
					dataLines = append(dataLines, val)
				}
			}
		}
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if errors.Is(err, io.EOF) {
				_, ferr := flush()
				return ferr
			}
			return err
		}
	}
}
