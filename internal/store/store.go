package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// RepoColorPalette defines distinct high-contrast colors assigned to added repos.
var RepoColorPalette = []string{
	"#2563eb", // blue
	"#7c3aed", // violet
	"#059669", // emerald
	"#d97706", // amber
	"#e11d48", // rose
	"#0891b2", // cyan
	"#4f46e5", // indigo
	"#ea580c", // orange
}

// Repo represents a registered local project directory (Git repository or plain folder).
type Repo struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	RootPath             string `json:"rootPath"`
	DefaultBranch        string `json:"defaultBranch"`
	IsGit                bool   `json:"isGit"`
	Color                string `json:"color"`
	LeadAdapterID        string `json:"leadAdapterId"`
	LeadModel            string `json:"leadModel"`
	PermissionMode       string `json:"permissionMode"`
	CreatedAt            int64  `json:"createdAt"`
}

// Worktree represents a managed Git worktree belonging to a Repo.
type Worktree struct {
	ID        string `json:"id"`
	RepoID    string `json:"repoId"`
	Name      string `json:"name"`
	Branch    string `json:"branch"`
	Path      string `json:"path"`
	IsLead    bool   `json:"isLead,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

// Session represents an agent or terminal session bound to a Worktree.
type Session struct {
	ID              string `json:"id"`
	WorktreeID      string `json:"worktreeId"`
	AdapterID       string `json:"adapterId"`
	Title           string `json:"title"`
	PID             *int   `json:"pid,omitempty"`
	Status          string `json:"status"`          // starting | running | waiting | idle | exited
	Mode            string `json:"mode"`            // chat | terminal
	Model           string `json:"model"`
	PermissionMode  string `json:"permissionMode"`  // plan | default | acceptEdits | bypassPermissions
	Effort          string `json:"effort"`          // low | medium | high
	TodosJSON       string `json:"todosJson"`
	CLISession      string `json:"cliSession,omitempty"`
	ContextWindow   int    `json:"contextWindow"`
	ContextTokens   int    `json:"contextTokens"`
	Role            string `json:"role"`            // lead | worker
	ParentSessionID string `json:"parentSessionId"` // parent lead session id for sub-workers
	ExitCode        *int   `json:"exitCode,omitempty"`
	LogPath         string `json:"logPath"`
	CreatedAt       int64  `json:"createdAt"`
	UpdatedAt       int64  `json:"updatedAt"`
}

// SessionPatch holds optional fields to update on an existing session.
type SessionPatch struct {
	AdapterID      *string
	Title          *string
	Mode           *string
	Model          *string
	PermissionMode *string
	Effort         *string
	TodosJSON      *string
	CLISession     *string
	ContextWindow  *int
	ContextTokens  *int
}

// Message represents a persisted Chat turn message.
type Message struct {
	ID              string `json:"id"`
	SessionID       string `json:"sessionId"`
	Role            string `json:"role"` // user | assistant
	Content         string `json:"content"`
	StepsJSON       string `json:"stepsJson"`
	ActionsJSON     string `json:"actionsJson"`
	AttachmentsJSON string `json:"attachmentsJson"`
	UsageJSON       string `json:"usageJson"`
	Model           string `json:"model"`
	DurationMs      *int64 `json:"durationMs,omitempty"`
	CreatedAt       int64  `json:"createdAt"`
}

// Store wraps pure-Go SQLite persistence for Cove.
type Store struct {
	db     *sql.DB
	dbPath string
}

// Open initializes the SQLite database in WAL mode with foreign keys enabled,
// creates the schema if missing, and reconciles stale active sessions.
func Open(dbPath string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	// SQLite handles concurrent readers best with a single writer connection pool or limited pool;
	// limiting MaxOpenConns to 1 eliminates SQLITE_BUSY write contention in a single-user local app.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	s := &Store{db: db, dbPath: dbPath}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	if err := s.ReconcileStaleSessions(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("reconcile stale sessions: %w", err)
	}
	return s, nil
}

// Relocate checkpoints the current database, copies it to newDBPath if target does not yet exist,
// and seamlessly swaps the active SQLite handle to newDBPath.
func (s *Store) Relocate(newDBPath string) error {
	if s == nil || s.db == nil {
		return errors.New("store is not open")
	}
	if strings.EqualFold(s.dbPath, newDBPath) {
		return nil
	}
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE);`)
	oldPath := s.dbPath
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("close previous sqlite: %w", err)
	}
	if _, statErr := os.Stat(newDBPath); errors.Is(statErr, os.ErrNotExist) {
		if oldPath != "" {
			if src, err := os.Open(oldPath); err == nil {
				if dst, err2 := os.OpenFile(newDBPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err2 == nil {
					_, _ = io.Copy(dst, src)
					_ = dst.Close()
				}
				_ = src.Close()
			}
		}
	}
	next, err := Open(newDBPath)
	if err != nil {
		// Try to recover old DB handle if target open failed.
		if prev, pErr := Open(oldPath); pErr == nil {
			s.db = prev.db
			s.dbPath = prev.dbPath
		}
		return err
	}
	s.db = next.db
	s.dbPath = next.dbPath
	return nil
}

// Close closes the underlying SQLite connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	const schema = `
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS repos (
  id              TEXT PRIMARY KEY,
  name            TEXT NOT NULL,
  root_path       TEXT NOT NULL UNIQUE,
  default_branch  TEXT NOT NULL DEFAULT 'main',
  color           TEXT NOT NULL DEFAULT '#2563eb',
  lead_adapter_id TEXT NOT NULL DEFAULT 'claude',
  lead_model      TEXT NOT NULL DEFAULT '',
  permission_mode TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS worktrees (
  id         TEXT PRIMARY KEY,
  repo_id    TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  name       TEXT NOT NULL,
  branch     TEXT NOT NULL,
  path       TEXT NOT NULL UNIQUE,
  is_lead    INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
  id                TEXT PRIMARY KEY,
  worktree_id       TEXT NOT NULL REFERENCES worktrees(id) ON DELETE CASCADE,
  adapter_id        TEXT NOT NULL,
  title             TEXT NOT NULL,
  pid               INTEGER,
  status            TEXT NOT NULL,
  mode              TEXT NOT NULL DEFAULT 'chat',
  model             TEXT NOT NULL DEFAULT '',
  permission_mode   TEXT NOT NULL DEFAULT 'acceptEdits',
  effort            TEXT NOT NULL DEFAULT 'medium',
  todos_json        TEXT NOT NULL DEFAULT '[]',
  cli_session       TEXT NOT NULL DEFAULT '',
  context_window    INTEGER NOT NULL DEFAULT 0,
  context_tokens    INTEGER NOT NULL DEFAULT 0,
  role              TEXT NOT NULL DEFAULT 'worker',
  parent_session_id TEXT NOT NULL DEFAULT '',
  exit_code         INTEGER,
  log_path          TEXT NOT NULL,
  created_at        INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS messages (
  id               TEXT PRIMARY KEY,
  session_id       TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  role             TEXT NOT NULL,
  content          TEXT NOT NULL,
  steps_json       TEXT NOT NULL DEFAULT '[]',
  actions_json     TEXT NOT NULL DEFAULT '[]',
  attachments_json TEXT NOT NULL DEFAULT '[]',
  usage_json       TEXT NOT NULL DEFAULT '{}',
  model            TEXT NOT NULL DEFAULT '',
  duration_ms      INTEGER,
  created_at       INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_worktrees_repo_id ON worktrees(repo_id);
CREATE INDEX IF NOT EXISTS idx_sessions_worktree_id ON sessions(worktree_id);
CREATE INDEX IF NOT EXISTS idx_messages_session_id ON messages(session_id, created_at);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}

	// Safe incremental migrations for existing v0.1/v0.2 databases.
	migrations := []struct {
		table string
		col   string
		def   string
	}{
		{"repos", "lead_adapter_id", "TEXT NOT NULL DEFAULT 'claude'"},
		{"repos", "lead_model", "TEXT NOT NULL DEFAULT ''"},
		{"repos", "permission_mode", "TEXT NOT NULL DEFAULT ''"},
		{"worktrees", "is_lead", "INTEGER NOT NULL DEFAULT 0"},
		{"sessions", "permission_mode", "TEXT NOT NULL DEFAULT 'acceptEdits'"},
		{"sessions", "effort", "TEXT NOT NULL DEFAULT 'medium'"},
		{"sessions", "todos_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"sessions", "context_window", "INTEGER NOT NULL DEFAULT 0"},
		{"sessions", "context_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"sessions", "role", "TEXT NOT NULL DEFAULT 'worker'"},
		{"sessions", "parent_session_id", "TEXT NOT NULL DEFAULT ''"},
		{"messages", "actions_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"messages", "attachments_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"messages", "usage_json", "TEXT NOT NULL DEFAULT '{}'"},
	}
	for _, m := range migrations {
		if err := s.ensureColumn(m.table, m.col, m.def); err != nil {
			return fmt.Errorf("ensure column %s.%s: %w", m.table, m.col, err)
		}
	}
	return nil
}

func (s *Store) ensureColumn(table, column, colDef string) error {
	rows, err := s.db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid       int
			name      string
			colType   string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, colDef))
	return err
}

// ReconcileStaleSessions marks any sessions left in starting/running/waiting from a prior run as exited.
func (s *Store) ReconcileStaleSessions() error {
	now := time.Now().UnixMilli()
	_, err := s.db.Exec(
		`UPDATE sessions SET status = 'exited', pid = NULL, updated_at = ? WHERE status IN ('starting', 'running', 'waiting')`,
		now,
	)
	return err
}

// NextRepoColor picks the next distinct color from RepoColorPalette based on existing repo count.
func (s *Store) NextRepoColor(ctx context.Context) (string, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM repos`).Scan(&count); err != nil {
		return RepoColorPalette[0], err
	}
	return RepoColorPalette[count%len(RepoColorPalette)], nil
}

// CreateRepo inserts a new repository.
func (s *Store) CreateRepo(ctx context.Context, repo Repo) error {
	if repo.CreatedAt == 0 {
		repo.CreatedAt = time.Now().UnixMilli()
	}
	if repo.Color == "" {
		c, err := s.NextRepoColor(ctx)
		if err == nil {
			repo.Color = c
		} else {
			repo.Color = RepoColorPalette[0]
		}
	}
	if repo.LeadAdapterID == "" {
		repo.LeadAdapterID = "claude"
	}
	if !IsValidPermissionMode(repo.PermissionMode) {
		repo.PermissionMode = "default"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO repos (id, name, root_path, default_branch, color, lead_adapter_id, lead_model, permission_mode, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		repo.ID, repo.Name, repo.RootPath, repo.DefaultBranch, repo.Color, repo.LeadAdapterID, repo.LeadModel, repo.PermissionMode, repo.CreatedAt,
	)
	return err
}

// ListRepos returns all registered repositories ordered by creation time.
func (s *Store) ListRepos(ctx context.Context) ([]Repo, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, root_path, default_branch, color, COALESCE(lead_adapter_id, 'claude'), COALESCE(lead_model, ''), COALESCE(permission_mode, ''), created_at FROM repos ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Repo{}
	for rows.Next() {
		var r Repo
		if err := rows.Scan(&r.ID, &r.Name, &r.RootPath, &r.DefaultBranch, &r.Color, &r.LeadAdapterID, &r.LeadModel, &r.PermissionMode, &r.CreatedAt); err != nil {
			return nil, err
		}
		if r.LeadAdapterID == "" {
			r.LeadAdapterID = "claude"
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRepo returns a single repository by ID.
func (s *Store) GetRepo(ctx context.Context, id string) (Repo, error) {
	var r Repo
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, root_path, default_branch, color, COALESCE(lead_adapter_id, 'claude'), COALESCE(lead_model, ''), COALESCE(permission_mode, ''), created_at FROM repos WHERE id = ?`, id,
	).Scan(&r.ID, &r.Name, &r.RootPath, &r.DefaultBranch, &r.Color, &r.LeadAdapterID, &r.LeadModel, &r.PermissionMode, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Repo{}, sql.ErrNoRows
	}
	if err == nil && r.LeadAdapterID == "" {
		r.LeadAdapterID = "claude"
	}
	return r, err
}

// UpdateRepoPermissionMode stores the default permission mode for new sessions in a project.
func (s *Store) UpdateRepoPermissionMode(ctx context.Context, id, mode string) (Repo, error) {
	if !IsValidPermissionMode(mode) {
		return Repo{}, fmt.Errorf("invalid permission mode %q", mode)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE repos SET permission_mode = ? WHERE id = ?`, mode, id)
	if err != nil {
		return Repo{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Repo{}, sql.ErrNoRows
	}
	return s.GetRepo(ctx, id)
}

// UpdateRepoLead updates the project's configured Lead Agent adapter and model.
func (s *Store) UpdateRepoLead(ctx context.Context, id, adapterID, model string) (Repo, error) {
	cur, err := s.GetRepo(ctx, id)
	if err != nil {
		return Repo{}, err
	}
	if adapterID != "" {
		cur.LeadAdapterID = adapterID
	}
	cur.LeadModel = model
	_, err = s.db.ExecContext(ctx,
		`UPDATE repos SET lead_adapter_id = ?, lead_model = ? WHERE id = ?`,
		cur.LeadAdapterID, cur.LeadModel, id,
	)
	if err != nil {
		return Repo{}, err
	}
	return cur, nil
}

// DeleteRepo removes a repository record (cascading worktrees/sessions/messages in DB).
func (s *Store) DeleteRepo(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM repos WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// CreateWorktree inserts a new worktree record.
func (s *Store) CreateWorktree(ctx context.Context, wt Worktree) error {
	if wt.CreatedAt == 0 {
		wt.CreatedAt = time.Now().UnixMilli()
	}
	isLeadInt := 0
	if wt.IsLead {
		isLeadInt = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO worktrees (id, repo_id, name, branch, path, is_lead, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		wt.ID, wt.RepoID, wt.Name, wt.Branch, wt.Path, isLeadInt, wt.CreatedAt,
	)
	return err
}

// ListWorktrees lists worktrees, optionally filtered by repoID.
func (s *Store) ListWorktrees(ctx context.Context, repoID string) ([]Worktree, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if repoID != "" {
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, repo_id, name, branch, path, COALESCE(is_lead, 0), created_at FROM worktrees WHERE repo_id = ? ORDER BY created_at ASC`, repoID)
	} else {
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, repo_id, name, branch, path, COALESCE(is_lead, 0), created_at FROM worktrees ORDER BY created_at ASC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Worktree{}
	for rows.Next() {
		var w Worktree
		var isLead int
		if err := rows.Scan(&w.ID, &w.RepoID, &w.Name, &w.Branch, &w.Path, &isLead, &w.CreatedAt); err != nil {
			return nil, err
		}
		w.IsLead = isLead != 0
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetWorktree returns a single worktree by ID.
func (s *Store) GetWorktree(ctx context.Context, id string) (Worktree, error) {
	var w Worktree
	var isLead int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, repo_id, name, branch, path, COALESCE(is_lead, 0), created_at FROM worktrees WHERE id = ?`, id,
	).Scan(&w.ID, &w.RepoID, &w.Name, &w.Branch, &w.Path, &isLead, &w.CreatedAt)
	w.IsLead = isLead != 0
	return w, err
}

// FindLeadWorktree returns the lead root worktree for a repo, if one exists.
func (s *Store) FindLeadWorktree(ctx context.Context, repoID string) (Worktree, error) {
	var w Worktree
	var isLead int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, repo_id, name, branch, path, COALESCE(is_lead, 0), created_at FROM worktrees WHERE repo_id = ? AND COALESCE(is_lead, 0) = 1 LIMIT 1`, repoID,
	).Scan(&w.ID, &w.RepoID, &w.Name, &w.Branch, &w.Path, &isLead, &w.CreatedAt)
	w.IsLead = isLead != 0
	return w, err
}

// UpdateWorktreeName updates the display name of an existing worktree.
func (s *Store) UpdateWorktreeName(ctx context.Context, id, name string) (Worktree, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE worktrees SET name = ? WHERE id = ?`, strings.TrimSpace(name), id)
	if err != nil {
		return Worktree{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return Worktree{}, sql.ErrNoRows
	}
	return s.GetWorktree(ctx, id)
}

// DeleteWorktree deletes a worktree record from SQLite.
func (s *Store) DeleteWorktree(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM worktrees WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// IsValidPermissionMode checks whether a permission mode string is supported.
func IsValidPermissionMode(mode string) bool {
	switch mode {
	case "plan", "default", "acceptEdits", "bypassPermissions":
		return true
	default:
		return false
	}
}

// IsValidEffort checks whether an effort level string is supported.
func IsValidEffort(effort string) bool {
	switch effort {
	case "low", "medium", "high":
		return true
	default:
		return false
	}
}

// CreateSession inserts a session record.
func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	now := time.Now().UnixMilli()
	if sess.CreatedAt == 0 {
		sess.CreatedAt = now
	}
	if sess.UpdatedAt == 0 {
		sess.UpdatedAt = now
	}
	if sess.Mode == "" {
		sess.Mode = "chat"
	}
	if !IsValidPermissionMode(sess.PermissionMode) {
		sess.PermissionMode = "acceptEdits"
	}
	if !IsValidEffort(sess.Effort) {
		sess.Effort = "medium"
	}
	if sess.TodosJSON == "" {
		sess.TodosJSON = "[]"
	}
	if sess.Role != "lead" {
		sess.Role = "worker"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, worktree_id, adapter_id, title, pid, status, mode, model, permission_mode, effort, todos_json, cli_session, context_window, context_tokens, role, parent_session_id, exit_code, log_path, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.WorktreeID, sess.AdapterID, sess.Title, sess.PID, sess.Status, sess.Mode,
		sess.Model, sess.PermissionMode, sess.Effort, sess.TodosJSON, sess.CLISession,
		sess.ContextWindow, sess.ContextTokens, sess.Role, sess.ParentSessionID,
		sess.ExitCode, sess.LogPath, sess.CreatedAt, sess.UpdatedAt,
	)
	return err
}

const sessionSelectCols = `id, worktree_id, adapter_id, title, pid, status, COALESCE(mode, 'chat'), COALESCE(model, ''), COALESCE(permission_mode, 'acceptEdits'), COALESCE(effort, 'medium'), COALESCE(todos_json, '[]'), COALESCE(cli_session, ''), COALESCE(context_window, 0), COALESCE(context_tokens, 0), COALESCE(role, 'worker'), COALESCE(parent_session_id, ''), exit_code, COALESCE(log_path, ''), created_at, updated_at`

func scanSession(scanner interface{ Scan(dest ...any) error }) (Session, error) {
	var sess Session
	var pid sql.NullInt64
	var exitCode sql.NullInt64
	if err := scanner.Scan(
		&sess.ID, &sess.WorktreeID, &sess.AdapterID, &sess.Title, &pid, &sess.Status,
		&sess.Mode, &sess.Model, &sess.PermissionMode, &sess.Effort, &sess.TodosJSON,
		&sess.CLISession, &sess.ContextWindow, &sess.ContextTokens, &sess.Role, &sess.ParentSessionID,
		&exitCode, &sess.LogPath, &sess.CreatedAt, &sess.UpdatedAt,
	); err != nil {
		return Session{}, err
	}
	if pid.Valid {
		v := int(pid.Int64)
		sess.PID = &v
	}
	if exitCode.Valid {
		v := int(exitCode.Int64)
		sess.ExitCode = &v
	}
	if !IsValidPermissionMode(sess.PermissionMode) {
		sess.PermissionMode = "acceptEdits"
	}
	if !IsValidEffort(sess.Effort) {
		sess.Effort = "medium"
	}
	if sess.TodosJSON == "" {
		sess.TodosJSON = "[]"
	}
	if sess.Role != "lead" {
		sess.Role = "worker"
	}
	return sess, nil
}

// ListSessions returns sessions, optionally filtered by worktreeID.
func (s *Store) ListSessions(ctx context.Context, worktreeID string) ([]Session, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if worktreeID != "" {
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+sessionSelectCols+` FROM sessions WHERE worktree_id = ? ORDER BY created_at ASC`, worktreeID)
	} else {
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+sessionSelectCols+` FROM sessions ORDER BY created_at ASC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Session{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// GetSession returns a single session by ID.
func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	return scanSession(s.db.QueryRowContext(ctx,
		`SELECT `+sessionSelectCols+` FROM sessions WHERE id = ?`, id,
	))
}

// FindLeadSession returns the lead session bound to a lead worktree, if one exists.
func (s *Store) FindLeadSession(ctx context.Context, worktreeID string) (Session, error) {
	return scanSession(s.db.QueryRowContext(ctx,
		`SELECT `+sessionSelectCols+` FROM sessions WHERE worktree_id = ? AND COALESCE(role, 'worker') = 'lead' ORDER BY created_at ASC LIMIT 1`, worktreeID,
	))
}

// ListWorkerSessions lists sub-worker sessions filtered by repoID and/or parentSessionID.
func (s *Store) ListWorkerSessions(ctx context.Context, repoID, parentSessionID string) ([]Session, error) {
	var (
		rows *sql.Rows
		err  error
	)
	const joinedCols = `s.id, s.worktree_id, s.adapter_id, s.title, s.pid, s.status, COALESCE(s.mode, 'chat'), COALESCE(s.model, ''), COALESCE(s.permission_mode, 'acceptEdits'), COALESCE(s.effort, 'medium'), COALESCE(s.todos_json, '[]'), COALESCE(s.cli_session, ''), COALESCE(s.context_window, 0), COALESCE(s.context_tokens, 0), COALESCE(s.role, 'worker'), COALESCE(s.parent_session_id, ''), s.exit_code, COALESCE(s.log_path, ''), s.created_at, s.updated_at`
	switch {
	case parentSessionID != "" && repoID != "":
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+joinedCols+` FROM sessions s JOIN worktrees w ON s.worktree_id = w.id
			 WHERE w.repo_id = ? AND COALESCE(s.parent_session_id, '') = ? ORDER BY s.created_at DESC`, repoID, parentSessionID)
	case parentSessionID != "":
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+sessionSelectCols+` FROM sessions WHERE COALESCE(parent_session_id, '') = ? ORDER BY created_at DESC`, parentSessionID)
	case repoID != "":
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+joinedCols+` FROM sessions s JOIN worktrees w ON s.worktree_id = w.id
			 WHERE w.repo_id = ? AND COALESCE(s.role, 'worker') = 'worker' AND COALESCE(s.parent_session_id, '') != '' ORDER BY s.created_at DESC`, repoID)
	default:
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+sessionSelectCols+` FROM sessions WHERE COALESCE(role, 'worker') = 'worker' AND COALESCE(parent_session_id, '') != '' ORDER BY created_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Session{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// UpdateSessionStatus updates a session's status, pid, and optional exit code.
func (s *Store) UpdateSessionStatus(ctx context.Context, id, status string, pid *int, exitCode *int) error {
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET status = ?, pid = ?, exit_code = COALESCE(?, exit_code), updated_at = ? WHERE id = ?`,
		status, pid, exitCode, now, id,
	)
	return err
}

// UpdateSession applies a partial metadata patch to an existing session.
func (s *Store) UpdateSession(ctx context.Context, id string, patch SessionPatch) (Session, error) {
	cur, err := s.GetSession(ctx, id)
	if err != nil {
		return Session{}, err
	}
	if patch.AdapterID != nil && *patch.AdapterID != "" {
		cur.AdapterID = *patch.AdapterID
	}
	if patch.Title != nil && *patch.Title != "" {
		cur.Title = *patch.Title
	}
	if patch.Mode != nil && (*patch.Mode == "chat" || *patch.Mode == "terminal") {
		cur.Mode = *patch.Mode
	}
	if patch.Model != nil {
		cur.Model = *patch.Model
	}
	if patch.PermissionMode != nil && IsValidPermissionMode(*patch.PermissionMode) {
		cur.PermissionMode = *patch.PermissionMode
	}
	if patch.Effort != nil && IsValidEffort(*patch.Effort) {
		cur.Effort = *patch.Effort
	}
	if patch.TodosJSON != nil {
		if *patch.TodosJSON == "" {
			cur.TodosJSON = "[]"
		} else {
			cur.TodosJSON = *patch.TodosJSON
		}
	}
	if patch.CLISession != nil {
		cur.CLISession = *patch.CLISession
	}
	if patch.ContextWindow != nil && *patch.ContextWindow >= 0 {
		cur.ContextWindow = *patch.ContextWindow
	}
	if patch.ContextTokens != nil && *patch.ContextTokens >= 0 {
		cur.ContextTokens = *patch.ContextTokens
	}
	cur.UpdatedAt = time.Now().UnixMilli()

	_, err = s.db.ExecContext(ctx,
		`UPDATE sessions SET adapter_id = ?, title = ?, mode = ?, model = ?, permission_mode = ?, effort = ?, todos_json = ?, cli_session = ?, context_window = ?, context_tokens = ?, updated_at = ? WHERE id = ?`,
		cur.AdapterID, cur.Title, cur.Mode, cur.Model, cur.PermissionMode, cur.Effort, cur.TodosJSON, cur.CLISession, cur.ContextWindow, cur.ContextTokens, cur.UpdatedAt, id,
	)
	if err != nil {
		return Session{}, err
	}
	return cur, nil
}

// UpdateSessionContextTokens persists updated context token count on a session.
func (s *Store) UpdateSessionContextTokens(ctx context.Context, id string, contextTokens int) error {
	if contextTokens < 0 {
		contextTokens = 0
	}
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET context_tokens = ?, updated_at = ? WHERE id = ?`,
		contextTokens, now, id,
	)
	return err
}

// UpdateSessionFields updates mutable session metadata (title, mode, model, cli_session).
func (s *Store) UpdateSessionFields(ctx context.Context, id string, title, mode, model, cliSession *string) (Session, error) {
	return s.UpdateSession(ctx, id, SessionPatch{
		Title:      title,
		Mode:       mode,
		Model:      model,
		CLISession: cliSession,
	})
}

// UpdateSessionTodos updates a session's persisted todos_json checklist.
func (s *Store) UpdateSessionTodos(ctx context.Context, id, todosJSON string) error {
	if todosJSON == "" {
		todosJSON = "[]"
	}
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET todos_json = ?, updated_at = ? WHERE id = ?`,
		todosJSON, now, id,
	)
	return err
}

// DeleteSession deletes a session record and its cascaded messages.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// CreateMessage inserts a chat message.
func (s *Store) CreateMessage(ctx context.Context, msg Message) error {
	if msg.CreatedAt == 0 {
		msg.CreatedAt = time.Now().UnixMilli()
	}
	if msg.StepsJSON == "" {
		msg.StepsJSON = "[]"
	}
	if msg.ActionsJSON == "" {
		msg.ActionsJSON = "[]"
	}
	if msg.AttachmentsJSON == "" {
		msg.AttachmentsJSON = "[]"
	}
	if msg.UsageJSON == "" {
		msg.UsageJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO messages (id, session_id, role, content, steps_json, actions_json, attachments_json, usage_json, model, duration_ms, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		msg.ID, msg.SessionID, msg.Role, msg.Content, msg.StepsJSON, msg.ActionsJSON, msg.AttachmentsJSON, msg.UsageJSON, msg.Model, msg.DurationMs, msg.CreatedAt,
	)
	return err
}

// UpdateMessage updates an assistant message's content, steps_json, model, and duration_ms.
func (s *Store) UpdateMessage(ctx context.Context, id, content, stepsJSON, model string, durationMs *int64) error {
	if stepsJSON == "" {
		stepsJSON = "[]"
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE messages SET content = ?, steps_json = ?, model = ?, duration_ms = ? WHERE id = ?`,
		content, stepsJSON, model, durationMs, id,
	)
	return err
}

// UpdateMessageFull updates an assistant message including structured actions and token usage.
func (s *Store) UpdateMessageFull(ctx context.Context, id, content, stepsJSON, actionsJSON, usageJSON, model string, durationMs *int64) error {
	if stepsJSON == "" {
		stepsJSON = "[]"
	}
	if actionsJSON == "" {
		actionsJSON = "[]"
	}
	if usageJSON == "" {
		usageJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE messages SET content = ?, steps_json = ?, actions_json = ?, usage_json = ?, model = ?, duration_ms = ? WHERE id = ?`,
		content, stepsJSON, actionsJSON, usageJSON, model, durationMs, id,
	)
	return err
}

// ListMessages returns all messages for a session ordered chronologically.
func (s *Store) ListMessages(ctx context.Context, sessionID string) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, role, content, COALESCE(steps_json, '[]'), COALESCE(actions_json, '[]'), COALESCE(attachments_json, '[]'), COALESCE(usage_json, '{}'), COALESCE(model, ''), duration_ms, created_at
		 FROM messages WHERE session_id = ? ORDER BY created_at ASC, rowid ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Message{}
	for rows.Next() {
		var m Message
		var dur sql.NullInt64
		if err := rows.Scan(
			&m.ID, &m.SessionID, &m.Role, &m.Content,
			&m.StepsJSON, &m.ActionsJSON, &m.AttachmentsJSON, &m.UsageJSON,
			&m.Model, &dur, &m.CreatedAt,
		); err != nil {
			return nil, err
		}
		if dur.Valid {
			v := dur.Int64
			m.DurationMs = &v
		}
		if m.StepsJSON == "" {
			m.StepsJSON = "[]"
		}
		if m.ActionsJSON == "" {
			m.ActionsJSON = "[]"
		}
		if m.AttachmentsJSON == "" {
			m.AttachmentsJSON = "[]"
		}
		if m.UsageJSON == "" {
			m.UsageJSON = "{}"
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// RecallFromMessage deletes the specified user message (or the latest user message if messageID is empty)
// along with all subsequent messages in the same session, returning the recalled message and the remaining list.
func (s *Store) RecallFromMessage(ctx context.Context, sessionID, messageID string) (recalled Message, remaining []Message, deletedCount int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	type rowMeta struct {
		msg   Message
		rowID int64
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT rowid, id, session_id, role, content, COALESCE(steps_json, '[]'), COALESCE(actions_json, '[]'), COALESCE(attachments_json, '[]'), COALESCE(usage_json, '{}'), COALESCE(model, ''), duration_ms, created_at
		 FROM messages WHERE session_id = ? ORDER BY created_at ASC, rowid ASC`, sessionID)
	if err != nil {
		return Message{}, nil, 0, err
	}
	var all []rowMeta
	for rows.Next() {
		var rm rowMeta
		var dur sql.NullInt64
		if scanErr := rows.Scan(
			&rm.rowID, &rm.msg.ID, &rm.msg.SessionID, &rm.msg.Role, &rm.msg.Content,
			&rm.msg.StepsJSON, &rm.msg.ActionsJSON, &rm.msg.AttachmentsJSON, &rm.msg.UsageJSON,
			&rm.msg.Model, &dur, &rm.msg.CreatedAt,
		); scanErr != nil {
			rows.Close()
			return Message{}, nil, 0, scanErr
		}
		if dur.Valid {
			v := dur.Int64
			rm.msg.DurationMs = &v
		}
		all = append(all, rm)
	}
	if err := rows.Close(); err != nil {
		return Message{}, nil, 0, err
	}

	targetIdx := -1
	cleanMsgID := strings.TrimSpace(messageID)
	if cleanMsgID == "" {
		for i := len(all) - 1; i >= 0; i-- {
			if all[i].msg.Role == "user" {
				targetIdx = i
				break
			}
		}
	} else {
		for i := range all {
			if all[i].msg.ID == cleanMsgID {
				targetIdx = i
				break
			}
		}
	}
	if targetIdx < 0 {
		return Message{}, nil, 0, sql.ErrNoRows
	}

	recalled = all[targetIdx].msg
	toDelete := all[targetIdx:]
	for _, rm := range toDelete {
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE session_id = ? AND id = ?`, sessionID, rm.msg.ID); err != nil {
			return Message{}, nil, 0, err
		}
	}

	remaining = make([]Message, 0, targetIdx)
	for i := 0; i < targetIdx; i++ {
		remaining = append(remaining, all[i].msg)
	}

	if err := tx.Commit(); err != nil {
		return Message{}, nil, 0, err
	}
	return recalled, remaining, len(toDelete), nil
}
