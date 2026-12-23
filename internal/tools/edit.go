package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

type editArgs struct {
	Path      string `json:"path"`
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

func (r *Registry) execEdit(req CallRequest) CallResult {
	var args editArgs
	if err := json.Unmarshal(defaultObject(req.Input), &args); err != nil {
		return errResult(fmt.Sprintf("invalid edit args: %v", err), "")
	}
	if args.OldString == "" {
		return errResult("edit requires non-empty old_string", "")
	}

	absPath, displayPath, err := r.resolvePath(args.Path)
	if err != nil {
		return errResult(fmt.Sprintf("edit path error: %v", err), "")
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return errResult(fmt.Sprintf("edit %s: %v", displayPath, err), "")
	}
	if info.IsDir() {
		return errResult(fmt.Sprintf("edit %s: path is a directory", displayPath), "")
	}

	raw, err := os.ReadFile(absPath)
	if err != nil {
		return errResult(fmt.Sprintf("edit %s: %v", displayPath, err), "")
	}
	oldText := string(raw)
	count := strings.Count(oldText, args.OldString)
	if count == 0 {
		return errResult(fmt.Sprintf("edit %s: old_string not found", displayPath), "")
	}
	if count > 1 {
		return errResult(fmt.Sprintf("edit %s: old_string matched %d times; provide more context", displayPath, count), "")
	}

	newText := strings.Replace(oldText, args.OldString, args.NewString, 1)
	if err := writeFileAtomic(absPath, []byte(newText), info.Mode().Perm()); err != nil {
		return errResult(fmt.Sprintf("edit %s: write failed: %v", displayPath, err), "")
	}

	r.residency.Invalidate(absPath)
	diff := unifiedDiff(displayPath, oldText, newText)
	content := fmt.Sprintf("edited %s", displayPath)
	if diff != "" {
		content = fmt.Sprintf("edited %s\n%s", displayPath, diff)
	}
	content, spillPath, spillErr := r.spill.Apply("edit", req.ContextTokens, content)
	if spillErr != nil {
		return errResult(fmt.Sprintf("edit spill error: %v", spillErr), "")
	}

	return CallResult{
		Content: content,
		Meta: &session.ToolResultMeta{
			Path:      absPath,
			SHA256:    sha256Hex([]byte(newText)),
			Diff:      diff,
			SpillPath: spillPath,
		},
	}
}
