package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestStoreLifecycleAndReconciliation(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "cove.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	repo := Repo{
		ID:            "repo_1",
		Name:          "demo",
		RootPath:      `D:\code\demo`,
		DefaultBranch: "main",
	}
	if err := st.CreateRepo(ctx, repo); err != nil {
		t.Fatalf("CreateRepo failed: %v", err)
	}
	repos, err := st.ListRepos(ctx)
	if err != nil || len(repos) != 1 || repos[0].Color == "" {
		t.Fatalf("unexpected repos: %+v, err=%v", repos, err)
	}

	wt := Worktree{
		ID:     "wt_1",
		RepoID: repo.ID,
		Name:   "feat-test",
		Branch: "cove/feat-test",
		Path:   `D:\data\workspaces\demo\feat-test`,
	}
	if err := st.CreateWorktree(ctx, wt); err != nil {
		t.Fatalf("CreateWorktree failed: %v", err)
	}

	pid := 4242
	sessRunning := Session{
		ID:         "sess_running",
		WorktreeID: wt.ID,
		AdapterID:  "claude",
		Title:      "Claude Code",
		PID:        &pid,
		Status:     "running",
		Mode:       "chat",
		Model:      "claude-sonnet-4-6",
		LogPath:    "sess_running.log",
	}
	if err := st.CreateSession(ctx, sessRunning); err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}

	msg := Message{
		ID:        "msg_1",
		SessionID: sessRunning.ID,
		Role:      "user",
		Content:   "hello cove",
		StepsJSON: "[]",
		Model:     "claude-sonnet-4-6",
	}
	if err := st.CreateMessage(ctx, msg); err != nil {
		t.Fatalf("CreateMessage failed: %v", err)
	}

	dur := int64(320)
	if err := st.UpdateMessage(ctx, msg.ID, "hello updated", `[{"id":"1","name":"Read","status":"done"}]`, "claude-sonnet-4-6", &dur); err != nil {
		t.Fatalf("UpdateMessage failed: %v", err)
	}

	msgs, err := st.ListMessages(ctx, sessRunning.ID)
	if err != nil || len(msgs) != 1 || msgs[0].Content != "hello updated" || msgs[0].DurationMs == nil || *msgs[0].DurationMs != 320 {
		t.Fatalf("unexpected messages: %+v, err=%v", msgs, err)
	}

	// Re-open store to verify startup reconciliation marks stale running sessions as exited.
	if err := st.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("re-Open failed: %v", err)
	}
	defer st2.Close()

	reconciled, err := st2.GetSession(ctx, sessRunning.ID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if reconciled.Status != "exited" {
		t.Fatalf("expected stale session status=exited after reopen, got %q", reconciled.Status)
	}
	if reconciled.PID != nil {
		t.Fatalf("expected reconciled session PID to be cleared, got %v", *reconciled.PID)
	}

	// Deleting repo should cascade worktrees, sessions, and messages.
	if err := st2.DeleteRepo(ctx, repo.ID); err != nil {
		t.Fatalf("DeleteRepo failed: %v", err)
	}
	wts, _ := st2.ListWorktrees(ctx, "")
	if len(wts) != 0 {
		t.Fatalf("expected cascade delete of worktrees, got %d", len(wts))
	}
	sessions, _ := st2.ListSessions(ctx, "")
	if len(sessions) != 0 {
		t.Fatalf("expected cascade delete of sessions, got %d", len(sessions))
	}
}
