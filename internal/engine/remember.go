package engine

import (
	"github.com/xCaptaiN09/bitmask/internal/config"
	"github.com/xCaptaiN09/bitmask/internal/protocol"
)

// rememberLast persists an explicit selection to the last-used state so the
// next launch starts where the user left off. Call with e.mu NOT held.
// Failures surface as a note; they never block the session.
func (e *Engine) rememberLast(mutate func(*config.LastState)) {
	if e.cfg.LastPath == "" || mutate == nil {
		return
	}
	if err := config.Remember(e.cfg.LastPath, mutate); err != nil {
		e.emit(protocol.NotifyNote, protocol.NoteNotification{
			Text: "could not save last-used settings: " + err.Error(),
		})
	}
}

func rememberModel(st *config.LastState, id, model string) {
	if model == "" {
		return
	}
	if st.Models == nil {
		st.Models = map[string]string{}
	}
	st.Models[id] = model
}

func rememberEffort(st *config.LastState, id, effort string) {
	if effort == "" {
		return
	}
	if st.Efforts == nil {
		st.Efforts = map[string]string{}
	}
	st.Efforts[id] = effort
}

// SetThinking persists the thinking-display preference for future launches.
// The TUI applies the display toggle locally; this only records the choice.
func (e *Engine) SetThinking(show bool) (protocol.AckResult, error) {
	e.rememberLast(func(st *config.LastState) { st.Thinking = &show })
	return protocol.AckResult{OK: true}, nil
}
