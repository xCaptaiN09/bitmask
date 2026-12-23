package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const (
	spillPreviewBytes = 2048
)

// SpillConfig configures context-scaled disk spills outside the git repo.
type SpillConfig struct {
	SessionID string
	WorkDir   string
	BaseDir   string // defaults to os.TempDir()
}

// Spiller writes oversized tool outputs to os.TempDir()/bitmask-spill/<session-id>/.
type Spiller struct {
	baseDir   string
	sessionID string
	workDir   string
	seq       atomic.Int64
}

// NewSpiller creates a Spiller with safe defaults.
func NewSpiller(cfg SpillConfig) *Spiller {
	baseDir := cfg.BaseDir
	if baseDir == "" {
		baseDir = os.TempDir()
	}
	sid := sanitizeID(cfg.SessionID)
	if sid == "" {
		sid = "default"
	}
	return &Spiller{
		baseDir:   baseDir,
		sessionID: sid,
		workDir:   cfg.WorkDir,
	}
}

// SpillThresholdBytes scales spill thresholds upward with active context size
// so large threads avoid paying extra read-back turns for modest outputs.
func SpillThresholdBytes(contextTokens int) int {
	switch {
	case contextTokens >= 120_000:
		return 64 * 1024
	case contextTokens >= 80_000:
		return 40 * 1024
	case contextTokens >= 32_000:
		return 24 * 1024
	default:
		return 16 * 1024
	}
}

// Dir returns the validated spill directory path and rejects locations inside the git repo.
func (s *Spiller) Dir() (string, error) {
	baseAbs, err := filepath.Abs(s.baseDir)
	if err != nil {
		return "", fmt.Errorf("abs spill base dir: %w", err)
	}
	baseAbs = filepath.Clean(baseAbs)
	if resolved, err := filepath.EvalSymlinks(baseAbs); err == nil {
		baseAbs = resolved
	}
	spillDir := filepath.Join(baseAbs, "bitmask-spill", s.sessionID)

	if root := findGitRoot(s.workDir); root != "" {
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		if isInsideDir(spillDir, root) {
			return "", fmt.Errorf("refusing spill dir %s inside git repository %s", spillDir, root)
		}
	}
	return spillDir, nil
}

// Apply returns content unchanged when within the context-scaled threshold;
// otherwise it persists the full output outside the repo and returns a preview.
func (s *Spiller) Apply(toolName string, contextTokens int, content string) (string, string, error) {
	threshold := SpillThresholdBytes(contextTokens)
	if len(content) <= threshold {
		return content, "", nil
	}

	dir, err := s.Dir()
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("create spill dir: %w", err)
	}

	seq := s.seq.Add(1)
	shortHash := sha256Hex([]byte(content))[:12]
	safeTool := sanitizeID(toolName)
	if safeTool == "" {
		safeTool = "tool"
	}
	filePath := filepath.Join(dir, fmt.Sprintf("%04d-%s-%s.log", seq, safeTool, shortHash))
	if err := writeFileAtomic(filePath, []byte(content), 0o600); err != nil {
		return "", "", fmt.Errorf("write spill file: %w", err)
	}

	lineCount := strings.Count(content, "\n")
	if content != "" && !strings.HasSuffix(content, "\n") {
		lineCount++
	}
	head, tail := previewSlice(content, spillPreviewBytes)
	preview := fmt.Sprintf("[output spilled: %d bytes, %d lines (threshold %d bytes) -> %s]\n--- head ---\n%s\n--- tail ---\n%s\n[use read on %s with offset/limit to inspect]",
		len(content), lineCount, threshold, filePath, head, tail, filePath)
	return preview, filePath, nil
}

func previewSlice(s string, maxEach int) (head, tail string) {
	if len(s) <= maxEach*2 {
		return s, ""
	}
	return strings.TrimRight(s[:maxEach], "\n"), strings.TrimLeft(s[len(s)-maxEach:], "\n")
}

func findGitRoot(start string) string {
	if start == "" {
		return ""
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return ""
	}
	dir = filepath.Clean(dir)
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func isInsideDir(target, root string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func sanitizeID(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), ".")
}
