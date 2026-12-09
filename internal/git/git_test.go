package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestGitWorktreeAndDiffLifecycle(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(nil)

	if info := mgr.Check(ctx); !info.Available {
		t.Skip("git is not installed on PATH")
	}

	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "sample-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runGitCmd(t, repoDir, "init")
	runGitCmd(t, repoDir, "config", "user.email", "test@cove.local")
	runGitCmd(t, repoDir, "config", "user.name", "Cove Test")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "README.md")
	runGitCmd(t, repoDir, "commit", "-m", "initial commit")

	info, err := mgr.ValidateRepo(ctx, repoDir)
	if err != nil {
		t.Fatalf("ValidateRepo failed: %v", err)
	}
	if info.Name != "sample-repo" || info.DefaultBranch == "" {
		t.Fatalf("unexpected repo info: %+v", info)
	}

	wtPath := filepath.Join(tmp, "worktrees", "feat-alpha")
	if err := mgr.CreateWorktree(ctx, info.RootPath, wtPath, "cove/feat-alpha", info.DefaultBranch); err != nil {
		t.Fatalf("CreateWorktree failed: %v", err)
	}

	// Modify tracked file and add untracked file inside worktree.
	if err := os.WriteFile(filepath.Join(wtPath, "README.md"), []byte("hello\ncove\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "notes.txt"), []byte("line 1\nline 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	changes, err := mgr.ListChanges(ctx, wtPath)
	if err != nil {
		t.Fatalf("ListChanges failed: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("expected 2 changes, got %+v", changes)
	}

	diffTracked, err := mgr.FileDiff(ctx, wtPath, "README.md")
	if err != nil {
		t.Fatalf("FileDiff tracked failed: %v", err)
	}
	if !strings.Contains(diffTracked.Diff, "+cove") {
		t.Fatalf("expected +cove in tracked diff, got:\n%s", diffTracked.Diff)
	}

	diffUntracked, err := mgr.FileDiff(ctx, wtPath, "notes.txt")
	if err != nil {
		t.Fatalf("FileDiff untracked failed: %v", err)
	}
	if !diffUntracked.Untracked || !strings.Contains(diffUntracked.Diff, "+line 1") {
		t.Fatalf("unexpected untracked diff: %+v", diffUntracked)
	}

	// Reject path traversal.
	if _, err := mgr.FileDiff(ctx, wtPath, "../escape.txt"); err == nil {
		t.Fatalf("expected path traversal error")
	}

	// Remove worktree with force since it has uncommitted changes.
	if err := mgr.RemoveWorktree(ctx, info.RootPath, wtPath, true); err != nil {
		t.Fatalf("RemoveWorktree failed: %v", err)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree dir to be removed")
	}
}
