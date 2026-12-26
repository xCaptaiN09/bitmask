// Package checkpoint captures git worktree snapshots on shadow refs without
// touching HEAD, the real index, or the user's branches.
package checkpoint

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Manager captures and restores worktree snapshots for one repo.
type Manager struct {
	workDir string
	gitDir  string
}

// Entry describes one stored checkpoint.
type Entry struct {
	Ref     string
	Commit  string
	Label   string
	Created time.Time
}

// New returns a Manager when workDir is inside a git work tree, else nil.
func New(workDir string) *Manager {
	gitDir, err := git(workDir, nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return nil
	}
	return &Manager{workDir: workDir, gitDir: strings.TrimSpace(gitDir)}
}

func git(workDir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), env...)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errBuf.String()))
	}
	return out.String(), nil
}

// snapshotTree builds a tree object of the full worktree (tracked + untracked,
// honoring .gitignore) using a temporary index outside the repo.
func (m *Manager) snapshotTree() (string, error) {
	tmp, err := os.CreateTemp("", "bitmask-ckpt-index-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(tmpName) // git requires the index file to not exist yet
	defer os.Remove(tmpName)

	env := []string{"GIT_INDEX_FILE=" + tmpName, "GIT_WORK_TREE=" + m.workDir, "GIT_DIR=" + m.gitDir}
	if _, err := git(m.workDir, env, "add", "-A"); err != nil {
		return "", err
	}
	tree, err := git(m.workDir, env, "write-tree")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(tree), nil
}

// Capture snapshots the current worktree onto refs/bitmask/<sessionID>/<seq>.
func (m *Manager) Capture(sessionID, label string) (Entry, error) {
	tree, err := m.snapshotTree()
	if err != nil {
		return Entry{}, err
	}
	if label == "" {
		label = "checkpoint"
	}
	label = strings.ReplaceAll(label, "\n", " ")
	if len(label) > 72 {
		label = label[:72]
	}
	// Shadow commits carry their own identity so checkpoints work even when
	// the user has no git user.name/user.email configured.
	ident := []string{
		"GIT_AUTHOR_NAME=bitmask", "GIT_AUTHOR_EMAIL=bitmask@localhost",
		"GIT_COMMITTER_NAME=bitmask", "GIT_COMMITTER_EMAIL=bitmask@localhost",
	}
	commit, err := git(m.workDir, ident, "commit-tree", tree, "-m", label)
	if err != nil {
		return Entry{}, err
	}
	commit = strings.TrimSpace(commit)

	entries, _ := m.List(sessionID)
	ref := fmt.Sprintf("refs/bitmask/%s/%04d", sessionID, len(entries)+1)
	if _, err := git(m.workDir, nil, "update-ref", ref, commit); err != nil {
		return Entry{}, err
	}
	return Entry{Ref: ref, Commit: commit, Label: label, Created: time.Now().UTC()}, nil
}

// List returns checkpoints for sessionID ordered by ref name.
func (m *Manager) List(sessionID string) ([]Entry, error) {
	out, err := git(m.workDir, nil, "for-each-ref",
		"--format=%(refname)%00%(objectname)%00%(contents:subject)%00%(creatordate:unix)",
		"refs/bitmask/"+sessionID+"/")
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\x00", 4)
		if len(parts) != 4 {
			continue
		}
		var ts time.Time
		var sec int64
		if _, err := fmt.Sscanf(parts[3], "%d", &sec); err == nil {
			ts = time.Unix(sec, 0).UTC()
		}
		entries = append(entries, Entry{Ref: parts[0], Commit: parts[1], Label: parts[2], Created: ts})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Ref < entries[j].Ref })
	return entries, nil
}

// Restore resets the worktree to the snapshot at ref. Files created after the
// snapshot are removed; modified/deleted files are restored. HEAD, the real
// index, and branches are never touched.
func (m *Manager) Restore(ref string) error {
	snapTree, err := git(m.workDir, nil, "rev-parse", ref+"^{tree}")
	if err != nil {
		return err
	}
	snapTree = strings.TrimSpace(snapTree)
	curTree, err := m.snapshotTree()
	if err != nil {
		return err
	}

	// Remove files added since the snapshot.
	added, err := git(m.workDir, nil, "diff", "--name-only", "--diff-filter=A", snapTree, curTree)
	if err != nil {
		return err
	}
	for _, rel := range strings.Split(strings.TrimSpace(added), "\n") {
		if rel == "" {
			continue
		}
		p := filepath.Join(m.workDir, rel)
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", rel, err)
		}
	}

	// Restore all snapshot files (overwrites modifications, recreates deletions).
	tmp, err := os.CreateTemp("", "bitmask-ckpt-index-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(tmpName)
	defer os.Remove(tmpName)
	env := []string{"GIT_INDEX_FILE=" + tmpName, "GIT_WORK_TREE=" + m.workDir, "GIT_DIR=" + m.gitDir}
	if _, err := git(m.workDir, env, "read-tree", snapTree); err != nil {
		return err
	}
	if _, err := git(m.workDir, env, "checkout-index", "-a", "-f"); err != nil {
		return err
	}
	return nil
}

// Drop deletes a checkpoint ref.
func (m *Manager) Drop(ref string) error {
	_, err := git(m.workDir, nil, "update-ref", "-d", ref)
	return err
}