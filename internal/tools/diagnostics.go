package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// diagnostics runs a fast syntax-only check on an edited file and returns
// error output (empty when clean or no checker is available). It never runs
// builds or tests — those belong to the completion gate.
func diagnostics(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	switch ext {
	case ".go":
		if _, err := exec.LookPath("gofmt"); err != nil {
			return ""
		}
		cmd = exec.CommandContext(ctx, "gofmt", "-e", path)
	case ".py":
		if _, err := exec.LookPath("python3"); err != nil {
			return ""
		}
		cmd = exec.CommandContext(ctx, "python3", "-c", "import ast,sys; ast.parse(open(sys.argv[1]).read())", path)
	case ".js", ".mjs", ".cjs":
		if _, err := exec.LookPath("node"); err != nil {
			return ""
		}
		cmd = exec.CommandContext(ctx, "node", "--check", path)
	case ".sh", ".bash":
		cmd = exec.CommandContext(ctx, "sh", "-n", path)
	case ".json":
		raw, err := readFileLimited(path, 4<<20)
		if err != nil {
			return ""
		}
		if !json.Valid(raw) {
			return "invalid JSON"
		}
		return ""
	default:
		return ""
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return ""
	}
	out := strings.TrimSpace(stderr.String())
	if out == "" {
		out = strings.TrimSpace(stdout.String())
	}
	if out == "" {
		return ""
	}
	if len(out) > 2048 {
		out = out[:2048] + "\n[truncated]"
	}
	return out
}

func readFileLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, limit)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return nil, err
	}
	return buf[:n], nil
}