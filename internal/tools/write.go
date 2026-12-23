package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (r *Registry) execWrite(req CallRequest) CallResult {
	var args writeArgs
	if err := json.Unmarshal(defaultObject(req.Input), &args); err != nil {
		return errResult(fmt.Sprintf("invalid write args: %v", err), "")
	}

	absPath, displayPath, err := r.resolvePath(args.Path)
	if err != nil {
		return errResult(fmt.Sprintf("write path error: %v", err), "")
	}

	oldText := ""
	perm := os.FileMode(0o644)
	info, statErr := os.Stat(absPath)
	switch {
	case statErr == nil:
		if info.IsDir() {
			return errResult(fmt.Sprintf("write %s: path is a directory", displayPath), "")
		}
		perm = info.Mode().Perm()
		prev, err := os.ReadFile(absPath)
		if err != nil {
			return errResult(fmt.Sprintf("write %s: read existing: %v", displayPath, err), "")
		}
		oldText = string(prev)
	case !errors.Is(statErr, os.ErrNotExist):
		return errResult(fmt.Sprintf("write %s: %v", displayPath, statErr), "")
	}

	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return errResult(fmt.Sprintf("write %s: mkdir: %v", displayPath, err), "")
	}
	if err := writeFileAtomic(absPath, []byte(args.Content), perm); err != nil {
		return errResult(fmt.Sprintf("write %s: %v", displayPath, err), "")
	}

	r.residency.Invalidate(absPath)
	diff := unifiedDiff(displayPath, oldText, args.Content)
	summary := fmt.Sprintf("wrote %s (%d bytes)", displayPath, len(args.Content))
	if diff != "" {
		summary = fmt.Sprintf("%s\n%s", summary, diff)
	}
	summary, spillPath, spillErr := r.spill.Apply("write", req.ContextTokens, summary)
	if spillErr != nil {
		return errResult(fmt.Sprintf("write spill error: %v", spillErr), "")
	}

	return CallResult{
		Content: summary,
		Meta: &session.ToolResultMeta{
			Path:      absPath,
			SHA256:    sha256Hex([]byte(args.Content)),
			Diff:      diff,
			SpillPath: spillPath,
		},
	}
}
