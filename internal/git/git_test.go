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
	if err := mgr.CreateWorktree(ctx, info.RootPath, wtPath, "marc/feat-alpha", info.DefaultBranch); err != nil {
		t.Fatalf("CreateWorktree failed: %v", err)
	}

	// Modify tracked file in 2 separate places and add untracked file inside worktree.
	if err := os.WriteFile(filepath.Join(repoDir, "multi.txt"), []byte("1\n2\n3\n4\n5\n6\n7\n8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "multi.txt")
	runGitCmd(t, repoDir, "commit", "-m", "add multi")
	// Sync worktree branch to include multi.txt before testing hunks
	runGitCmd(t, wtPath, "merge", "--ff-only", info.DefaultBranch)

	if err := os.WriteFile(filepath.Join(wtPath, "README.md"), []byte("hello\ncove\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "multi.txt"), []byte("1-edited\n2\n3\n4\n5\n6\n7\n8-edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "notes.txt"), []byte("line 1\nline 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	changes, err := mgr.ListChanges(ctx, wtPath)
	if err != nil {
		t.Fatalf("ListChanges failed: %v", err)
	}
	if len(changes) != 3 {
		t.Fatalf("expected 3 changes, got %+v", changes)
	}
	var multiHunks, notesHunks int
	for _, ch := range changes {
		if ch.Path == "multi.txt" {
			multiHunks = ch.Hunks
		}
		if ch.Path == "notes.txt" {
			notesHunks = ch.Hunks
		}
	}
	if multiHunks != 2 {
		t.Fatalf("expected multi.txt Hunks=2 (two separate edits), got %d (%+v)", multiHunks, changes)
	}
	if notesHunks != 1 {
		t.Fatalf("expected untracked notes.txt Hunks=1, got %d", notesHunks)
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

func TestUnquoteGitPathOctalUTF8(t *testing.T) {
	raw := `"docs/execution-engine/M0-Flyway\345\237\272\347\272\277\346\226\271\346\241\210.md"`
	got := cleanGitPath(raw)
	want := "docs/execution-engine/M0-Flyway基线方案.md"
	if got != want {
		t.Fatalf("cleanGitPath(%q) = %q, want %q", raw, got, want)
	}
}

func TestGitChineseFilenamesAndBranchDiff(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(nil)
	if info := mgr.Check(ctx); !info.Available {
		t.Skip("git is not installed on PATH")
	}

	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "cn-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runGitCmd(t, repoDir, "init")
	runGitCmd(t, repoDir, "config", "user.email", "test@cove.local")
	runGitCmd(t, repoDir, "config", "user.name", "Cove Test")
	// Force core.quotepath=true in repo config to verify our -c core.quotepath=false override works!
	runGitCmd(t, repoDir, "config", "core.quotepath", "true")

	docDir := filepath.Join(repoDir, "docs", "execution-engine")
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docDir, "立项报告.md"), []byte("# 立项报告\n初稿\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", ".")
	runGitCmd(t, repoDir, "commit", "-m", "initial")

	info, err := mgr.ValidateRepo(ctx, repoDir)
	if err != nil {
		t.Fatalf("ValidateRepo failed: %v", err)
	}

	wtPath := filepath.Join(tmp, "worktrees", "m0-flyway")
	if err := mgr.CreateWorktree(ctx, info.RootPath, wtPath, "marc/m0-flyway", info.DefaultBranch); err != nil {
		t.Fatalf("CreateWorktree failed: %v", err)
	}

	// 1. Add untracked Chinese markdown file and modify tracked Chinese file.
	wtDocDir := filepath.Join(wtPath, "docs", "execution-engine")
	planPath := "docs/execution-engine/M0-Flyway基线方案.md"
	if err := os.WriteFile(filepath.Join(wtDocDir, "M0-Flyway基线方案.md"), []byte("# Flyway 方案\n第一行\n第二行\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDocDir, "立项报告.md"), []byte("# 立项报告\n评审通过\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	changes, err := mgr.ListChanges(ctx, wtPath)
	if err != nil {
		t.Fatalf("ListChanges failed: %v", err)
	}
	foundPlan := false
	foundProposal := false
	for _, ch := range changes {
		if ch.Path == planPath {
			foundPlan = true
			if !ch.Untracked || ch.Additions != 3 {
				t.Fatalf("expected untracked plan with 3 lines, got %+v", ch)
			}
		}
		if ch.Path == "docs/execution-engine/立项报告.md" {
			foundProposal = true
			if ch.Additions != 1 || ch.Deletions != 1 {
				t.Fatalf("expected modified proposal +1/-1, got %+v", ch)
			}
		}
	}
	if !foundPlan || !foundProposal {
		t.Fatalf("missing Chinese files in ListChanges: %+v", changes)
	}

	diffPlan, err := mgr.FileDiff(ctx, wtPath, planPath)
	if err != nil {
		t.Fatalf("FileDiff untracked Chinese failed: %v", err)
	}
	if !diffPlan.Untracked || !strings.Contains(diffPlan.Diff, "+# Flyway 方案") {
		t.Fatalf("unexpected untracked Chinese diff: %+v", diffPlan)
	}

	diffProp, err := mgr.FileDiff(ctx, wtPath, "docs/execution-engine/立项报告.md")
	if err != nil {
		t.Fatalf("FileDiff tracked Chinese failed: %v", err)
	}
	if !strings.Contains(diffProp.Diff, "+评审通过") {
		t.Fatalf("unexpected tracked Chinese diff: %+v", diffProp)
	}

	// 2. Commit inside worktree and verify ListBranchChanges & BranchFileDiff & ShowFileAtRef.
	runGitCmd(t, wtPath, "add", ".")
	runGitCmd(t, wtPath, "commit", "-m", "docs: add flyway plan")

	branchChanges, err := mgr.ListBranchChanges(ctx, wtPath, info.DefaultBranch)
	if err != nil {
		t.Fatalf("ListBranchChanges failed: %v", err)
	}
	if len(branchChanges) != 2 {
		t.Fatalf("expected 2 branch changes, got %+v", branchChanges)
	}
	branchDiff, err := mgr.BranchFileDiff(ctx, wtPath, info.DefaultBranch, planPath)
	if err != nil {
		t.Fatalf("BranchFileDiff failed: %v", err)
	}
	if !strings.Contains(branchDiff.Diff, "+# Flyway 方案") {
		t.Fatalf("unexpected branch diff: %+v", branchDiff)
	}

	// Verify ListGitWorktrees & ShowFileAtRef.
	wts, err := mgr.ListGitWorktrees(ctx, info.RootPath)
	if err != nil {
		t.Fatalf("ListGitWorktrees failed: %v", err)
	}
	if len(wts) < 2 {
		t.Fatalf("expected at least 2 git worktrees, got %+v", wts)
	}
	rawBytes, err := mgr.ShowFileAtRef(ctx, info.RootPath, "marc/m0-flyway", planPath)
	if err != nil {
		t.Fatalf("ShowFileAtRef failed: %v", err)
	}
	if !strings.Contains(string(rawBytes), "Flyway 方案") {
		t.Fatalf("unexpected ShowFileAtRef content: %q", string(rawBytes))
	}
}
