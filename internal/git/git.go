package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// MaxDiffBytes caps single-file diff output to 256 KB.
const MaxDiffBytes = 256 * 1024

// Info describes resolved git executable state.
type Info struct {
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
}

// RepoInfo holds validated metadata about a local Git repository.
type RepoInfo struct {
	Name          string
	RootPath      string
	DefaultBranch string
}

// FileChange represents one changed or untracked file in a worktree.
type FileChange struct {
	Path      string `json:"path"`
	Status    string `json:"status"` // M | A | D | R | ? | U
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Untracked bool   `json:"untracked"`
}

// DiffResult holds a single file's unified diff.
type DiffResult struct {
	Path      string `json:"path"`
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated"`
	Untracked bool   `json:"untracked"`
}

// Manager invokes git via exec.CommandContext with explicit argument slices.
type Manager struct {
	gitPathFunc func() string
}

// NewManager creates a Git manager that reads the configured git path dynamically.
func NewManager(gitPathFunc func() string) *Manager {
	return &Manager{gitPathFunc: gitPathFunc}
}

func (m *Manager) resolveGit() (string, error) {
	if m.gitPathFunc != nil {
		if custom := strings.TrimSpace(m.gitPathFunc()); custom != "" {
			if info, err := os.Stat(custom); err == nil && !info.IsDir() {
				return custom, nil
			}
			if p, err := exec.LookPath(custom); err == nil {
				return p, nil
			}
			return "", fmt.Errorf("configured gitPath %q was not found", custom)
		}
	}
	p, err := exec.LookPath("git")
	if err != nil {
		return "", errors.New("git executable not found in PATH")
	}
	return p, nil
}

func (m *Manager) run(ctx context.Context, cwd string, args ...string) (string, string, error) {
	exe, err := m.resolveGit()
	if err != nil {
		return "", "", err
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	return stdout.String(), stderr.String(), err
}

// Check probes git availability and version.
func (m *Manager) Check(ctx context.Context) Info {
	exe, err := m.resolveGit()
	if err != nil {
		return Info{Available: false}
	}
	stdout, _, err := m.run(ctx, "", "--version")
	if err != nil {
		return Info{Available: false, Path: exe}
	}
	return Info{
		Available: true,
		Path:      exe,
		Version:   strings.TrimSpace(stdout),
	}
}

// ValidateRepo verifies that rootPath is inside a Git repository and detects its root & default branch.
func (m *Manager) ValidateRepo(ctx context.Context, rootPath string) (RepoInfo, error) {
	clean := strings.TrimSpace(rootPath)
	if clean == "" {
		return RepoInfo{}, errors.New("repository path is required")
	}
	abs, err := filepath.Abs(clean)
	if err != nil {
		return RepoInfo{}, fmt.Errorf("invalid path: %w", err)
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return RepoInfo{}, fmt.Errorf("directory does not exist: %s", abs)
	}

	topOut, stderr, err := m.run(ctx, abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return RepoInfo{}, fmt.Errorf("not a valid git repository: %s", strings.TrimSpace(stderr))
	}
	repoRoot := filepath.Clean(strings.TrimSpace(topOut))

	defaultBranch := m.detectDefaultBranch(ctx, repoRoot)
	return RepoInfo{
		Name:          filepath.Base(repoRoot),
		RootPath:      repoRoot,
		DefaultBranch: defaultBranch,
	}, nil
}

func (m *Manager) detectDefaultBranch(ctx context.Context, repoRoot string) string {
	// 1. origin/HEAD symbolic ref
	if out, _, err := m.run(ctx, repoRoot, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		b := strings.TrimSpace(out)
		b = strings.TrimPrefix(b, "origin/")
		if b != "" {
			return b
		}
	}
	// 2. current branch
	if out, _, err := m.run(ctx, repoRoot, "branch", "--show-current"); err == nil {
		if b := strings.TrimSpace(out); b != "" {
			return b
		}
	}
	// 3. HEAD symbolic-ref (works even before first commit)
	if out, _, err := m.run(ctx, repoRoot, "symbolic-ref", "--short", "HEAD"); err == nil {
		if b := strings.TrimSpace(out); b != "" {
			return b
		}
	}
	return "main"
}

// ListBranches lists local branch names in the repository.
func (m *Manager) ListBranches(ctx context.Context, repoRoot string) ([]string, error) {
	out, stderr, err := m.run(ctx, repoRoot, "branch", "--format=%(refname:short)")
	if err != nil {
		return nil, fmt.Errorf("list branches: %s", strings.TrimSpace(stderr))
	}
	branches := []string{}
	for _, line := range strings.Split(out, "\n") {
		b := strings.TrimSpace(line)
		if b != "" {
			branches = append(branches, b)
		}
	}
	return branches, nil
}

// CreateWorktree creates a new git worktree with a new branch based on baseBranch.
func (m *Manager) CreateWorktree(ctx context.Context, repoRoot, targetPath, branch, baseBranch string) error {
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return fmt.Errorf("create worktree parent dir: %w", err)
	}
	args := []string{"worktree", "add", "-b", branch, targetPath}
	if strings.TrimSpace(baseBranch) != "" {
		args = append(args, strings.TrimSpace(baseBranch))
	}
	_, stderr, err := m.run(ctx, repoRoot, args...)
	if err != nil {
		return fmt.Errorf("git worktree add failed: %s", strings.TrimSpace(stderr))
	}
	return nil
}

// RemoveWorktree removes a git worktree and prunes stale administrative files.
func (m *Manager) RemoveWorktree(ctx context.Context, repoRoot, worktreePath string, force bool) error {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, worktreePath)
	_, stderr, err := m.run(ctx, repoRoot, args...)
	if err != nil {
		// If directory was already removed externally, prune cleans it up.
		if _, statErr := os.Stat(worktreePath); !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("git worktree remove failed: %s", strings.TrimSpace(stderr))
		}
	}
	_, _, _ = m.run(ctx, repoRoot, "worktree", "prune")
	return nil
}

// ListChanges returns modified, staged, deleted, and untracked files with +/- line stats.
func (m *Manager) ListChanges(ctx context.Context, worktreePath string) ([]FileChange, error) {
	statusOut, stderr, err := m.run(ctx, worktreePath, "status", "--porcelain=v1", "-uall")
	if err != nil {
		return nil, fmt.Errorf("git status failed: %s", strings.TrimSpace(stderr))
	}

	stats := map[string][2]int{}
	parseNumstat := func(out string) {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" {
				continue
			}
			parts := strings.Split(line, "\t")
			if len(parts) < 3 {
				continue
			}
			add, _ := strconv.Atoi(parts[0])
			del, _ := strconv.Atoi(parts[1])
			p := filepath.ToSlash(parts[2])
			cur := stats[p]
			cur[0] += add
			cur[1] += del
			stats[p] = cur
		}
	}

	if unstaged, _, err := m.run(ctx, worktreePath, "diff", "--numstat"); err == nil {
		parseNumstat(unstaged)
	}
	if staged, _, err := m.run(ctx, worktreePath, "diff", "--cached", "--numstat"); err == nil {
		parseNumstat(staged)
	}

	changes := []FileChange{}
	for _, rawLine := range strings.Split(statusOut, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if len(line) < 4 {
			continue
		}
		xy := line[:2]
		filePath := strings.TrimSpace(line[3:])
		// Handle rename format: "old -> new"
		if idx := strings.Index(filePath, " -> "); idx >= 0 {
			filePath = filePath[idx+4:]
		}
		filePath = strings.Trim(filePath, `"`)
		filePath = filepath.ToSlash(filePath)

		untracked := xy == "??"
		status := classifyStatus(xy)
		st := stats[filePath]

		if untracked {
			if n, ok := countFileLines(filepath.Join(worktreePath, filepath.FromSlash(filePath))); ok {
				st[0] = n
			}
		}

		changes = append(changes, FileChange{
			Path:      filePath,
			Status:    status,
			Additions: st[0],
			Deletions: st[1],
			Untracked: untracked,
		})
	}
	return changes, nil
}

func classifyStatus(xy string) string {
	switch {
	case xy == "??":
		return "?"
	case strings.Contains(xy, "U"):
		return "U"
	case strings.Contains(xy, "D"):
		return "D"
	case strings.Contains(xy, "R"):
		return "R"
	case strings.Contains(xy, "A"):
		return "A"
	default:
		return "M"
	}
}

func countFileLines(path string) (int, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() > MaxDiffBytes {
		return 0, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return 0, false // binary file
	}
	if len(data) == 0 {
		return 0, true
	}
	n := bytes.Count(data, []byte("\n"))
	if data[len(data)-1] != '\n' {
		n++
	}
	return n, true
}

// FileDiff returns a unified diff for a single file (capped at 256 KB), handling untracked files cleanly.
func (m *Manager) FileDiff(ctx context.Context, worktreePath, relPath string) (DiffResult, error) {
	relPath = filepath.ToSlash(strings.TrimSpace(relPath))
	if relPath == "" {
		return DiffResult{}, errors.New("file path is required")
	}

	absWorktree, err := filepath.Abs(worktreePath)
	if err != nil {
		return DiffResult{}, err
	}
	absTarget, err := filepath.Abs(filepath.Join(absWorktree, filepath.FromSlash(relPath)))
	if err != nil {
		return DiffResult{}, err
	}
	relCheck, err := filepath.Rel(absWorktree, absTarget)
	if err != nil || strings.HasPrefix(relCheck, "..") || filepath.IsAbs(relCheck) {
		return DiffResult{}, errors.New("file path escapes worktree directory")
	}

	// Check if file is untracked.
	statusOut, _, _ := m.run(ctx, worktreePath, "status", "--porcelain=v1", "--", relPath)
	if strings.HasPrefix(statusOut, "??") {
		return formatUntrackedDiff(relPath, absTarget)
	}

	// Try diff against HEAD first (captures both staged + unstaged), fallback to plain git diff.
	diffOut, _, err := m.run(ctx, worktreePath, "diff", "HEAD", "--", relPath)
	if err != nil || strings.TrimSpace(diffOut) == "" {
		diffOut2, _, err2 := m.run(ctx, worktreePath, "diff", "--", relPath)
		if err2 == nil && strings.TrimSpace(diffOut2) != "" {
			diffOut = diffOut2
		} else {
			stagedOut, _, err3 := m.run(ctx, worktreePath, "diff", "--cached", "--", relPath)
			if err3 == nil && strings.TrimSpace(stagedOut) != "" {
				diffOut = stagedOut
			}
		}
	}

	truncated := false
	if len(diffOut) > MaxDiffBytes {
		diffOut = diffOut[:MaxDiffBytes] + "\n... [diff truncated at 256 KB]"
		truncated = true
	}
	return DiffResult{
		Path:      relPath,
		Diff:      diffOut,
		Truncated: truncated,
		Untracked: false,
	}, nil
}

func formatUntrackedDiff(relPath, absPath string) (DiffResult, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return DiffResult{}, fmt.Errorf("stat untracked file: %w", err)
	}
	if info.IsDir() {
		return DiffResult{Path: relPath, Diff: "(directory)", Untracked: true}, nil
	}

	f, err := os.Open(absPath)
	if err != nil {
		return DiffResult{}, fmt.Errorf("read untracked file: %w", err)
	}
	defer f.Close()

	buf := make([]byte, MaxDiffBytes+1)
	n, _ := f.Read(buf)
	data := buf[:n]
	truncated := len(data) > MaxDiffBytes
	if truncated {
		data = data[:MaxDiffBytes]
	}

	if bytes.IndexByte(data, 0) >= 0 {
		return DiffResult{
			Path:      relPath,
			Diff:      fmt.Sprintf("diff --git a/%s b/%s\nnew file\nBinary file (%d bytes)\n", relPath, relPath, info.Size()),
			Truncated: false,
			Untracked: true,
		}, nil
	}

	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	var sb strings.Builder
	fmt.Fprintf(&sb, "diff --git a/%s b/%s\n", relPath, relPath)
	sb.WriteString("new file mode 100644\n")
	sb.WriteString("--- /dev/null\n")
	fmt.Fprintf(&sb, "+++ b/%s\n", relPath)
	fmt.Fprintf(&sb, "@@ -0,0 +1,%d @@\n", len(lines))
	for _, l := range lines {
		sb.WriteByte('+')
		sb.WriteString(l)
		sb.WriteByte('\n')
	}
	if truncated {
		sb.WriteString("... [file truncated at 256 KB]\n")
	}

	out := sb.String()
	if len(out) > MaxDiffBytes {
		out = out[:MaxDiffBytes] + "\n... [diff truncated at 256 KB]"
		truncated = true
	}
	return DiffResult{
		Path:      relPath,
		Diff:      out,
		Truncated: truncated,
		Untracked: true,
	}, nil
}

// SanitizeBranchSlug turns a user worktree name into a clean git branch/folder slug.
func SanitizeBranchSlug(name string) string {
	s := strings.TrimSpace(strings.ToLower(name))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '.' {
			b.WriteRune(r)
			lastDash = false
		} else if r == '-' || r == '/' || r == ' ' {
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-.")
}
