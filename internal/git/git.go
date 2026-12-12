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

// RepoInfo holds validated metadata about a local project directory (Git repo or plain folder).
type RepoInfo struct {
	Name          string
	RootPath      string
	DefaultBranch string
	IsGit         bool
}

// HasGitDir reports whether dir directly contains a .git directory or file (worktree/submodule).
func HasGitDir(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// FileChange represents one changed or untracked file in a worktree.
type FileChange struct {
	Path      string `json:"path"`
	Status    string `json:"status"` // M | A | D | R | ? | U
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Hunks     int    `json:"hunks"`
	Untracked bool   `json:"untracked"`
}

// DiffResult holds a single file's unified diff.
type DiffResult struct {
	Path      string `json:"path"`
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated"`
	Untracked bool   `json:"untracked"`
}

// MergeReadiness is a non-mutating assessment for merging a worktree branch into the repo root.
type MergeReadiness struct {
	CanMerge     bool   `json:"canMerge"`
	SourceBranch string `json:"sourceBranch"`
	TargetBranch string `json:"targetBranch"`
	Reason       string `json:"reason,omitempty"`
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

// WorktreeEntry describes a Git worktree reported by `git worktree list --porcelain`.
type WorktreeEntry struct {
	Path   string
	Branch string
	Head   string
}

func (m *Manager) run(ctx context.Context, cwd string, args ...string) (string, string, error) {
	exe, err := m.resolveGit()
	if err != nil {
		return "", "", err
	}
	fullArgs := args
	if len(args) > 0 && args[0] != "--version" {
		fullArgs = make([]string, 0, len(args)+2)
		fullArgs = append(fullArgs, "-c", "core.quotepath=false")
		fullArgs = append(fullArgs, args...)
	}
	cmd := exec.CommandContext(ctx, exe, fullArgs...)
	hideGitWindow(cmd)
	if cwd != "" {
		cmd.Dir = cwd
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	return stdout.String(), stderr.String(), err
}

// unquoteGitPath decodes Git's C-style quoted paths (including octal UTF-8 byte escapes like \345\237\272)
// into a clean UTF-8 path before any slash normalization.
func unquoteGitPath(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	inner := s[1 : len(s)-1]
	buf := make([]byte, 0, len(inner))
	for i := 0; i < len(inner); i++ {
		if inner[i] != '\\' || i+1 >= len(inner) {
			buf = append(buf, inner[i])
			continue
		}
		i++
		switch inner[i] {
		case '\\':
			buf = append(buf, '\\')
		case '"':
			buf = append(buf, '"')
		case 'n':
			buf = append(buf, '\n')
		case 'r':
			buf = append(buf, '\r')
		case 't':
			buf = append(buf, '\t')
		case 'b':
			buf = append(buf, '\b')
		case 'f':
			buf = append(buf, '\f')
		case 'a':
			buf = append(buf, '\a')
		case 'v':
			buf = append(buf, '\v')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			if i+2 < len(inner) &&
				inner[i+1] >= '0' && inner[i+1] <= '7' &&
				inner[i+2] >= '0' && inner[i+2] <= '7' {
				v := (inner[i]-'0')*64 + (inner[i+1]-'0')*8 + (inner[i+2] - '0')
				buf = append(buf, byte(v))
				i += 2
			} else {
				buf = append(buf, inner[i])
			}
		default:
			buf = append(buf, inner[i])
		}
	}
	return string(buf)
}

func cleanGitPath(raw string) string {
	return filepath.ToSlash(unquoteGitPath(raw))
}

func extractGitRenamedTarget(raw string) string {
	s := strings.TrimSpace(raw)
	// Walk outside double quotes to find " -> " delimiter safely.
	inQuote := false
	escaped := false
	for i := 0; i+4 <= len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inQuote {
			escaped = true
			continue
		}
		if ch == '"' {
			inQuote = !inQuote
			continue
		}
		if !inQuote && s[i:i+4] == " -> " {
			return strings.TrimSpace(s[i+4:])
		}
	}
	return s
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

// InspectProjectDir validates any existing local directory. If it belongs to a Git repository,
// its Git root and default branch are detected; otherwise it is returned cleanly as a non-Git project.
func (m *Manager) InspectProjectDir(ctx context.Context, rootPath string) (RepoInfo, error) {
	clean := strings.TrimSpace(rootPath)
	if clean == "" {
		return RepoInfo{}, errors.New("project path is required")
	}
	abs, err := filepath.Abs(clean)
	if err != nil {
		return RepoInfo{}, fmt.Errorf("invalid path: %w", err)
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return RepoInfo{}, fmt.Errorf("directory does not exist: %s", abs)
	}

	topOut, _, err := m.run(ctx, abs, "rev-parse", "--show-toplevel")
	if err == nil && strings.TrimSpace(topOut) != "" {
		repoRoot := filepath.Clean(strings.TrimSpace(topOut))
		defaultBranch := m.detectDefaultBranch(ctx, repoRoot)
		return RepoInfo{
			Name:          filepath.Base(repoRoot),
			RootPath:      repoRoot,
			DefaultBranch: defaultBranch,
			IsGit:         true,
		}, nil
	}

	absClean := filepath.Clean(abs)
	name := filepath.Base(absClean)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = absClean
	}
	return RepoInfo{
		Name:          name,
		RootPath:      absClean,
		DefaultBranch: "",
		IsGit:         false,
	}, nil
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
		IsGit:         true,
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

// safeRelativeFile resolves a user-provided path without allowing it to escape a worktree.
func safeRelativeFile(worktreePath, relPath string) (string, string, error) {
	relPath = strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	if relPath == "" || filepath.IsAbs(filepath.FromSlash(relPath)) || filepath.VolumeName(filepath.FromSlash(relPath)) != "" {
		return "", "", errors.New("file path must be relative to the worktree")
	}
	clean := filepath.Clean(filepath.FromSlash(relPath))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", "", errors.New("file path escapes worktree directory")
	}
	absRoot, err := filepath.Abs(worktreePath)
	if err != nil {
		return "", "", err
	}
	absPath, err := filepath.Abs(filepath.Join(absRoot, clean))
	if err != nil {
		return "", "", err
	}
	relCheck, err := filepath.Rel(absRoot, absPath)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) || filepath.IsAbs(relCheck) {
		return "", "", errors.New("file path escapes worktree directory")
	}
	return filepath.ToSlash(clean), absPath, nil
}

// RestoreFile discards a single file's staged and unstaged changes from HEAD. Untracked files are removed.
func (m *Manager) RestoreFile(ctx context.Context, worktreePath, relPath string) error {
	cleanRel, absPath, err := safeRelativeFile(worktreePath, relPath)
	if err != nil {
		return err
	}
	changes, err := m.ListChanges(ctx, worktreePath)
	if err != nil {
		return err
	}
	var selected *FileChange
	for i := range changes {
		if filepath.ToSlash(changes[i].Path) == cleanRel {
			selected = &changes[i]
			break
		}
	}
	if selected == nil {
		return fmt.Errorf("%q is not currently changed", cleanRel)
	}
	if selected.Untracked {
		// Do not follow symlinks in parent components when deleting untracked files.
		root, err := filepath.Abs(worktreePath)
		if err != nil {
			return err
		}
		parts := strings.Split(cleanRel, "/")
		current := root
		for _, part := range parts[:len(parts)-1] {
			current = filepath.Join(current, part)
			info, statErr := os.Lstat(current)
			if statErr != nil {
				return statErr
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return errors.New("refusing to remove a file through a symlink or non-directory parent")
			}
		}
		info, statErr := os.Lstat(absPath)
		if statErr != nil {
			return statErr
		}
		if info.IsDir() {
			return errors.New("refusing to remove a directory as a file")
		}
		return os.Remove(absPath)
	}
	_, stderr, err := m.run(ctx, worktreePath, "restore", "--source=HEAD", "--staged", "--worktree", "--", ":(literal)"+cleanRel)
	if err != nil {
		return fmt.Errorf("git restore failed: %s", strings.TrimSpace(stderr))
	}
	return nil
}

// AssessMerge checks whether a worktree branch can be safely fast-forwarded into the repo root.
func (m *Manager) AssessMerge(ctx context.Context, repoRoot, worktreePath string) MergeReadiness {
	result := MergeReadiness{}
	rootStatus, _, err := m.run(ctx, repoRoot, "status", "--porcelain=v1", "-uall")
	if err != nil {
		result.Reason = "无法读取项目目录的 Git 状态"
		return result
	}
	if strings.TrimSpace(rootStatus) != "" {
		result.Reason = "项目目录有未提交改动，请先处理后再合并"
		return result
	}
	worktreeStatus, _, err := m.run(ctx, worktreePath, "status", "--porcelain=v1", "-uall")
	if err != nil {
		result.Reason = "无法读取 Worktree 的 Git 状态"
		return result
	}
	if strings.TrimSpace(worktreeStatus) != "" {
		result.Reason = "Worktree 有未提交改动；请先提交这些改动或保留分支单独处理"
		return result
	}
	if branch, _, branchErr := m.run(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD"); branchErr == nil {
		result.TargetBranch = strings.TrimSpace(branch)
	}
	if branch, _, branchErr := m.run(ctx, worktreePath, "rev-parse", "--abbrev-ref", "HEAD"); branchErr == nil {
		result.SourceBranch = strings.TrimSpace(branch)
	}
	if result.TargetBranch == "" || result.TargetBranch == "HEAD" {
		result.Reason = "项目目录当前处于 detached HEAD，无法合并"
		return result
	}
	if result.SourceBranch == "" || result.SourceBranch == "HEAD" {
		result.Reason = "Worktree 当前处于 detached HEAD，无法合并"
		return result
	}
	if result.SourceBranch == result.TargetBranch {
		result.Reason = "源分支与项目当前分支相同"
		return result
	}
	rootHead, _, err := m.run(ctx, repoRoot, "rev-parse", "HEAD")
	if err != nil {
		result.Reason = "无法读取项目目录当前提交"
		return result
	}
	sourceHead, _, err := m.run(ctx, worktreePath, "rev-parse", "HEAD")
	if err != nil {
		result.Reason = "无法读取 Worktree 当前提交"
		return result
	}
	if strings.TrimSpace(rootHead) == strings.TrimSpace(sourceHead) {
		result.Reason = "Worktree 没有可合并的新提交"
		return result
	}
	base, _, err := m.run(ctx, repoRoot, "merge-base", strings.TrimSpace(rootHead), strings.TrimSpace(sourceHead))
	if err != nil || strings.TrimSpace(base) != strings.TrimSpace(rootHead) {
		result.Reason = "两个分支已经分叉，当前只能安全快进的合并方式不适用"
		return result
	}
	result.CanMerge = true
	return result
}

// MergeFastForward merges the worktree branch into the currently checked out project branch.
func (m *Manager) MergeFastForward(ctx context.Context, repoRoot, worktreePath string) (MergeReadiness, error) {
	readiness := m.AssessMerge(ctx, repoRoot, worktreePath)
	if !readiness.CanMerge {
		return readiness, errors.New(readiness.Reason)
	}
	_, stderr, err := m.run(ctx, repoRoot, "merge", "--ff-only", readiness.SourceBranch)
	if err != nil {
		return readiness, fmt.Errorf("git 快进合并失败：%s", strings.TrimSpace(stderr))
	}
	return readiness, nil
}

// PruneWorktrees removes stale administrative metadata for deleted worktree directories.
func (m *Manager) PruneWorktrees(ctx context.Context, repoRoot string) error {
	_, stderr, err := m.run(ctx, repoRoot, "worktree", "prune")
	if err != nil {
		return fmt.Errorf("git worktree prune failed: %s", strings.TrimSpace(stderr))
	}
	return nil
}

// ListGitWorktrees returns all active worktrees registered with Git for repoRoot,
// including worktrees created directly via `git worktree add` outside Cove.
func (m *Manager) ListGitWorktrees(ctx context.Context, repoRoot string) ([]WorktreeEntry, error) {
	out, stderr, err := m.run(ctx, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("git worktree list failed: %s", strings.TrimSpace(stderr))
	}
	var entries []WorktreeEntry
	var cur *WorktreeEntry
	flush := func() {
		if cur != nil && strings.TrimSpace(cur.Path) != "" {
			entries = append(entries, *cur)
		}
		cur = nil
	}
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			flush()
			p := filepath.Clean(strings.TrimSpace(strings.TrimPrefix(line, "worktree ")))
			cur = &WorktreeEntry{Path: p}
		} else if cur != nil && strings.HasPrefix(line, "HEAD ") {
			cur.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
		} else if cur != nil && strings.HasPrefix(line, "branch ") {
			b := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
			cur.Branch = strings.TrimPrefix(b, "refs/heads/")
		}
	}
	flush()
	return entries, nil
}

// ShowFileAtRef reads a file's raw bytes from a Git ref (branch/commit) via `git show <ref>:<relPath>`.
func (m *Manager) ShowFileAtRef(ctx context.Context, repoRoot, ref, relPath string) ([]byte, error) {
	exe, err := m.resolveGit()
	if err != nil {
		return nil, err
	}
	cleanRel := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "./")
	if cleanRel == "" || strings.HasPrefix(cleanRel, "/") || strings.Contains(cleanRel, "..") {
		return nil, errors.New("invalid relative git path")
	}
	cmd := exec.CommandContext(ctx, exe, "-c", "core.quotepath=false", "show", fmt.Sprintf("%s:%s", strings.TrimSpace(ref), cleanRel))
	hideGitWindow(cmd)
	cmd.Dir = repoRoot
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git show failed: %s", strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// ListFilesAtRef lists file paths tracked in a Git ref via `git ls-tree -r --name-only <ref>`.
func (m *Manager) ListFilesAtRef(ctx context.Context, repoRoot, ref string) ([]string, error) {
	out, stderr, err := m.run(ctx, repoRoot, "ls-tree", "-r", "--name-only", strings.TrimSpace(ref))
	if err != nil {
		return nil, fmt.Errorf("git ls-tree failed: %s", strings.TrimSpace(stderr))
	}
	var files []string
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		files = append(files, cleanGitPath(line))
	}
	return files, nil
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
			p := cleanGitPath(extractGitRenamedTarget(parts[2]))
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

	// Count contiguous edit hunks per file via `--unified=0` in a single git invocation.
	hunks := map[string]int{}
	if diffAll, _, err := m.run(ctx, worktreePath, "diff", "HEAD", "--unified=0"); err == nil {
		hunks = parseDiffHunkCounts(diffAll)
	} else {
		if uDiff, _, err2 := m.run(ctx, worktreePath, "diff", "--unified=0"); err2 == nil {
			for k, v := range parseDiffHunkCounts(uDiff) {
				hunks[k] += v
			}
		}
		if sDiff, _, err3 := m.run(ctx, worktreePath, "diff", "--cached", "--unified=0"); err3 == nil {
			for k, v := range parseDiffHunkCounts(sDiff) {
				hunks[k] += v
			}
		}
	}

	changes := []FileChange{}
	for _, rawLine := range strings.Split(statusOut, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if len(line) < 4 {
			continue
		}
		xy := line[:2]
		filePath := extractGitRenamedTarget(strings.TrimSpace(line[3:]))
		filePath = cleanGitPath(filePath)

		untracked := xy == "??"
		status := classifyStatus(xy)
		st := stats[filePath]
		hunkCount := hunks[filePath]

		if untracked {
			if n, ok := countFileLines(filepath.Join(worktreePath, filepath.FromSlash(filePath))); ok {
				st[0] = n
			}
			if hunkCount == 0 {
				hunkCount = 1
			}
		} else if hunkCount == 0 && (st[0] > 0 || st[1] > 0 || status == "A" || status == "D") {
			hunkCount = 1
		}

		changes = append(changes, FileChange{
			Path:      filePath,
			Status:    status,
			Additions: st[0],
			Deletions: st[1],
			Hunks:     hunkCount,
			Untracked: untracked,
		})
	}
	return changes, nil
}

// parseDiffHunkCounts parses `git diff --unified=0` output and counts `@@ ... @@` edit hunks per file.
func parseDiffHunkCounts(diffOut string) map[string]int {
	counts := map[string]int{}
	curFile := ""
	for _, rawLine := range strings.Split(diffOut, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.HasPrefix(line, "diff --git ") {
			curFile = ""
			if idx := strings.LastIndex(line, " b/"); idx >= 0 {
				curFile = cleanGitPath(strings.TrimSpace(line[idx+3:]))
			} else if idx := strings.LastIndex(line, ` "b/`); idx >= 0 {
				curFile = strings.TrimPrefix(cleanGitPath(strings.TrimSpace(line[idx+1:])), "b/")
			}
			continue
		}
		if strings.HasPrefix(line, "+++ b/") {
			curFile = cleanGitPath(strings.TrimSpace(strings.TrimPrefix(line, "+++ b/")))
			continue
		}
		if strings.HasPrefix(line, `+++ "b/`) {
			curFile = strings.TrimPrefix(cleanGitPath(strings.TrimSpace(strings.TrimPrefix(line, "+++ "))), "b/")
			continue
		}
		if strings.HasPrefix(line, "--- a/") && curFile == "" {
			curFile = cleanGitPath(strings.TrimSpace(strings.TrimPrefix(line, "--- a/")))
			continue
		}
		if strings.HasPrefix(line, `--- "a/`) && curFile == "" {
			curFile = strings.TrimPrefix(cleanGitPath(strings.TrimSpace(strings.TrimPrefix(line, "--- "))), "a/")
			continue
		}
		if strings.HasPrefix(line, "@@ ") && curFile != "" {
			counts[curFile]++
		}
	}
	return counts
}

// ListBranchChanges returns committed changes on HEAD relative to baseBranch (`baseBranch...HEAD`).
func (m *Manager) ListBranchChanges(ctx context.Context, worktreePath, baseBranch string) ([]FileChange, error) {
	base := strings.TrimSpace(baseBranch)
	if base == "" {
		base = "main"
	}
	spec := base + "...HEAD"
	statusOut, stderr, err := m.run(ctx, worktreePath, "diff", "--name-status", spec)
	if err != nil {
		// Fallback to two-dot range if merge-base is unavailable (e.g. orphan history).
		spec = base + "..HEAD"
		statusOut, stderr, err = m.run(ctx, worktreePath, "diff", "--name-status", spec)
		if err != nil {
			return nil, fmt.Errorf("git branch diff failed: %s", strings.TrimSpace(stderr))
		}
	}

	stats := map[string][2]int{}
	if numOut, _, err := m.run(ctx, worktreePath, "diff", "--numstat", spec); err == nil {
		for _, line := range strings.Split(numOut, "\n") {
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
			p := cleanGitPath(extractGitRenamedTarget(parts[2]))
			if len(parts) >= 4 {
				// git diff --numstat -M outputs old\tnew in separate columns when renamed
				p = cleanGitPath(parts[len(parts)-1])
			}
			stats[p] = [2]int{add, del}
		}
	}

	hunks := map[string]int{}
	if diffAll, _, err := m.run(ctx, worktreePath, "diff", "--unified=0", spec); err == nil {
		hunks = parseDiffHunkCounts(diffAll)
	}

	changes := []FileChange{}
	for _, rawLine := range strings.Split(statusOut, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		code := strings.TrimSpace(parts[0])
		filePath := cleanGitPath(parts[len(parts)-1])
		status := "M"
		switch {
		case strings.HasPrefix(code, "A"):
			status = "A"
		case strings.HasPrefix(code, "D"):
			status = "D"
		case strings.HasPrefix(code, "R"):
			status = "R"
		case strings.HasPrefix(code, "C"):
			status = "A"
		}
		st := stats[filePath]
		hunkCount := hunks[filePath]
		if hunkCount == 0 && (st[0] > 0 || st[1] > 0 || status == "A" || status == "D") {
			hunkCount = 1
		}
		changes = append(changes, FileChange{
			Path:      filePath,
			Status:    status,
			Additions: st[0],
			Deletions: st[1],
			Hunks:     hunkCount,
			Untracked: false,
		})
	}
	return changes, nil
}

// BranchFileDiff returns a single file's committed unified diff against baseBranch (`baseBranch...HEAD`).
func (m *Manager) BranchFileDiff(ctx context.Context, worktreePath, baseBranch, relPath string) (DiffResult, error) {
	relPath = filepath.ToSlash(strings.TrimSpace(relPath))
	if relPath == "" {
		return DiffResult{}, errors.New("file path is required")
	}
	if strings.HasPrefix(relPath, "/") || strings.Contains(relPath, "..") {
		return DiffResult{}, errors.New("invalid relative file path")
	}
	base := strings.TrimSpace(baseBranch)
	if base == "" {
		base = "main"
	}
	diffOut, _, err := m.run(ctx, worktreePath, "diff", base+"...HEAD", "--", relPath)
	if err != nil {
		diffOut, _, err = m.run(ctx, worktreePath, "diff", base+"..HEAD", "--", relPath)
		if err != nil {
			return DiffResult{}, err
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
