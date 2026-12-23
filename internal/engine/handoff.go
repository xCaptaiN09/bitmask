package engine

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

const (
	maxHandoffPromptRunes = 400
	maxHandoffDiffChars   = 2000
)

func buildHandoffPacket(workDir string, events []session.Event) string {
	var b strings.Builder
	b.WriteString("# Handoff Packet\n")

	if len(events) > 0 {
		last := events[len(events)-1]
		if events[0].SessionStart != nil {
			st := events[0].SessionStart
			fmt.Fprintf(&b, "- parent_session: %s\n", st.SessionID)
			if st.RepoPath != "" {
				fmt.Fprintf(&b, "- repo_path: %s\n", st.RepoPath)
			}
			fmt.Fprintf(&b, "- parent_mode: %s\n", st.Mode)
			fmt.Fprintf(&b, "- parent_model: %s\n", st.Model)
		}
		fmt.Fprintf(&b, "- parent_events: %d\n", len(events))
		fmt.Fprintf(&b, "- parent_head_hash: %s\n", last.Hash)
	}

	var touched []string
	var lastPrompt string
	for _, ev := range events {
		if ev.Type == session.EventUserMessage && ev.UserMessage != nil {
			for _, blk := range ev.UserMessage.Blocks {
				if blk.Type == session.BlockText && strings.TrimSpace(blk.Text) != "" {
					lastPrompt = blk.Text
				}
			}
		}
		if ev.Type == session.EventToolResult && ev.ToolResult != nil && ev.ToolResult.Meta != nil {
			if (ev.ToolResult.ToolName == "edit" || ev.ToolResult.ToolName == "write") && !ev.ToolResult.IsError && ev.ToolResult.Meta.Path != "" {
				if !slices.Contains(touched, ev.ToolResult.Meta.Path) {
					touched = append(touched, ev.ToolResult.Meta.Path)
				}
			}
		}
	}

	if lastPrompt != "" {
		b.WriteString("\n## Last User Prompt\n")
		b.WriteString(truncateRunes(strings.TrimSpace(lastPrompt), maxHandoffPromptRunes))
		b.WriteByte('\n')
	}

	if len(touched) > 0 {
		slices.Sort(touched)
		b.WriteString("\n## Touched Files\n")
		for _, p := range touched {
			fmt.Fprintf(&b, "- %s\n", p)
		}
	}

	if diffStat := gitDiffStat(workDir); diffStat != "" {
		b.WriteString("\n## git diff --stat\n")
		b.WriteString(diffStat)
		b.WriteByte('\n')
	}

	return strings.TrimRight(b.String(), "\n")
}

func gitDiffStat(workDir string) string {
	if strings.TrimSpace(workDir) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "diff", "--stat")
	cmd.Dir = workDir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(out))
	if len(s) > maxHandoffDiffChars {
		s = s[:maxHandoffDiffChars] + "\n...[truncated]"
	}
	return s
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-3]) + "..."
}
