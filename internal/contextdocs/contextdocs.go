// Package contextdocs loads project instruction files (AGENTS.md and friends)
// deterministically at session start. Content is frozen into the session header
// and never re-read mid-thread.
package contextdocs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MaxTotalBytes caps combined instruction content injected into the system prompt.
const MaxTotalBytes = 32 * 1024

// candidateNames lists supported instruction filenames in priority order per directory.
var candidateNames = []string{"AGENTS.md", "BITMASK.md", "CLAUDE.md"}

// Doc is one loaded instruction document.
type Doc struct {
	Path    string
	Content string
}

// Load collects instruction docs for repoPath: global config dir first, then
// repo root, then cwd (when distinct). Within a directory the first existing
// candidate wins. Combined content is capped at MaxTotalBytes.
func Load(repoPath, globalDir, cwd string) []Doc {
	var dirs []string
	if globalDir != "" {
		dirs = append(dirs, globalDir)
	}
	if repoPath != "" {
		dirs = append(dirs, repoPath)
	}
	if cwd != "" && cwd != repoPath {
		// Only include cwd when it lives inside the repo (nested invocation).
		if rel, err := filepath.Rel(repoPath, cwd); err == nil && !strings.HasPrefix(rel, "..") && rel != "." {
			dirs = append(dirs, cwd)
		}
	}

	var docs []Doc
	total := 0
	seen := map[string]bool{}
	for _, dir := range dirs {
		for _, name := range candidateNames {
			p := filepath.Join(dir, name)
			if seen[p] {
				continue
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			seen[p] = true
			text := strings.TrimSpace(string(raw))
			if text == "" {
				break
			}
			if total+len(text) > MaxTotalBytes {
				remain := MaxTotalBytes - total
				if remain <= 0 {
					break
				}
				text = text[:remain] + "\n[instructions truncated at 32KB]"
			}
			total += len(text)
			docs = append(docs, Doc{Path: p, Content: text})
			break
		}
	}
	return docs
}

// SystemText renders docs into one deterministic system block body.
// Returns "" when no docs were loaded.
func SystemText(docs []Doc) string {
	if len(docs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Project instructions follow. They are authoritative for this repository and override default style preferences.\n")
	for _, d := range docs {
		b.WriteString("\n--- instructions from ")
		b.WriteString(d.Path)
		b.WriteString(" ---\n")
		b.WriteString(d.Content)
		b.WriteString("\n")
	}
	return b.String()
}

// InitTemplate generates a starter AGENTS.md body from a deterministic repo scan.
func InitTemplate(repoPath string) string {
	var b strings.Builder
	b.WriteString("# AGENTS.md\n\n")
	b.WriteString("Instructions for coding agents working in this repository.\n\n")
	b.WriteString("## Project\n\n")

	type marker struct {
		file string
		desc string
		cmd  string
	}
	markers := []marker{
		{"go.mod", "Go module", "CGO_ENABLED=0 go test ./... && go vet ./..."},
		{"package.json", "Node.js package", "npm test"},
		{"Cargo.toml", "Rust crate", "cargo test"},
		{"pyproject.toml", "Python project", "pytest"},
		{"Makefile", "Make-based build", "make"},
		{"CMakeLists.txt", "CMake build", "cmake --build build"},
		{"Kbuild", "Linux kernel module/build", "make"},
	}
	found := false
	for _, m := range markers {
		if _, err := os.Stat(filepath.Join(repoPath, m.file)); err == nil {
			b.WriteString(fmt.Sprintf("- %s (`%s`).\n", m.desc, m.file))
			if !found {
				b.WriteString("\n## Verify\n\n")
				b.WriteString("Run before reporting completion:\n\n```sh\n" + m.cmd + "\n```\n")
				found = true
			}
		}
	}
	if !found {
		b.WriteString("- Describe the project here.\n\n## Verify\n\nRun before reporting completion:\n\n```sh\n# add the project's build/test command\n```\n")
	}
	b.WriteString("\n## Conventions\n\n")
	b.WriteString("- Match existing code style; make minimal surgical changes.\n")
	b.WriteString("- Never commit secrets or generated artifacts.\n")
	return b.String()
}