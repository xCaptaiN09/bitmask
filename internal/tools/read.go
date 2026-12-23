package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

type readArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	Raw    bool   `json:"raw"`
}

func (r *Registry) execRead(req CallRequest) CallResult {
	var args readArgs
	if err := json.Unmarshal(defaultObject(req.Input), &args); err != nil {
		return errResult(fmt.Sprintf("invalid read args: %v", err), "")
	}

	absPath, displayPath, err := r.resolvePath(args.Path)
	if err != nil {
		return errResult(fmt.Sprintf("read path error: %v", err), "")
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return errResult(fmt.Sprintf("read %s: %v", displayPath, err), "")
	}
	if info.IsDir() {
		return errResult(fmt.Sprintf("read %s: path is a directory", displayPath), "")
	}

	data, err := os.ReadFile(absPath)
	if err != nil {
		return errResult(fmt.Sprintf("read %s: %v", displayPath, err), "")
	}
	fileHash := sha256Hex(data)
	lines := splitLinesPreserveEndings(string(data))
	totalLines := len(lines)

	rangeKey, startIdx, endIdx, err := computeLineRange(totalLines, args.Offset, args.Limit)
	if err != nil {
		return errResult(fmt.Sprintf("read %s: %v", displayPath, err), "")
	}

	if !args.Raw {
		if rec, ok := r.residency.Lookup(absPath, fileHash, rangeKey); ok {
			short := fileHash
			if len(short) > 12 {
				short = short[:12]
			}
			stub := fmt.Sprintf("[unchanged: %s (%s, sha256:%s, %d lines) already in active context; pass raw:true to re-read]",
				displayPath, rangeKey, short, rec.Lines)
			return CallResult{
				Content: stub,
				Meta: &session.ToolResultMeta{
					Path:    absPath,
					SHA256:  fileHash,
					Range:   rangeKey,
					Deduped: true,
				},
			}
		}
	}

	selected := strings.Join(lines[startIdx:endIdx], "")
	content, spillPath, spillErr := r.spill.Apply("read", req.ContextTokens, selected)
	if spillErr != nil {
		return errResult(fmt.Sprintf("read spill error: %v", spillErr), "")
	}

	// Only mark as resident when the full requested slice actually entered context.
	if spillPath == "" {
		r.residency.Record(absPath, fileHash, rangeKey, endIdx-startIdx)
	}

	return CallResult{
		Content: content,
		Meta: &session.ToolResultMeta{
			Path:      absPath,
			SHA256:    fileHash,
			Range:     rangeKey,
			SpillPath: spillPath,
		},
	}
}

func splitLinesPreserveEndings(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func computeLineRange(totalLines, offset, limit int) (rangeKey string, startIdx, endIdx int, err error) {
	if offset < 0 || limit < 0 {
		return "", 0, 0, fmt.Errorf("offset and limit must be non-negative")
	}
	if offset <= 1 && limit == 0 {
		return "full", 0, totalLines, nil
	}
	if offset == 0 {
		offset = 1
	}
	if totalLines == 0 {
		if offset > 1 {
			return "", 0, 0, fmt.Errorf("offset %d exceeds file length (0 lines)", offset)
		}
		return "full", 0, 0, nil
	}
	startIdx = offset - 1
	if startIdx >= totalLines {
		return "", 0, 0, fmt.Errorf("offset %d exceeds file length (%d lines)", offset, totalLines)
	}
	endIdx = totalLines
	if limit > 0 && startIdx+limit < endIdx {
		endIdx = startIdx + limit
	}
	return fmt.Sprintf("%d-%d", startIdx+1, endIdx), startIdx, endIdx, nil
}
