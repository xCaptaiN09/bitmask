package engine

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

const (
	maxMentionFileBytes  = 48 * 1024
	maxMentionImageBytes = 4 * 1024 * 1024
	maxMentionDirEntries = 200
)

// mentionRe matches @path or @"path with spaces" at a word boundary.
var mentionRe = regexp.MustCompile(`(^|\s)@("([^"]+)"|([^\s@]+))`)

var imageMediaTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// expandMentions converts @path tokens in text into deterministic content
// blocks appended after the original user text. The text itself is preserved
// verbatim so the log stays a faithful record of what the user typed.
func expandMentions(text, workDir string) []session.ContentBlock {
	blocks := []session.ContentBlock{{Type: session.BlockText, Text: text}}
	matches := mentionRe.FindAllStringSubmatch(text, -1)
	seen := map[string]bool{}
	for _, m := range matches {
		raw := m[3]
		if raw == "" {
			raw = m[4]
		}
		raw = strings.TrimRight(raw, ".,;:!?)]}")
		if raw == "" || seen[raw] {
			continue
		}
		seen[raw] = true
		blocks = append(blocks, mentionBlocks(raw, workDir)...)
	}
	return blocks
}

func mentionBlocks(raw, workDir string) []session.ContentBlock {
	target := raw
	if strings.HasPrefix(target, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			target = filepath.Join(home, target[2:])
		}
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(workDir, target)
	}
	info, err := os.Stat(target)
	if err != nil {
		return []session.ContentBlock{{Type: session.BlockText, Text: fmt.Sprintf("[mention %s: not found]", raw)}}
	}

	if info.IsDir() {
		entries, err := os.ReadDir(target)
		if err != nil {
			return []session.ContentBlock{{Type: session.BlockText, Text: fmt.Sprintf("[mention %s: %v]", raw, err)}}
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() {
				name += "/"
			}
			names = append(names, name)
		}
		sort.Strings(names)
		note := ""
		if len(names) > maxMentionDirEntries {
			names = names[:maxMentionDirEntries]
			note = fmt.Sprintf("\n[listing truncated at %d entries]", maxMentionDirEntries)
		}
		return []session.ContentBlock{{Type: session.BlockText, Text: fmt.Sprintf("Directory %s:\n%s%s", raw, strings.Join(names, "\n"), note)}}
	}

	if mt, ok := imageMediaTypes[strings.ToLower(filepath.Ext(target))]; ok {
		if info.Size() > maxMentionImageBytes {
			return []session.ContentBlock{{Type: session.BlockText, Text: fmt.Sprintf("[mention %s: image exceeds 4MB limit]", raw)}}
		}
		data, err := os.ReadFile(target)
		if err != nil {
			return []session.ContentBlock{{Type: session.BlockText, Text: fmt.Sprintf("[mention %s: %v]", raw, err)}}
		}
		return []session.ContentBlock{{Type: session.BlockImage, MediaType: mt, ImageData: base64.StdEncoding.EncodeToString(data)}}
	}

	if info.Size() > maxMentionFileBytes {
		data, err := os.ReadFile(target)
		if err != nil {
			return []session.ContentBlock{{Type: session.BlockText, Text: fmt.Sprintf("[mention %s: %v]", raw, err)}}
		}
		lines := strings.Split(string(data), "\n")
		head, tail := 200, 50
		if len(lines) > head+tail {
			body := strings.Join(lines[:head], "\n") +
				fmt.Sprintf("\n\n[... %d lines omitted; use read with offset/limit for the middle ...]\n\n", len(lines)-head-tail) +
				strings.Join(lines[len(lines)-tail:], "\n")
			return []session.ContentBlock{{Type: session.BlockText, Text: fmt.Sprintf("Contents of %s (truncated):\n%s", raw, body)}}
		}
	}

	data, err := os.ReadFile(target)
	if err != nil {
		return []session.ContentBlock{{Type: session.BlockText, Text: fmt.Sprintf("[mention %s: %v]", raw, err)}}
	}
	return []session.ContentBlock{{Type: session.BlockText, Text: fmt.Sprintf("Contents of %s:\n%s", raw, string(data))}}
}