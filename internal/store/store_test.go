package store

import (
	"context"
	"database/sql"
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

func TestStoreSchemaMigrationAndChatUXFields(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy_v01.db")

	// Simulate an existing v0.1 database lacking the new columns.
	rawDB, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	legacySchema := `
CREATE TABLE repos (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, root_path TEXT NOT NULL UNIQUE,
  default_branch TEXT NOT NULL DEFAULT 'main', color TEXT NOT NULL DEFAULT '#2563eb', created_at INTEGER NOT NULL
);
CREATE TABLE worktrees (
  id TEXT PRIMARY KEY, repo_id TEXT NOT NULL, name TEXT NOT NULL, branch TEXT NOT NULL,
  path TEXT NOT NULL UNIQUE, created_at INTEGER NOT NULL
);
CREATE TABLE sessions (
  id TEXT PRIMARY KEY, worktree_id TEXT NOT NULL, adapter_id TEXT NOT NULL, title TEXT NOT NULL,
  pid INTEGER, status TEXT NOT NULL, mode TEXT NOT NULL DEFAULT 'chat', model TEXT NOT NULL DEFAULT '',
  cli_session TEXT NOT NULL DEFAULT '', exit_code INTEGER, log_path TEXT NOT NULL,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);
CREATE TABLE messages (
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL, role TEXT NOT NULL, content TEXT NOT NULL,
  steps_json TEXT NOT NULL DEFAULT '[]', model TEXT NOT NULL DEFAULT '', duration_ms INTEGER, created_at INTEGER NOT NULL
);
INSERT INTO repos VALUES ('r1','demo','C:\demo','main','#2563eb',1000);
INSERT INTO worktrees VALUES ('w1','r1','wt','cove/wt','C:\wt',1000);
INSERT INTO sessions VALUES ('s1','w1','claude','Claude',NULL,'idle','chat','claude-sonnet-4-6','',NULL,'s1.log',1000,1000);
INSERT INTO messages VALUES ('m1','s1','assistant','hi','[]','claude-sonnet-4-6',50,1000);
`
	if _, err := rawDB.Exec(legacySchema); err != nil {
		t.Fatalf("seed legacy schema: %v", err)
	}
	_ = rawDB.Close()

	// Re-open via store.Open to trigger safe ALTER TABLE migrations.
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	defer st.Close()

	sess, err := st.GetSession(ctx, "s1")
	if err != nil {
		t.Fatalf("GetSession migrated: %v", err)
	}
	if sess.PermissionMode != "acceptEdits" || sess.Effort != "medium" || sess.TodosJSON != "[]" {
		t.Fatalf("unexpected migrated defaults: %+v", sess)
	}

	perm := "bypassPermissions"
	eff := "high"
	updated, err := st.UpdateSession(ctx, "s1", SessionPatch{PermissionMode: &perm, Effort: &eff})
	if err != nil {
		t.Fatalf("UpdateSession: %v", err)
	}
	if updated.PermissionMode != "bypassPermissions" || updated.Effort != "high" {
		t.Fatalf("expected updated permissionMode/effort, got %+v", updated)
	}

	todosJSON := `[{"id":"1","content":"Run tests","status":"completed"}]`
	if err := st.UpdateSessionTodos(ctx, "s1", todosJSON); err != nil {
		t.Fatalf("UpdateSessionTodos: %v", err)
	}
	sessAfter, _ := st.GetSession(ctx, "s1")
	if sessAfter.TodosJSON != todosJSON {
		t.Fatalf("expected persisted todosJson %s, got %s", todosJSON, sessAfter.TodosJSON)
	}

	dur := int64(250)
	actionsJSON := `[{"id":"allow-bash-continue","label":"允许执行命令","style":"primary","kind":"set_permission_and_reply"}]`
	usageJSON := `{"inputTokens":500,"outputTokens":120}`
	if err := st.UpdateMessageFull(ctx, "m1", "updated", "[]", actionsJSON, usageJSON, "claude-sonnet-4-6", &dur); err != nil {
		t.Fatalf("UpdateMessageFull: %v", err)
	}

	msgs, err := st.ListMessages(ctx, "s1")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("ListMessages: %+v err=%v", msgs, err)
	}
	if msgs[0].ActionsJSON != actionsJSON || msgs[0].UsageJSON != usageJSON || msgs[0].AttachmentsJSON != "[]" {
		t.Fatalf("unexpected migrated message fields: %+v", msgs[0])
	}
}

func TestStoreCoalescesNullableLegacyColumns(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "nullable_legacy.db")

	rawDB, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	// Seed a database where columns are nullable and populated with NULLs.
	seed := `
CREATE TABLE repos (id TEXT PRIMARY KEY, name TEXT NOT NULL, root_path TEXT NOT NULL UNIQUE, default_branch TEXT NOT NULL, color TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE TABLE worktrees (id TEXT PRIMARY KEY, repo_id TEXT NOT NULL, name TEXT NOT NULL, branch TEXT NOT NULL, path TEXT NOT NULL UNIQUE, created_at INTEGER NOT NULL);
CREATE TABLE sessions (id TEXT PRIMARY KEY, worktree_id TEXT NOT NULL, adapter_id TEXT NOT NULL, title TEXT NOT NULL, pid INTEGER, status TEXT NOT NULL, mode TEXT, model TEXT, permission_mode TEXT, effort TEXT, todos_json TEXT, cli_session TEXT, exit_code INTEGER, log_path TEXT, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE TABLE messages (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, role TEXT NOT NULL, content TEXT NOT NULL, steps_json TEXT, actions_json TEXT, attachments_json TEXT, usage_json TEXT, model TEXT, duration_ms INTEGER, created_at INTEGER NOT NULL);
INSERT INTO repos VALUES ('r1', 'demo', 'D:\demo', 'main', '#2563eb', 100);
INSERT INTO worktrees VALUES ('w1', 'r1', 'wt', 'cove/wt', 'D:\wt', 100);
INSERT INTO sessions VALUES ('s1', 'w1', 'claude', 'Claude', NULL, 'idle', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 100, 100);
INSERT INTO messages VALUES ('m1', 's1', 'assistant', 'hello', NULL, NULL, NULL, NULL, NULL, NULL, 101);
`
	if _, err := rawDB.Exec(seed); err != nil {
		t.Fatalf("seed nullable db: %v", err)
	}
	_ = rawDB.Close()

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open nullable db: %v", err)
	}
	defer st.Close()

	sessions, err := st.ListSessions(ctx, "")
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions failed: %+v err=%v", sessions, err)
	}
	if sessions[0].PermissionMode != "acceptEdits" || sessions[0].Effort != "medium" || sessions[0].TodosJSON != "[]" {
		t.Fatalf("unexpected coalesced session: %+v", sessions[0])
	}

	msgs, err := st.ListMessages(ctx, "s1")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("ListMessages failed: %+v err=%v", msgs, err)
	}
	if msgs[0].StepsJSON != "[]" || msgs[0].ActionsJSON != "[]" || msgs[0].AttachmentsJSON != "[]" || msgs[0].UsageJSON != "{}" {
		t.Fatalf("unexpected coalesced message: %+v", msgs[0])
	}
}

func TestStoreContextWindowAndLeadOrchestrationFields(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v03_fields.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	repo := Repo{
		ID:            "repo_lead",
		Name:          "cove",
		RootPath:      `D:\code\cove`,
		DefaultBranch: "main",
	}
	if err := st.CreateRepo(ctx, repo); err != nil {
		t.Fatalf("CreateRepo: %v", err)
	}
	gotRepo, err := st.GetRepo(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepo: %v", err)
	}
	if gotRepo.LeadAdapterID != "claude-deepseek" || gotRepo.LeadModel != "" {
		t.Fatalf("unexpected default lead config: %+v", gotRepo)
	}

	updatedRepo, err := st.UpdateRepoLead(ctx, repo.ID, "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatalf("UpdateRepoLead: %v", err)
	}
	if updatedRepo.LeadAdapterID != "claude" || updatedRepo.LeadModel != "claude-sonnet-4-6" {
		t.Fatalf("expected updated lead config, got %+v", updatedRepo)
	}

	leadWt := Worktree{
		ID:     "wt_lead_repo_lead",
		RepoID: repo.ID,
		Name:   "主控 Agent",
		Branch: "main",
		Path:   repo.RootPath,
		IsLead: true,
	}
	if err := st.CreateWorktree(ctx, leadWt); err != nil {
		t.Fatalf("CreateWorktree lead: %v", err)
	}
	foundLeadWt, err := st.FindLeadWorktree(ctx, repo.ID)
	if err != nil || !foundLeadWt.IsLead || foundLeadWt.ID != leadWt.ID {
		t.Fatalf("FindLeadWorktree: %+v err=%v", foundLeadWt, err)
	}

	leadSess := Session{
		ID:         "sess_lead_1",
		WorktreeID: leadWt.ID,
		AdapterID:  "claude",
		Title:      "主控 Agent",
		Status:     "idle",
		Mode:       "chat",
		Model:      "claude-sonnet-4-6",
		Role:       "lead",
		LogPath:    "lead.log",
	}
	if err := st.CreateSession(ctx, leadSess); err != nil {
		t.Fatalf("CreateSession lead: %v", err)
	}

	cw := 200000
	patched, err := st.UpdateSession(ctx, leadSess.ID, SessionPatch{ContextWindow: &cw})
	if err != nil {
		t.Fatalf("UpdateSession contextWindow: %v", err)
	}
	if patched.ContextWindow != 200000 {
		t.Fatalf("expected contextWindow=200000, got %d", patched.ContextWindow)
	}

	if err := st.UpdateSessionContextTokens(ctx, leadSess.ID, 14250); err != nil {
		t.Fatalf("UpdateSessionContextTokens: %v", err)
	}
	reloaded, err := st.GetSession(ctx, leadSess.ID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if reloaded.ContextWindow != 200000 || reloaded.ContextTokens != 14250 || reloaded.Role != "lead" {
		t.Fatalf("unexpected reloaded lead session: %+v", reloaded)
	}

	// Create child worker session
	wtChild := Worktree{
		ID:     "wt_child_1",
		RepoID: repo.ID,
		Name:   "fix-ui",
		Branch: "cove/fix-ui",
		Path:   `D:\data\workspaces\cove\fix-ui`,
	}
	if err := st.CreateWorktree(ctx, wtChild); err != nil {
		t.Fatalf("CreateWorktree child: %v", err)
	}
	childSess := Session{
		ID:              "sess_child_1",
		WorktreeID:      wtChild.ID,
		AdapterID:       "claude-deepseek",
		Title:           "fix-ui",
		Status:          "idle",
		Mode:            "chat",
		Model:           "deepseek-chat",
		Role:            "worker",
		ParentSessionID: leadSess.ID,
		LogPath:         "child.log",
	}
	if err := st.CreateSession(ctx, childSess); err != nil {
		t.Fatalf("CreateSession child: %v", err)
	}

	workers, err := st.ListWorkerSessions(ctx, repo.ID, leadSess.ID)
	if err != nil || len(workers) != 1 || workers[0].ID != childSess.ID || workers[0].ParentSessionID != leadSess.ID {
		t.Fatalf("ListWorkerSessions: %+v err=%v", workers, err)
	}
}
