package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"forktail/internal/adapter"
	"forktail/internal/chat"
	"forktail/internal/config"
	"forktail/internal/git"
	"forktail/internal/pty"
	"forktail/internal/skills"
	"forktail/internal/store"
)

// Server wires together REST endpoints, WebSockets, and embedded UI assets.
type Server struct {
	version      string
	authToken    string
	cfgMgr       *config.Manager
	store        *store.Store
	gitMgr       *git.Manager
	ptyMgr       *pty.Manager
	chatRun      *chat.Runner
	events       *EventHub
	notifs       *notificationStore
	uiHandler    http.Handler
	shutdownFunc func()
	mux          *http.ServeMux
}

// Options configures a new API Server.
type Options struct {
	Version      string
	AuthToken    string
	Config       *config.Manager
	Store        *store.Store
	Git          *git.Manager
	PTY          *pty.Manager
	Chat         *chat.Runner
	Events       *EventHub
	UIHandler    http.Handler
	ShutdownFunc func()
}

// NewServer constructs an HTTP handler serving all Cove APIs, WebSockets, and UI.
func NewServer(opts Options) *Server {
	s := &Server{
		version:      opts.Version,
		authToken:    opts.AuthToken,
		cfgMgr:       opts.Config,
		store:        opts.Store,
		gitMgr:       opts.Git,
		ptyMgr:       opts.PTY,
		chatRun:      opts.Chat,
		events:       opts.Events,
		notifs:       newNotificationStore(),
		uiHandler:    opts.UIHandler,
		shutdownFunc: opts.ShutdownFunc,
		mux:          http.NewServeMux(),
	}
	if s.cfgMgr != nil {
		_ = skills.EnsureMaterialized(s.cfgMgr.SkillsDir())
	}
	if s.events != nil {
		s.events.SetObserver(s.recordNotificationPayload)
	}
	if s.chatRun != nil {
		if s.cfgMgr != nil {
			s.chatRun.SetConfigProvider(s.cfgMgr.Get)
			s.chatRun.SetDataDir(s.cfgMgr.DataDir())
		}
		if s.gitMgr != nil {
			s.chatRun.SetDiffStatsProvider(func(ctx context.Context, wtPath string) (int, int, int, []string) {
				changes, err := s.gitMgr.ListChanges(ctx, wtPath)
				if err != nil {
					return 0, 0, 0, nil
				}
				add, del := 0, 0
				paths := make([]string, 0, len(changes))
				for _, ch := range changes {
					add += ch.Additions
					del += ch.Deletions
					paths = append(paths, ch.Path)
				}
				return len(changes), add, del, paths
			})
		}
	}
	s.registerRoutes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	// Public / auth bootstrap endpoints
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("POST /api/auth/session", s.handleAuthSession)

	// Config, System & Avatars
	s.mux.HandleFunc("GET /api/config", s.requireAuth(s.handleGetConfig))
	s.mux.HandleFunc("PUT /api/config", s.requireAuth(s.handlePutConfig))
	s.mux.HandleFunc("POST /api/system/data-dir", s.requireAuth(s.handleSetDataDir))
	s.mux.HandleFunc("POST /api/system/shutdown", s.requireAuth(s.handleSystemShutdown))
	s.mux.HandleFunc("POST /api/avatars/{role}", s.requireAuth(s.handleUploadAvatar))
	s.mux.HandleFunc("GET /api/avatars/{filename}", s.requireAuth(s.handleServeAvatar))

	// Skills & Prompt Templates
	s.mux.HandleFunc("GET /api/skills", s.requireAuth(s.handleListSkills))
	s.mux.HandleFunc("POST /api/skills", s.requireAuth(s.handleCreateSkill))
	s.mux.HandleFunc("PUT /api/skills/{id}", s.requireAuth(s.handleUpdateSkill))
	s.mux.HandleFunc("DELETE /api/skills/{id}", s.requireAuth(s.handleDeleteSkill))

	// Repos
	s.mux.HandleFunc("GET /api/repos", s.requireAuth(s.handleListRepos))
	s.mux.HandleFunc("POST /api/repos", s.requireAuth(s.handleCreateRepo))
	s.mux.HandleFunc("PATCH /api/repos/{id}", s.requireAuth(s.handlePatchRepo))
	s.mux.HandleFunc("DELETE /api/repos/{id}", s.requireAuth(s.handleDeleteRepo))
	s.mux.HandleFunc("GET /api/repos/{id}/branches", s.requireAuth(s.handleListBranches))
	s.mux.HandleFunc("GET /api/repos/{id}/files", s.requireAuth(s.handleRepoFiles))
	s.mux.HandleFunc("GET /api/repos/{id}/file", s.requireAuth(s.handleRepoFile))
	s.mux.HandleFunc("POST /api/repos/{id}/lead", s.requireAuth(s.handleEnsureRepoLead))
	s.mux.HandleFunc("GET /api/repos/{id}/lead/memory", s.requireAuth(s.handleGetLeadMemory))
	s.mux.HandleFunc("PUT /api/repos/{id}/lead/memory", s.requireAuth(s.handlePutLeadMemory))
	s.mux.HandleFunc("GET /api/repos/{id}/workspaces", s.requireAuth(s.handleRepoWorkspaceSummary))
	s.mux.HandleFunc("POST /api/repos/{id}/cleanup", s.requireAuth(s.handleCleanupRepoWorkspaces))

	// Local filesystem browsing & native folder picker
	s.mux.HandleFunc("GET /api/fs/list", s.requireAuth(s.handleListFS))
	s.mux.HandleFunc("POST /api/fs/pick-folder", s.requireAuth(s.handlePickFolder))

	// External editors (open registered repo/worktree directories)
	s.mux.HandleFunc("GET /api/editors", s.requireAuth(s.handleListEditors))
	s.mux.HandleFunc("POST /api/editors/open", s.requireAuth(s.handleOpenEditor))

	// Worktrees
	s.mux.HandleFunc("GET /api/worktrees", s.requireAuth(s.handleListWorktrees))
	s.mux.HandleFunc("POST /api/worktrees", s.requireAuth(s.handleCreateWorktree))
	s.mux.HandleFunc("DELETE /api/worktrees/{id}", s.requireAuth(s.handleDeleteWorktree))
	s.mux.HandleFunc("GET /api/worktrees/{id}/diff", s.requireAuth(s.handleWorktreeDiff))
	s.mux.HandleFunc("POST /api/worktrees/{id}/restore", s.requireAuth(s.handleRestoreWorktreeFile))
	s.mux.HandleFunc("GET /api/worktrees/{id}/merge-status", s.requireAuth(s.handleWorktreeMergeStatus))
	s.mux.HandleFunc("POST /api/worktrees/{id}/merge", s.requireAuth(s.handleMergeWorktree))
	s.mux.HandleFunc("GET /api/worktrees/{id}/files", s.requireAuth(s.handleWorktreeFiles))
	s.mux.HandleFunc("GET /api/worktrees/{id}/file", s.requireAuth(s.handleWorktreeFile))

	// Orchestration (Lead -> Sub-Workers)
	s.mux.HandleFunc("POST /api/orchestration/workers", s.requireAuth(s.handleCreateWorker))
	s.mux.HandleFunc("GET /api/orchestration/workers", s.requireAuth(s.handleListWorkers))
	s.mux.HandleFunc("GET /api/orchestration/workers/{sessionId}", s.requireAuth(s.handleGetWorker))
	s.mux.HandleFunc("POST /api/orchestration/workers/{sessionId}/send", s.requireAuth(s.handleSendWorker))

	// Adapters
	s.mux.HandleFunc("GET /api/adapters", s.requireAuth(s.handleGetAdapters))
	s.mux.HandleFunc("PUT /api/adapters", s.requireAuth(s.handlePutAdapters))
	s.mux.HandleFunc("POST /api/adapters", s.requireAuth(s.handleCreateAdapter))
	s.mux.HandleFunc("PUT /api/adapters/{id}", s.requireAuth(s.handlePutAdapterByID))
	s.mux.HandleFunc("DELETE /api/adapters/{id}", s.requireAuth(s.handleDeleteAdapter))
	s.mux.HandleFunc("GET /api/adapters/{id}/models", s.requireAuth(s.handleGetAdapterModels))
	s.mux.HandleFunc("POST /api/adapters/{id}/models/refresh", s.requireAuth(s.handleRefreshAdapterModels))

	// Sessions & Chat messages & Attachments
	s.mux.HandleFunc("GET /api/sessions", s.requireAuth(s.handleListSessions))
	s.mux.HandleFunc("POST /api/sessions", s.requireAuth(s.handleCreateSession))
	s.mux.HandleFunc("PATCH /api/sessions/{id}", s.requireAuth(s.handlePatchSession))
	s.mux.HandleFunc("DELETE /api/sessions/{id}", s.requireAuth(s.handleDeleteSession))
	s.mux.HandleFunc("POST /api/sessions/{id}/stop", s.requireAuth(s.handleStopSession))
	s.mux.HandleFunc("POST /api/sessions/{id}/recall", s.requireAuth(s.handleRecallMessage))
	s.mux.HandleFunc("POST /api/sessions/{id}/compact", s.requireAuth(s.handleCompactSession))
	s.mux.HandleFunc("POST /api/sessions/{id}/summarize-title", s.requireAuth(s.handleSummarizeSessionTitle))
	s.mux.HandleFunc("GET /api/sessions/{id}/messages", s.requireAuth(s.handleListMessages))
	s.mux.HandleFunc("POST /api/sessions/{id}/messages", s.requireAuth(s.handlePostMessage))
	s.mux.HandleFunc("POST /api/sessions/{id}/attachments", s.requireAuth(s.handleUploadAttachment))
	s.mux.HandleFunc("GET /api/attachments/{sessionId}/{filename}", s.requireAuth(s.handleServeAttachment))

	// Notifications (AI confirmations / approvals / worker completions)
	s.mux.HandleFunc("GET /api/notifications", s.requireAuth(s.handleListNotifications))
	s.mux.HandleFunc("POST /api/notifications/{id}/read", s.requireAuth(s.handleReadNotification))
	s.mux.HandleFunc("POST /api/notifications/read-all", s.requireAuth(s.handleReadAllNotifications))

	// WebSockets
	s.mux.HandleFunc("GET /ws/sessions/{id}", s.handleSessionWS)
	s.mux.HandleFunc("GET /ws/events", s.handleEventsWS)

	// Embedded offline frontend
	if s.uiHandler != nil {
		s.mux.Handle("/", s.uiHandler)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	gitInfo := s.gitMgr.Check(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"version":       s.version,
		"dataDir":       s.cfgMgr.DataDir(),
		"workspacesDir": s.cfgMgr.WorkspacesDir(),
		"git":           gitInfo,
		"authenticated": s.isAuthenticated(r),
	})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"config":        s.cfgMgr.Get(),
		"dataDir":       s.cfgMgr.DataDir(),
		"configPath":    s.cfgMgr.ConfigPath(),
		"workspacesDir": s.cfgMgr.WorkspacesDir(),
	})
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	body := s.cfgMgr.Get()
	body.Adapters = nil
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.cfgMgr.Update(body)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Publish("config.updated", updated)
	writeJSON(w, http.StatusOK, map[string]any{
		"config":        updated,
		"dataDir":       s.cfgMgr.DataDir(),
		"configPath":    s.cfgMgr.ConfigPath(),
		"workspacesDir": s.cfgMgr.WorkspacesDir(),
	})
}

func (s *Server) handleListRepos(w http.ResponseWriter, r *http.Request) {
	repos, err := s.store.ListRepos(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if repos == nil {
		repos = []store.Repo{}
	}
	for i := range repos {
		repos[i].IsGit = git.HasGitDir(repos[i].RootPath)
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

func (s *Server) handleCreateRepo(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RootPath string `json:"rootPath"`
		Name     string `json:"name"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	info, err := s.gitMgr.InspectProjectDir(r.Context(), body.RootPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = info.Name
	}
	color, _ := s.store.NextRepoColor(r.Context())
	repo := store.Repo{
		ID:             "repo_" + uuid.NewString()[:10],
		Name:           name,
		RootPath:       info.RootPath,
		DefaultBranch:  info.DefaultBranch,
		IsGit:          info.IsGit,
		Color:          color,
		PermissionMode: s.cfgMgr.Get().DefaultPermissionMode,
		CreatedAt:      time.Now().UnixMilli(),
	}
	if err := s.store.CreateRepo(r.Context(), repo); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "该项目目录已存在")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Publish("repo.created", repo)
	writeJSON(w, http.StatusCreated, map[string]any{"repo": repo})
}

func (s *Server) handleDeleteRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// Stop active sessions in all worktrees belonging to this repo first.
	wts, _ := s.store.ListWorktrees(r.Context(), id)
	for _, wt := range wts {
		s.stopWorktreeSessions(r.Context(), wt.ID)
	}
	if err := s.store.DeleteRepo(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Publish("repo.deleted", map[string]any{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListBranches(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !git.HasGitDir(repo.RootPath) {
		writeJSON(w, http.StatusOK, map[string]any{"branches": []string{}, "defaultBranch": "", "isGit": false})
		return
	}
	branches, err := s.gitMgr.ListBranches(r.Context(), repo.RootPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if branches == nil {
		branches = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"branches": branches, "defaultBranch": repo.DefaultBranch, "isGit": true})
}

func (s *Server) handleListWorktrees(w http.ResponseWriter, r *http.Request) {
	repoID := strings.TrimSpace(r.URL.Query().Get("repoId"))
	wts, err := s.store.ListWorktrees(r.Context(), repoID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if wts == nil {
		wts = []store.Worktree{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"worktrees": wts})
}

func (s *Server) handleCreateWorktree(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RepoID     string `json:"repoId"`
		Name       string `json:"name"`
		Branch     string `json:"branch"`
		BaseBranch string `json:"baseBranch"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	repo, err := s.store.GetRepo(r.Context(), body.RepoID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if !git.HasGitDir(repo.RootPath) {
		writeError(w, http.StatusBadRequest, "当前目录不是 Git 仓库，不支持创建隔离 Worktree；请使用「当前目录」模式，或在项目目录中运行 git init")
		return
	}

	name := strings.TrimSpace(body.Name)
	slug := git.SanitizeBranchSlug(name)
	if slug == "" {
		slug = "wt-" + uuid.NewString()[:6]
		if name == "" {
			name = slug
		}
	}

	branch := strings.TrimSpace(body.Branch)
	if branch == "" {
		branch = "forktail/" + slug
	}
	baseBranch := strings.TrimSpace(body.BaseBranch)
	if baseBranch == "" {
		baseBranch = repo.DefaultBranch
	}

	repoSlug := git.SanitizeBranchSlug(repo.Name)
	if repoSlug == "" {
		repoSlug = repo.ID
	}
	targetPath := filepath.Join(s.cfgMgr.WorkspacesDir(), repoSlug, slug)
	if _, statErr := os.Stat(targetPath); statErr == nil {
		targetPath = filepath.Join(s.cfgMgr.WorkspacesDir(), repoSlug, slug+"-"+uuid.NewString()[:4])
	}

	if err := s.gitMgr.CreateWorktree(r.Context(), repo.RootPath, targetPath, branch, baseBranch); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	wt := store.Worktree{
		ID:        "wt_" + uuid.NewString()[:10],
		RepoID:    repo.ID,
		Name:      name,
		Branch:    branch,
		Path:      targetPath,
		CreatedAt: time.Now().UnixMilli(),
	}
	if err := s.store.CreateWorktree(r.Context(), wt); err != nil {
		_ = s.gitMgr.RemoveWorktree(r.Context(), repo.RootPath, targetPath, true)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.events.Publish("worktree.created", wt)
	writeJSON(w, http.StatusCreated, map[string]any{"worktree": wt})
}

func (s *Server) handleDeleteWorktree(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"

	wt, err := s.store.GetWorktree(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "worktree not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if wt.IsLead {
		writeError(w, http.StatusBadRequest, "cannot delete project lead root workspace")
		return
	}

	// Stop all active PTY & Chat sessions inside this worktree so no open file handles lock Windows dirs.
	s.stopWorktreeSessions(r.Context(), wt.ID)

	repo, repoErr := s.store.GetRepo(r.Context(), wt.RepoID)
	if repoErr == nil {
		if err := s.gitMgr.RemoveWorktree(r.Context(), repo.RootPath, wt.Path, force); err != nil {
			// Retry once with force if not forced and user didn't explicitly forbid? Return clear error if dirty.
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if err := s.store.DeleteWorktree(r.Context(), wt.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.events.Publish("worktree.deleted", map[string]any{"id": wt.ID, "repoId": wt.RepoID})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleWorktreeDiff(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wt, err := s.store.GetWorktree(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "worktree not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
	if scope != "branch" {
		scope = "working"
	}
	baseBranch := "main"
	if repo, rErr := s.store.GetRepo(r.Context(), wt.RepoID); rErr == nil && strings.TrimSpace(repo.DefaultBranch) != "" {
		baseBranch = repo.DefaultBranch
	}

	file := strings.TrimSpace(r.URL.Query().Get("file"))
	if file != "" {
		var (
			diffRes git.DiffResult
			diffErr error
		)
		if scope == "branch" {
			diffRes, diffErr = s.gitMgr.BranchFileDiff(r.Context(), wt.Path, baseBranch, file)
		} else {
			diffRes, diffErr = s.gitMgr.FileDiff(r.Context(), wt.Path, file)
		}
		if diffErr != nil {
			writeError(w, http.StatusBadRequest, diffErr.Error())
			return
		}
		writeJSON(w, http.StatusOK, diffRes)
		return
	}

	if !git.HasGitDir(wt.Path) {
		writeJSON(w, http.StatusOK, map[string]any{
			"worktreeId": wt.ID,
			"scope":      scope,
			"baseBranch": "",
			"files":      []git.FileChange{},
		})
		return
	}

	var (
		files   []git.FileChange
		listErr error
	)
	if scope == "branch" {
		files, listErr = s.gitMgr.ListBranchChanges(r.Context(), wt.Path, baseBranch)
	} else {
		files, listErr = s.gitMgr.ListChanges(r.Context(), wt.Path)
	}
	if listErr != nil {
		writeError(w, http.StatusBadRequest, listErr.Error())
		return
	}
	if files == nil {
		files = []git.FileChange{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"worktreeId": wt.ID,
		"scope":      scope,
		"baseBranch": baseBranch,
		"files":      files,
	})
}

func (s *Server) handleRestoreWorktreeFile(w http.ResponseWriter, r *http.Request) {
	wt, err := s.store.GetWorktree(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "worktree not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !git.HasGitDir(wt.Path) {
		writeError(w, http.StatusBadRequest, "this workspace is not a Git worktree")
		return
	}
	var body struct {
		File string `json:"file"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sessions, err := s.store.ListSessions(r.Context(), wt.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, sess := range sessions {
		if sess.Status == "running" || sess.Status == "starting" {
			writeError(w, http.StatusConflict, "请在此 Worktree 的会话结束后再还原文件")
			return
		}
	}
	if err := s.gitMgr.RestoreFile(r.Context(), wt.Path, body.File); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"restored": true, "file": filepath.ToSlash(strings.TrimSpace(body.File))})
}

func (s *Server) assessWorktreeMerge(ctx context.Context, wt store.Worktree) git.MergeReadiness {
	if wt.IsLead {
		return git.MergeReadiness{Reason: "主项目目录不是可合并的子 Worktree"}
	}
	repo, err := s.store.GetRepo(ctx, wt.RepoID)
	if err != nil {
		return git.MergeReadiness{Reason: "找不到所属项目"}
	}
	if !git.HasGitDir(repo.RootPath) || !git.HasGitDir(wt.Path) {
		return git.MergeReadiness{Reason: "项目目录或 Worktree 不是有效的 Git 工作区"}
	}
	leadWt, leadErr := s.store.FindLeadWorktree(ctx, repo.ID)
	if leadErr != nil && !errors.Is(leadErr, sql.ErrNoRows) {
		return git.MergeReadiness{Reason: "无法确认项目主工作区中的 Agent 状态"}
	}
	if leadErr == nil && filepath.Clean(leadWt.Path) == filepath.Clean(repo.RootPath) {
		sessions, err := s.store.ListSessions(ctx, leadWt.ID)
		if err != nil {
			return git.MergeReadiness{Reason: "无法确认项目主工作区中的 Agent 状态"}
		}
		for _, sess := range sessions {
			if sess.Status == "starting" || sess.Status == "running" || sess.Status == "waiting" {
				return git.MergeReadiness{Reason: "项目主工作区仍有运行中或等待确认的 Agent"}
			}
		}
	}
	readiness := s.gitMgr.AssessMerge(ctx, repo.RootPath, wt.Path)
	if !readiness.CanMerge {
		return readiness
	}
	sessions, err := s.store.ListSessions(ctx, wt.ID)
	if err != nil {
		readiness.CanMerge = false
		readiness.Reason = "无法确认该 Worktree 中的 Agent 是否仍在运行"
		return readiness
	}
	for _, sess := range sessions {
		if sess.Status == "starting" || sess.Status == "running" || sess.Status == "waiting" {
			readiness.CanMerge = false
			readiness.Reason = "该 Worktree 仍有运行中或等待确认的 Agent"
			return readiness
		}
	}
	return readiness
}

func (s *Server) handleWorktreeMergeStatus(w http.ResponseWriter, r *http.Request) {
	wt, err := s.store.GetWorktree(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "worktree not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.assessWorktreeMerge(r.Context(), wt))
}

func (s *Server) handleMergeWorktree(w http.ResponseWriter, r *http.Request) {
	wt, err := s.store.GetWorktree(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "worktree not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	readiness := s.assessWorktreeMerge(r.Context(), wt)
	if !readiness.CanMerge {
		writeJSON(w, http.StatusConflict, map[string]any{"error": readiness.Reason, "merge": readiness})
		return
	}
	repo, err := s.store.GetRepo(r.Context(), wt.RepoID)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	merged, err := s.gitMgr.MergeFastForward(r.Context(), repo.RootPath, wt.Path)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "merge": merged})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"merged": true, "merge": merged})
}

func (s *Server) handleGetAdapters(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgMgr.Get()
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	skipDiscover := r.URL.Query().Get("discover") == "0" || strings.EqualFold(r.URL.Query().Get("discover"), "false")
	var statuses []adapter.AdapterStatus
	if skipDiscover {
		statuses = adapter.DetectAll(cfg.Adapters)
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		statuses = adapter.DetectAllWithModels(ctx, cfg.Adapters, refresh)
	}
	writeJSON(w, http.StatusOK, map[string]any{"adapters": statuses})
}

func (s *Server) handleGetAdapterModels(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ad, ok := s.cfgMgr.GetAdapter(id)
	if !ok {
		writeError(w, http.StatusNotFound, "adapter not found")
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cat := adapter.DiscoverModels(ctx, ad, refresh)
	statuses := adapter.DetectAll(s.cfgMgr.Get().Adapters)
	if refresh {
		s.events.Publish("adapters.updated", statuses)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"catalog":  cat,
		"adapters": statuses,
	})
}

func (s *Server) handleRefreshAdapterModels(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ad, ok := s.cfgMgr.GetAdapter(id)
	if !ok {
		writeError(w, http.StatusNotFound, "adapter not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cat := adapter.DiscoverModels(ctx, ad, true)
	statuses := adapter.DetectAll(s.cfgMgr.Get().Adapters)
	s.events.Publish("adapters.updated", statuses)
	writeJSON(w, http.StatusOK, map[string]any{
		"catalog":  cat,
		"adapters": statuses,
	})
}

func (s *Server) handlePutAdapters(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Adapters map[string]config.AdapterConfig `json:"adapters"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Adapters == nil {
		writeError(w, http.StatusBadRequest, "adapters map is required")
		return
	}
	updated, err := s.cfgMgr.ReplaceAdapters(body.Adapters)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	statuses := adapter.DetectAllWithModels(ctx, updated, false)
	s.events.Publish("adapters.updated", statuses)
	writeJSON(w, http.StatusOK, map[string]any{"adapters": statuses})
}

func (s *Server) handleCreateAdapter(w http.ResponseWriter, r *http.Request) {
	var body config.AdapterConfig
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.ID) == "" {
		body.ID = "custom_" + uuid.NewString()[:6]
	}
	saved, err := s.cfgMgr.UpsertAdapter(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	_ = adapter.DiscoverModels(ctx, saved, true)
	statuses := adapter.DetectAll(s.cfgMgr.Get().Adapters)
	s.events.Publish("adapters.updated", statuses)
	writeJSON(w, http.StatusCreated, map[string]any{"adapter": saved, "adapters": statuses})
}

func (s *Server) handlePutAdapterByID(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body config.AdapterConfig
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	body.ID = id
	saved, err := s.cfgMgr.UpsertAdapter(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	_ = adapter.DiscoverModels(ctx, saved, true)
	statuses := adapter.DetectAll(s.cfgMgr.Get().Adapters)
	s.events.Publish("adapters.updated", statuses)
	writeJSON(w, http.StatusOK, map[string]any{"adapter": saved, "adapters": statuses})
}

func (s *Server) handleDeleteAdapter(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.cfgMgr.DeleteAdapter(id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "adapter not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	statuses := adapter.DetectAll(s.cfgMgr.Get().Adapters)
	s.events.Publish("adapters.updated", statuses)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "adapters": statuses})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	wtID := strings.TrimSpace(r.URL.Query().Get("worktreeId"))
	sessions, err := s.store.ListSessions(r.Context(), wtID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sessions == nil {
		sessions = []store.Session{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WorktreeID     string `json:"worktreeId"`
		AdapterID      string `json:"adapterId"`
		Title          string `json:"title"`
		Mode           string `json:"mode"` // chat | terminal
		Model          string `json:"model"`
		PermissionMode string `json:"permissionMode"` // plan | default | acceptEdits | bypassPermissions
		Effort         string `json:"effort"`         // low | medium | high
		ContextWindow  int    `json:"contextWindow"`
		Cols           int    `json:"cols"`
		Rows           int    `json:"rows"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	wt, err := s.store.GetWorktree(r.Context(), body.WorktreeID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "worktree not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	ad, ok := s.cfgMgr.GetAdapter(body.AdapterID)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown adapter %q", body.AdapterID))
		return
	}

	cfg := s.cfgMgr.Get()
	mode := strings.TrimSpace(body.Mode)
	if mode != "chat" && mode != "terminal" {
		mode = cfg.DefaultViewMode
	}
	if mode != "chat" && mode != "terminal" {
		mode = "chat"
	}

	model := strings.TrimSpace(body.Model)
	if model == "" {
		model = ad.DefaultModel
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = ad.Name
	}

	permMode := strings.TrimSpace(body.PermissionMode)
	if !store.IsValidPermissionMode(permMode) && !wt.IsLead {
		if lead := s.projectLeadSession(r.Context(), wt.RepoID); lead != nil {
			permMode = lead.PermissionMode
		}
	}
	if !store.IsValidPermissionMode(permMode) {
		projectMode := ""
		if repo, repoErr := s.store.GetRepo(r.Context(), wt.RepoID); repoErr == nil {
			projectMode = repo.PermissionMode
		}
		if store.IsValidPermissionMode(projectMode) {
			permMode = projectMode
		} else if store.IsValidPermissionMode(cfg.DefaultPermissionMode) {
			permMode = cfg.DefaultPermissionMode
		} else {
			permMode = "default"
		}
	}
	effort := strings.TrimSpace(body.Effort)
	if !store.IsValidEffort(effort) {
		effort = "medium"
	}

	sessID := "sess_" + uuid.NewString()[:12]
	logPath := filepath.Join(s.cfgMgr.LogsDir(), sessID+".log")
	now := time.Now().UnixMilli()

	contextWindow := body.ContextWindow
	if contextWindow < 0 {
		contextWindow = 0
	}

	sess := store.Session{
		ID:             sessID,
		WorktreeID:     wt.ID,
		AdapterID:      ad.ID,
		Title:          title,
		Status:         "idle",
		Mode:           mode,
		Model:          model,
		PermissionMode: permMode,
		Effort:         effort,
		ContextWindow:  contextWindow,
		TodosJSON:      "[]",
		LogPath:        logPath,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	if mode == "terminal" {
		sess.Status = "starting"
	}

	if err := s.store.CreateSession(r.Context(), sess); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if mode == "terminal" {
		if err := s.startSessionPTY(r.Context(), &sess, wt, ad, body.Cols, body.Rows); err != nil {
			_ = s.store.DeleteSession(r.Context(), sess.ID)
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	s.events.Publish("session.created", sess)
	writeJSON(w, http.StatusCreated, map[string]any{"session": sess})
}

func (s *Server) startSessionPTY(ctx context.Context, sess *store.Session, wt store.Worktree, ad config.AdapterConfig, cols, rows int) error {
	spec, err := adapter.BuildInteractiveSpecWithOptions(ad, wt.Path, adapter.InteractiveOptions{
		Model:          sess.Model,
		PermissionMode: sess.PermissionMode,
		Effort:         sess.Effort,
	})
	if err != nil {
		return err
	}
	ptySess, err := s.ptyMgr.Start(pty.StartOptions{
		SessionID:  sess.ID,
		Executable: spec.Executable,
		Args:       spec.Args,
		Cwd:        spec.Cwd,
		Env:        spec.Env,
		LogPath:    sess.LogPath,
		Cols:       cols,
		Rows:       rows,
	})
	if err != nil {
		return err
	}
	pid := ptySess.PID
	sess.PID = &pid
	sess.Status = "running"
	_ = s.store.UpdateSessionStatus(ctx, sess.ID, "running", &pid, nil)
	return nil
}

func (s *Server) handlePatchSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		AdapterID      *string `json:"adapterId"`
		Title          *string `json:"title"`
		Mode           *string `json:"mode"`
		Model          *string `json:"model"`
		PermissionMode *string `json:"permissionMode"`
		Effort         *string `json:"effort"`
		ContextWindow  *int    `json:"contextWindow"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if body.PermissionMode != nil && !store.IsValidPermissionMode(*body.PermissionMode) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid permissionMode %q", *body.PermissionMode))
		return
	}
	if body.Effort != nil && !store.IsValidEffort(*body.Effort) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid effort %q", *body.Effort))
		return
	}
	if body.ContextWindow != nil && (*body.ContextWindow < 0 || *body.ContextWindow > 4_000_000) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid contextWindow %d", *body.ContextWindow))
		return
	}

	cur, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	patch := store.SessionPatch{
		AdapterID:      body.AdapterID,
		Title:          body.Title,
		Mode:           body.Mode,
		Model:          body.Model,
		PermissionMode: body.PermissionMode,
		Effort:         body.Effort,
		ContextWindow:  body.ContextWindow,
	}

	if body.AdapterID != nil && *body.AdapterID != "" && *body.AdapterID != cur.AdapterID {
		newAd, ok := s.cfgMgr.GetAdapter(*body.AdapterID)
		if !ok {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown adapter %q", *body.AdapterID))
			return
		}
		// Reset CLI session resume ID when switching adapters so we never pass one CLI's session ID to another.
		emptyCLI := ""
		patch.CLISession = &emptyCLI
		if s.chatRun != nil {
			s.chatRun.ResetSession(id)
		}
		if patch.Model == nil {
			dm := newAd.DefaultModel
			patch.Model = &dm
		}
		if patch.Title == nil {
			if oldAd, ok := s.cfgMgr.GetAdapter(cur.AdapterID); !ok || cur.Title == oldAd.Name {
				nt := newAd.Name
				patch.Title = &nt
			}
		}
	}

	updated, err := s.store.UpdateSession(r.Context(), id, patch)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Publish("session.updated", updated)
	if updated.Role == "lead" && (body.AdapterID != nil || body.Model != nil) {
		if wt, wtErr := s.store.GetWorktree(r.Context(), updated.WorktreeID); wtErr == nil {
			if updatedRepo, rErr := s.store.UpdateRepoLead(r.Context(), wt.RepoID, updated.AdapterID, updated.Model); rErr == nil {
				s.events.Publish("repo.updated", updatedRepo)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": updated})
}

func (s *Server) handleStopSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetSession(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.chatRun.Stop(id)
	_ = s.ptyMgr.Stop(id)
	updated, _ := s.store.GetSession(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"stopped": true, "session": updated})
}

func (s *Server) handleRecallMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetSession(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var body struct {
		MessageID string `json:"messageId"`
	}
	if r.Body != nil {
		if err := decodeJSON(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	// Stop any active run & evict warm ACP process first so no deleted turn lingers in memory.
	s.chatRun.ResetSession(id)
	_ = s.ptyMgr.Stop(id)

	recalled, remaining, deletedCount, err := s.store.RecallFromMessage(r.Context(), id, body.MessageID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "message not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if remaining == nil {
		remaining = []store.Message{}
	}

	// Reset CLI session so the next turn cannot recall deleted messages from external CLI transcript;
	// prior retained messages will be carried forward via Runner's compact prior conversation digest.
	emptyCLISess := ""
	totalChars := 0
	for _, m := range remaining {
		totalChars += len([]rune(m.Content))
	}
	ctxTokens := chat.EstimateTokensFromChars(totalChars)
	patch := store.SessionPatch{
		CLISession:    &emptyCLISess,
		ContextTokens: &ctxTokens,
	}
	if len(remaining) == 0 {
		emptyTodos := "[]"
		patch.TodosJSON = &emptyTodos
	}
	if _, err := s.store.UpdateSession(r.Context(), id, patch); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.store.UpdateSessionStatus(r.Context(), id, "idle", nil, nil)

	updatedSess, _ := s.store.GetSession(r.Context(), id)
	s.events.Publish("session.updated", updatedSess)
	s.events.Publish("session.status", map[string]any{
		"sessionId": id,
		"status":    "idle",
		"pid":       nil,
	})
	s.events.Publish("chat.recalled", map[string]any{
		"sessionId":    id,
		"messageId":    recalled.ID,
		"recalled":     recalled,
		"messages":     remaining,
		"deletedCount": deletedCount,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"recalled":     recalled,
		"messages":     remaining,
		"session":      updatedSess,
		"deletedCount": deletedCount,
	})
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.chatRun.ResetSession(id)
	_ = s.ptyMgr.Stop(id)

	if err := s.store.DeleteSession(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sess.LogPath != "" {
		_ = os.Remove(sess.LogPath)
	}
	if attDir, err := safeJoinUnder(s.cfgMgr.AttachmentsDir(), id); err == nil {
		_ = os.RemoveAll(attDir)
	}
	s.events.Publish("session.deleted", map[string]any{"id": id, "worktreeId": sess.WorktreeID})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetSession(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	msgs, err := s.store.ListMessages(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	var activeTurn *chat.LiveTurnSnapshot
	if s.chatRun != nil {
		if snap, ok := s.chatRun.ActiveTurnSnapshot(id); ok {
			activeTurn = &snap
			for i := range msgs {
				if msgs[i].ID == snap.MessageID {
					if len(snap.Content) >= len(msgs[i].Content) {
						msgs[i].Content = snap.Content
					}
					if snap.StepsJSON != "" && snap.StepsJSON != "[]" && len(snap.StepsJSON) >= len(msgs[i].StepsJSON) {
						msgs[i].StepsJSON = snap.StepsJSON
					}
					break
				}
			}
		}
	}
	resp := map[string]any{"messages": msgs}
	if activeTurn != nil {
		resp["activeTurn"] = activeTurn
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Prompt         string            `json:"prompt"`
		Model          string            `json:"model"`
		PermissionMode string            `json:"permissionMode"`
		Effort         string            `json:"effort"`
		Attachments    []chat.Attachment `json:"attachments"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if body.PermissionMode != "" && !store.IsValidPermissionMode(body.PermissionMode) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid permissionMode %q", body.PermissionMode))
		return
	}
	if body.Effort != "" && !store.IsValidEffort(body.Effort) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid effort %q", body.Effort))
		return
	}

	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	wt, err := s.store.GetWorktree(r.Context(), sess.WorktreeID)
	if err != nil {
		writeError(w, http.StatusNotFound, "worktree not found")
		return
	}

	ad, ok := s.cfgMgr.GetAdapter(sess.AdapterID)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("adapter %q not configured", sess.AdapterID))
		return
	}

	resolvedAttachments, err := s.resolveSessionAttachments(sess.ID, wt.Path, body.Attachments)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	turn, err := s.chatRun.SendTurn(r.Context(), sess, wt, ad, chat.SendOptions{
		Prompt:         body.Prompt,
		Model:          body.Model,
		PermissionMode: body.PermissionMode,
		Effort:         body.Effort,
		Attachments:    resolvedAttachments,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, turn)
}

func (s *Server) handleSessionWS(w http.ResponseWriter, r *http.Request) {
	if !s.isAllowedOrigin(r) {
		writeError(w, http.StatusForbidden, "origin not allowed")
		return
	}
	if !s.isAuthenticated(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	id := r.PathValue("id")
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	// If the user switched to Terminal view on a Chat-created session, auto-start ConPTY on demand.
	if _, running := s.ptyMgr.Get(id); !running && r.URL.Query().Get("autostart") == "1" {
		if wt, wtErr := s.store.GetWorktree(r.Context(), sess.WorktreeID); wtErr == nil {
			if ad, ok := s.cfgMgr.GetAdapter(sess.AdapterID); ok {
				_ = s.startSessionPTY(r.Context(), &sess, wt, ad, 120, 32)
			}
		}
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Origin validated explicitly via isAllowedOrigin above.
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	replay, evCh, unsub, active := s.ptyMgr.Subscribe(id)
	if !active {
		// Session is not actively running a PTY; replay persisted log file if available.
		logData, _ := pty.ReadLogFallback(sess.LogPath)
		if len(logData) > 0 {
			_ = writeWSJSON(ctx, conn, map[string]any{"type": "replay", "data": string(logData)})
		}
		code := 0
		if sess.ExitCode != nil {
			code = *sess.ExitCode
		}
		_ = writeWSJSON(ctx, conn, map[string]any{"type": "exit", "code": code})
		_ = conn.Close(websocket.StatusNormalClosure, "session exited")
		return
	}
	defer unsub()

	if len(replay) > 0 {
		if err := writeWSJSON(ctx, conn, map[string]any{"type": "replay", "data": string(replay)}); err != nil {
			return
		}
	}

	// Reader goroutine for client input & resize frames
	go func() {
		defer cancel()
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var frame struct {
				Type string `json:"type"`
				Data string `json:"data"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if err := json.Unmarshal(raw, &frame); err != nil {
				continue
			}
			switch frame.Type {
			case "input":
				if frame.Data != "" {
					_ = s.ptyMgr.Write(id, []byte(frame.Data))
				}
			case "resize":
				if frame.Cols > 0 && frame.Rows > 0 {
					_ = s.ptyMgr.Resize(id, frame.Cols, frame.Rows)
				}
			}
		}
	}()

	var pendingUTF8 []byte
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-evCh:
			if !ok {
				if len(pendingUTF8) > 0 {
					_ = writeWSJSON(ctx, conn, map[string]any{"type": "output", "data": string(pendingUTF8)})
				}
				return
			}
			switch ev.Type {
			case "output":
				combined := append(pendingUTF8, ev.Data...)
				valid, rem := splitCompleteUTF8(combined)
				pendingUTF8 = rem
				if len(valid) > 0 {
					if err := writeWSJSON(ctx, conn, map[string]any{"type": "output", "data": string(valid)}); err != nil {
						return
					}
				}
			case "exit":
				if len(pendingUTF8) > 0 {
					_ = writeWSJSON(ctx, conn, map[string]any{"type": "output", "data": string(pendingUTF8)})
					pendingUTF8 = nil
				}
				_ = writeWSJSON(ctx, conn, map[string]any{"type": "exit", "code": ev.ExitCode})
				_ = conn.Close(websocket.StatusNormalClosure, "process exited")
				return
			}
		}
	}
}

func splitCompleteUTF8(b []byte) (valid []byte, remainder []byte) {
	if len(b) == 0 {
		return nil, nil
	}
	// Check up to the last 3 bytes for an incomplete trailing UTF-8 sequence.
	maxCheck := 3
	if len(b) < maxCheck {
		maxCheck = len(b)
	}
	for i := 1; i <= maxCheck; i++ {
		start := len(b) - i
		firstByte := b[start]
		if firstByte&0x80 == 0 {
			// ASCII byte ends cleanly
			return b, nil
		}
		if firstByte&0xC0 == 0xC0 {
			// Leading byte of multi-byte UTF-8 sequence
			if !utf8.FullRune(b[start:]) {
				rem := make([]byte, len(b)-start)
				copy(rem, b[start:])
				return b[:start], rem
			}
			return b, nil
		}
	}
	return b, nil
}

func (s *Server) handleEventsWS(w http.ResponseWriter, r *http.Request) {
	if !s.isAllowedOrigin(r) {
		writeError(w, http.StatusForbidden, "origin not allowed")
		return
	}
	if !s.isAuthenticated(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	ch, unsub := s.events.Subscribe()
	defer unsub()

	// Drain client messages/pings so close frames are observed promptly.
	go func() {
		defer cancel()
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, pingCancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(pingCtx)
			pingCancel()
			if err != nil {
				return
			}
		case payload, ok := <-ch:
			if !ok {
				return
			}
			writeCtx, writeCancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Write(writeCtx, websocket.MessageText, payload)
			writeCancel()
			if err != nil {
				return
			}
		}
	}
}

func (s *Server) stopWorktreeSessions(ctx context.Context, worktreeID string) {
	sessions, err := s.store.ListSessions(ctx, worktreeID)
	if err != nil {
		return
	}
	for _, sess := range sessions {
		s.chatRun.Stop(sess.ID)
		_ = s.ptyMgr.Stop(sess.ID)
	}
}

func writeWSJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return conn.Write(writeCtx, websocket.MessageText, b)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeJSONLimited(w, r, dst, 2*1024*1024)
}

func decodeJSONLimited(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid json payload: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
