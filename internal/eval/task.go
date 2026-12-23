package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xCaptaiN09/bitmask/internal/session"
)

// Task describes one golden evaluation task directory.
type Task struct {
	ID          string       `json:"id"`
	Description string       `json:"description"`
	Mode        session.Mode `json:"mode"`
	Provider    string       `json:"provider"`
	Model       string       `json:"model"`
	Prompt      string       `json:"prompt"`
	OracleCmd   string       `json:"oracle_cmd"`
	RepoDir     string       `json:"repo_dir,omitempty"`
	Cassette    string       `json:"cassette,omitempty"`
	Dir         string       `json:"-"`
}

// RepoPath returns the absolute path to the task's fixture repository.
func (t Task) RepoPath() string {
	dir := t.RepoDir
	if dir == "" {
		dir = "repo"
	}
	return filepath.Join(t.Dir, dir)
}

// CassettePath returns the absolute path to the task's recorded NDJSON session log.
func (t Task) CassettePath() string {
	file := t.Cassette
	if file == "" {
		file = "cassette.ndjson"
	}
	return filepath.Join(t.Dir, file)
}

// LoadTasks discovers and validates task.json files under immediate subdirectories of root.
func LoadTasks(root string) ([]Task, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read tasks dir %s: %w", root, err)
	}

	var tasks []Task
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		taskDir := filepath.Join(root, entry.Name())
		taskFile := filepath.Join(taskDir, "task.json")
		raw, err := os.ReadFile(taskFile)
		if err != nil {
			continue
		}
		var task Task
		if err := json.Unmarshal(raw, &task); err != nil {
			return nil, fmt.Errorf("parse %s: %w", taskFile, err)
		}
		if strings.TrimSpace(task.ID) == "" {
			task.ID = entry.Name()
		}
		if task.Mode != session.ModeFrontier && task.Mode != session.ModeGuided {
			return nil, fmt.Errorf("task %s: invalid mode %q", task.ID, task.Mode)
		}
		if strings.TrimSpace(task.Prompt) == "" || strings.TrimSpace(task.OracleCmd) == "" {
			return nil, fmt.Errorf("task %s: prompt and oracle_cmd are required", task.ID)
		}
		task.Dir = taskDir
		tasks = append(tasks, task)
	}

	slices.SortFunc(tasks, func(a, b Task) int {
		return strings.Compare(a.ID, b.ID)
	})
	if len(tasks) == 0 {
		return nil, fmt.Errorf("no golden tasks found under %s", root)
	}
	return tasks, nil
}
