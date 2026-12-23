package tools

import (
	"fmt"
	"strings"
)

const diffContextLines = 3

// unifiedDiff emits a compact single-hunk unified diff using common prefix and
// suffix trimming (zero external dependencies).
func unifiedDiff(displayPath, oldText, newText string) string {
	if oldText == newText {
		return ""
	}
	oldLines := splitDiffLines(oldText)
	newLines := splitDiffLines(newText)

	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	oldEnd := len(oldLines)
	newEnd := len(newLines)
	for oldEnd > prefix && newEnd > prefix && oldLines[oldEnd-1] == newLines[newEnd-1] {
		oldEnd--
		newEnd--
	}

	ctxStart := prefix - diffContextLines
	if ctxStart < 0 {
		ctxStart = 0
	}
	oldCtxEnd := oldEnd + diffContextLines
	if oldCtxEnd > len(oldLines) {
		oldCtxEnd = len(oldLines)
	}
	newCtxEnd := newEnd + diffContextLines
	if newCtxEnd > len(newLines) {
		newCtxEnd = len(newLines)
	}

	oldCount := oldCtxEnd - ctxStart
	newCount := newCtxEnd - ctxStart
	oldStart := ctxStart + 1
	newStart := ctxStart + 1
	if oldCount == 0 {
		oldStart = ctxStart
	}
	if newCount == 0 {
		newStart = ctxStart
	}

	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", displayPath, displayPath)
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	for i := ctxStart; i < prefix; i++ {
		b.WriteByte(' ')
		b.WriteString(oldLines[i])
		b.WriteByte('\n')
	}
	for i := prefix; i < oldEnd; i++ {
		b.WriteByte('-')
		b.WriteString(oldLines[i])
		b.WriteByte('\n')
	}
	for i := prefix; i < newEnd; i++ {
		b.WriteByte('+')
		b.WriteString(newLines[i])
		b.WriteByte('\n')
	}
	for i := oldEnd; i < oldCtxEnd; i++ {
		b.WriteByte(' ')
		b.WriteString(oldLines[i])
		b.WriteByte('\n')
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}
