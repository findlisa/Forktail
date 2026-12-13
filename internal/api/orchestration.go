package api

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"forktail/internal/adapter"
	"forktail/internal/chat"
	"forktail/internal/config"
	"forktail/internal/git"
	"forktail/internal/store"
)

// WorkerSummary aggregates live session, worktree, git diff stats, and latest output for a sub-worker.
type WorkerSummary struct {
	Session            store.Session  `json:"session"`
	Worktree           store.Worktree `json:"worktree"`
	Status             string         `json:"status"`
	Branch             string         `json:"branch"`
	ChangedFiles       int            `json:"changedFiles"`
	Additions          int            `json:"additions"`
	Deletions          int            `json:"deletions"`
	ChangedPaths       []string       `json:"changedPaths"`
	GitStatusAvailable bool           `json:"gitStatusAvailable"`
	LatestSummary      string         `json:"latestSummary"`
}

func (s *Server) resolveAdapterForLead(preferredID string) (config.AdapterConfig, bool) {
	if id := strings.TrimSpace(preferredID); id != "" {
		if ad, ok := s.cfgMgr.GetAdapter(id); ok {
			return ad, true
		}
	}
	for _, fallback := range []string{"claude", "codebuddy", "codex", "gemini", "trae", "opencode", "claude-deepseek", "shell"} {
		if ad, ok := s.cfgMgr.GetAdapter(fallback); ok {
			return ad, true
		}
	}
	return config.AdapterConfig{}, false
}

func (s *Server) projectLeadSession(ctx context.Context, repoID string) *store.Session {
	wt, err := s.store.FindLeadWorktree(ctx, repoID)
	if err != nil {
		return nil
	}
	lead, err := s.store.FindLeadSession(ctx, wt.ID)
	if err != nil {
		return nil
	}
	return &lead
}

func (s *Server) handlePatchRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		LeadAdapterID  *string `json:"leadAdapterId"`
		LeadModel      *string `json:"leadModel"`
		PermissionMode *string `json:"permissionMode"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	cur, err := s.store.GetRepo(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	permissionMode := ""
	if body.PermissionMode != nil {
		permissionMode = strings.TrimSpace(*body.PermissionMode)
		if !store.IsValidPermissionMode(permissionMode) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid permissionMode %q", *body.PermissionMode))
			return
		}
	}

	nextAdapter := cur.LeadAdapterID
	nextModel := cur.LeadModel
	adapterChanged := false
	if body.LeadAdapterID != nil && strings.TrimSpace(*body.LeadAdapterID) != "" {
		ad, ok := s.cfgMgr.GetAdapter(strings.TrimSpace(*body.LeadAdapterID))
		if !ok {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown adapter %q", *body.LeadAdapterID))
			return
		}
		if ad.ID != nextAdapter {
			adapterChanged = true
			nextAdapter = ad.ID
			if body.LeadModel == nil {
				nextModel = ad.DefaultModel
			}
		}
	}
	if body.LeadModel != nil {
		nextModel = strings.TrimSpace(*body.LeadModel)
	}

	updated, err := s.store.UpdateRepoLead(r.Context(), id, nextAdapter, nextModel)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if body.PermissionMode != nil {
		updated, err = s.store.UpdateRepoPermissionMode(r.Context(), id, permissionMode)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	updated.IsGit = git.HasGitDir(updated.RootPath)

	// Keep existing lead session synchronized if already created.
	if leadWt, err := s.store.FindLeadWorktree(r.Context(), id); err == nil {
		if leadSess, err := s.store.FindLeadSession(r.Context(), leadWt.ID); err == nil {
			patch := store.SessionPatch{
				AdapterID: &nextAdapter,
				Model:     &nextModel,
			}
			if adapterChanged {
				emptyCLI := ""
				patch.CLISession = &emptyCLI
				if s.chatRun != nil {
					s.chatRun.ResetSession(leadSess.ID)
				}
			}
			if updatedSess, err := s.store.UpdateSession(r.Context(), leadSess.ID, patch); err == nil {
				s.events.Publish("session.updated", updatedSess)
			}
		}
	}

	s.events.Publish("repo.updated", updated)
	writeJSON(w, http.StatusOK, map[string]any{"repo": updated})
}

func (s *Server) handleEnsureRepoLead(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		AdapterID      string `json:"adapterId"`
		Model          string `json:"model"`
		PermissionMode string `json:"permissionMode"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if body.PermissionMode != "" && !store.IsValidPermissionMode(body.PermissionMode) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid permissionMode %q", body.PermissionMode))
		return
	}

	repo, err := s.store.GetRepo(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	repo.IsGit = git.HasGitDir(repo.RootPath)

	// Ensure internal lead worktree anchored to repo.RootPath exists.
	leadName := s.cfgMgr.Get().LeadDisplayName
	if leadName == "" {
		leadName = "Lead"
	}
	leadWt, err := s.store.FindLeadWorktree(r.Context(), repo.ID)
	if errors.Is(err, sql.ErrNoRows) {
		leadWt = store.Worktree{
			ID:        "wt_lead_" + repo.ID,
			RepoID:    repo.ID,
			Name:      leadName,
			Branch:    repo.DefaultBranch,
			Path:      repo.RootPath,
			IsLead:    true,
			CreatedAt: time.Now().UnixMilli(),
		}
		if err := s.store.CreateWorktree(r.Context(), leadWt); err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("create lead worktree: %v", err))
			return
		}
		s.events.Publish("worktree.created", leadWt)
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	preferredAdapterID := strings.TrimSpace(body.AdapterID)
	if preferredAdapterID == "" {
		preferredAdapterID = repo.LeadAdapterID
	}
	ad, ok := s.resolveAdapterForLead(preferredAdapterID)
	if !ok {
		writeError(w, http.StatusBadRequest, "no adapters configured")
		return
	}

	model := strings.TrimSpace(body.Model)
	if model == "" && (strings.TrimSpace(body.AdapterID) == "" || body.AdapterID == repo.LeadAdapterID) {
		model = strings.TrimSpace(repo.LeadModel)
	}
	if model == "" {
		model = ad.DefaultModel
	}

	// Update repo lead config if caller explicitly specified adapter or model.
	if strings.TrimSpace(body.AdapterID) != "" || strings.TrimSpace(body.Model) != "" {
		if updatedRepo, err := s.store.UpdateRepoLead(r.Context(), repo.ID, ad.ID, model); err == nil {
			repo = updatedRepo
			s.events.Publish("repo.updated", repo)
		}
	}

	existingSess, err := s.store.FindLeadSession(r.Context(), leadWt.ID)
	if err == nil {
		// Apply optional overrides on existing lead session.
		patch := store.SessionPatch{}
		needPatch := false
		// Upgrade untouched legacy defaults once; preserve any Lead settings the user changed.
		if existingSess.Effort == "medium" && existingSess.ContextWindow == 128000 {
			effort := "high"
			contextWindow := 1_000_000
			patch.Effort = &effort
			patch.ContextWindow = &contextWindow
			needPatch = true
		}
		if strings.TrimSpace(body.AdapterID) != "" && ad.ID != existingSess.AdapterID {
			aID := ad.ID
			emptyCLI := ""
			patch.AdapterID = &aID
			patch.CLISession = &emptyCLI
			if s.chatRun != nil {
				s.chatRun.ResetSession(existingSess.ID)
			}
			m := model
			patch.Model = &m
			needPatch = true
		} else if strings.TrimSpace(body.Model) != "" && model != existingSess.Model {
			m := model
			patch.Model = &m
			needPatch = true
		}
		if body.PermissionMode != "" && body.PermissionMode != existingSess.PermissionMode {
			pm := body.PermissionMode
			patch.PermissionMode = &pm
			needPatch = true
		} else if body.PermissionMode == "" && s.cfgMgr.Get().LeadStrictOrchestration && existingSess.PermissionMode == "acceptEdits" {
			// Upgrade legacy acceptEdits Lead sessions to bypassPermissions so Bash can invoke `marc worker ...`
			// while physical --disallowedTools Edit,Write,NotebookEdit protects the main repository.
			pm := "bypassPermissions"
			patch.PermissionMode = &pm
			needPatch = true
		}
		if needPatch {
			if updated, uErr := s.store.UpdateSession(r.Context(), existingSess.ID, patch); uErr == nil {
				existingSess = updated
				s.events.Publish("session.updated", updated)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"session":  existingSess,
			"worktree": leadWt,
			"repo":     repo,
		})
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	permMode := strings.TrimSpace(body.PermissionMode)
	if !store.IsValidPermissionMode(permMode) {
		// Default Lead sessions to bypassPermissions so running `$FORKTAIL_EXE worker ...` is never blocked.
		permMode = "bypassPermissions"
	}

	sessID := "sess_lead_" + uuid.NewString()[:10]
	now := time.Now().UnixMilli()
	leadSess := store.Session{
		ID:             sessID,
		WorktreeID:     leadWt.ID,
		AdapterID:      ad.ID,
		Title:          leadName,
		Status:         "idle",
		Mode:           "chat",
		Model:          model,
		PermissionMode: permMode,
		Effort:         "high",
		ContextWindow:  1_000_000,
		TodosJSON:      "[]",
		Role:           "lead",
		LogPath:        filepath.Join(s.cfgMgr.LogsDir(), sessID+".log"),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.store.CreateSession(r.Context(), leadSess); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Publish("session.created", leadSess)
	writeJSON(w, http.StatusCreated, map[string]any{
		"session":  leadSess,
		"worktree": leadWt,
		"repo":     repo,
	})
}

func (s *Server) handleCreateWorker(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RepoID          string `json:"repoId"`
		ParentSessionID string `json:"parentSessionId"`
		Name            string `json:"name"`
		Branch          string `json:"branch"`
		BaseBranch      string `json:"baseBranch"`
		AdapterID       string `json:"adapterId"`
		Model           string `json:"model"`
		PermissionMode  string `json:"permissionMode"`
		Effort          string `json:"effort"`
		ContextWindow   *int   `json:"contextWindow"`
		Prompt          string `json:"prompt"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	repoID := strings.TrimSpace(body.RepoID)
	parentSessionID := strings.TrimSpace(body.ParentSessionID)
	var parentSess *store.Session

	if parentSessionID != "" {
		ps, err := s.store.GetSession(r.Context(), parentSessionID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "parent session not found")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if ps.Role != "lead" {
			writeError(w, http.StatusBadRequest, "parentSessionId must refer to a Lead session")
			return
		}
		parentSess = &ps
		pwt, err := s.store.GetWorktree(r.Context(), ps.WorktreeID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "parent Lead worktree not found")
			return
		}
		if !pwt.IsLead {
			writeError(w, http.StatusBadRequest, "parent session is not attached to a Lead worktree")
			return
		}
		if repoID != "" && repoID != pwt.RepoID {
			writeError(w, http.StatusBadRequest, "repoId must match the parent Lead project's repository")
			return
		}
		// Derive project scope from the parent session. Never let a Lead create a
		// worker in another project by passing a conflicting --repo value.
		repoID = pwt.RepoID
	}

	if repoID == "" {
		writeError(w, http.StatusBadRequest, "repoId or parentSessionId is required")
		return
	}

	repo, err := s.store.GetRepo(r.Context(), repoID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if !git.HasGitDir(repo.RootPath) {
		writeError(w, http.StatusBadRequest, "当前目录不是 Git 仓库，不支持派发隔离 Git Worktree 子 Worker；请直接在该目录对话或先执行 git init")
		return
	}

	name := strings.TrimSpace(body.Name)
	slug := git.SanitizeBranchSlug(name)
	if slug == "" {
		slug = "worker-" + uuid.NewString()[:6]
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

	// Ensure branch does not collide with an existing local branch.
	if existingBranches, err := s.gitMgr.ListBranches(r.Context(), repo.RootPath); err == nil {
		branchSet := make(map[string]bool, len(existingBranches))
		for _, b := range existingBranches {
			branchSet[b] = true
		}
		if branchSet[branch] {
			branch = branch + "-" + uuid.NewString()[:4]
		}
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
		IsLead:    false,
		CreatedAt: time.Now().UnixMilli(),
	}
	if err := s.store.CreateWorktree(r.Context(), wt); err != nil {
		_ = s.gitMgr.RemoveWorktree(r.Context(), repo.RootPath, targetPath, true)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Resolve inheritance source: explicit parentSess first, otherwise the repo's Lead session.
	inheritSess := parentSess
	if inheritSess == nil {
		inheritSess = s.projectLeadSession(r.Context(), repo.ID)
		if inheritSess != nil && parentSessionID == "" {
			parentSessionID = inheritSess.ID
		}
	}

	cfg := s.cfgMgr.Get()
	isFixed := cfg.WorkerModelStrategy == "fixed"
	adapterID := strings.TrimSpace(body.AdapterID)
	model := strings.TrimSpace(body.Model)
	explicitAgent := adapterID != ""
	explicitModel := model != ""

	// Apply configured Worker model strategy when caller did not explicitly specify --agent / --model.
	if !explicitAgent && isFixed && strings.TrimSpace(cfg.WorkerDefaultAdapterID) != "" {
		if _, ok := s.cfgMgr.GetAdapter(cfg.WorkerDefaultAdapterID); ok {
			adapterID = strings.TrimSpace(cfg.WorkerDefaultAdapterID)
			if !explicitModel {
				model = strings.TrimSpace(cfg.WorkerDefaultModel)
			}
		}
	}
	if adapterID == "" && inheritSess != nil {
		adapterID = inheritSess.AdapterID
	}
	if adapterID == "" {
		adapterID = repo.LeadAdapterID
	}
	ad, ok := s.resolveAdapterForLead(adapterID)
	if !ok {
		_ = s.store.DeleteWorktree(r.Context(), wt.ID)
		_ = s.gitMgr.RemoveWorktree(r.Context(), repo.RootPath, targetPath, true)
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown adapter %q", adapterID))
		return
	}

	if model == "" && !explicitAgent && isFixed && strings.TrimSpace(cfg.WorkerDefaultModel) != "" {
		if cfg.WorkerDefaultAdapterID == "" || ad.ID == strings.TrimSpace(cfg.WorkerDefaultAdapterID) {
			model = strings.TrimSpace(cfg.WorkerDefaultModel)
		}
	}
	if model == "" && inheritSess != nil && inheritSess.AdapterID == ad.ID {
		model = inheritSess.Model
	}
	if model == "" {
		model = ad.DefaultModel
	}

	// Worker permissions follow the Lead unless this task supplies a mode.
	permMode := strings.TrimSpace(body.PermissionMode)
	if !store.IsValidPermissionMode(permMode) {
		if inheritSess != nil && store.IsValidPermissionMode(inheritSess.PermissionMode) {
			permMode = inheritSess.PermissionMode
		} else if store.IsValidPermissionMode(repo.PermissionMode) {
			permMode = repo.PermissionMode
		} else if store.IsValidPermissionMode(cfg.DefaultPermissionMode) {
			permMode = cfg.DefaultPermissionMode
		} else {
			permMode = "default"
		}
	}

	// Effort: explicit body > fixed worker default > Lead session > medium
	effort := strings.TrimSpace(body.Effort)
	if !store.IsValidEffort(effort) {
		if isFixed && store.IsValidEffort(cfg.WorkerDefaultEffort) {
			effort = cfg.WorkerDefaultEffort
		} else if inheritSess != nil && store.IsValidEffort(inheritSess.Effort) {
			effort = inheritSess.Effort
		} else {
			effort = "medium"
		}
	}

	// ContextWindow: explicit body > fixed worker default (-1 => 0 auto, >0 => tokens) > Lead session > 128000
	contextWindow := 128000
	if body.ContextWindow != nil {
		if *body.ContextWindow >= 0 {
			contextWindow = *body.ContextWindow
		} else {
			contextWindow = 0
		}
	} else if isFixed && cfg.WorkerDefaultContextWindow != 0 {
		if cfg.WorkerDefaultContextWindow < 0 {
			contextWindow = 0
		} else {
			contextWindow = cfg.WorkerDefaultContextWindow
		}
	} else if inheritSess != nil {
		contextWindow = inheritSess.ContextWindow
	}

	sessID := "sess_" + uuid.NewString()[:12]
	now := time.Now().UnixMilli()
	sess := store.Session{
		ID:              sessID,
		WorktreeID:      wt.ID,
		AdapterID:       ad.ID,
		Title:           name,
		Status:          "idle",
		Mode:            "chat",
		Model:           model,
		PermissionMode:  permMode,
		Effort:          effort,
		ContextWindow:   contextWindow,
		TodosJSON:       "[]",
		Role:            "worker",
		ParentSessionID: parentSessionID,
		LogPath:         filepath.Join(s.cfgMgr.LogsDir(), sessID+".log"),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.store.CreateSession(r.Context(), sess); err != nil {
		_ = s.store.DeleteWorktree(r.Context(), wt.ID)
		_ = s.gitMgr.RemoveWorktree(r.Context(), repo.RootPath, targetPath, true)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.events.Publish("worktree.created", wt)
	s.events.Publish("session.created", sess)

	var turn *chat.TurnResult
	promptText := strings.TrimSpace(body.Prompt)
	if promptText != "" {
		tr, err := s.chatRun.SendTurn(r.Context(), sess, wt, ad, chat.SendOptions{
			Prompt:         promptText,
			Model:          model,
			PermissionMode: permMode,
			Effort:         effort,
		})
		if err != nil {
			// Keep worktree + session created so user can inspect/retry, but return the launch error clearly.
			writeJSON(w, http.StatusCreated, map[string]any{
				"session":  sess,
				"worktree": wt,
				"warning":  err.Error(),
			})
			return
		}
		turn = &tr
		if refreshed, err := s.store.GetSession(r.Context(), sess.ID); err == nil {
			sess = refreshed
		}
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"session":  sess,
		"worktree": wt,
		"turn":     turn,
	})
}

func (s *Server) handleListWorkers(w http.ResponseWriter, r *http.Request) {
	repoID := strings.TrimSpace(r.URL.Query().Get("repoId"))
	parentSessionID := strings.TrimSpace(r.URL.Query().Get("parentSessionId"))

	sessions, err := s.store.ListWorkerSessions(r.Context(), repoID, parentSessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	workers := make([]WorkerSummary, 0, len(sessions))
	for _, sess := range sessions {
		wt, err := s.store.GetWorktree(r.Context(), sess.WorktreeID)
		if err != nil {
			continue
		}
		changedFiles := 0
		additions := 0
		deletions := 0
		var changedPaths []string
		gitStatusAvailable := false
		if changes, err := s.gitMgr.ListChanges(r.Context(), wt.Path); err == nil {
			gitStatusAvailable = true
			changedPaths = make([]string, 0, len(changes))
			changedFiles = len(changes)
			for _, ch := range changes {
				changedPaths = append(changedPaths, filepath.ToSlash(ch.Path))
				additions += ch.Additions
				deletions += ch.Deletions
			}
		}

		latestSummary := ""
		if msgs, err := s.store.ListMessages(r.Context(), sess.ID); err == nil {
			for i := len(msgs) - 1; i >= 0; i-- {
				if msgs[i].Role == "assistant" && strings.TrimSpace(msgs[i].Content) != "" {
					latestSummary = truncateSummary(msgs[i].Content, 240)
					break
				}
			}
		}

		workers = append(workers, WorkerSummary{
			Session:            sess,
			Worktree:           wt,
			Status:             sess.Status,
			Branch:             wt.Branch,
			ChangedFiles:       changedFiles,
			Additions:          additions,
			Deletions:          deletions,
			ChangedPaths:       changedPaths,
			GitStatusAvailable: gitStatusAvailable,
			LatestSummary:      latestSummary,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"workers": workers})
}

func (s *Server) handleGetWorker(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionId")
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "worker session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	wt, err := s.store.GetWorktree(r.Context(), sess.WorktreeID)
	if err != nil {
		writeError(w, http.StatusNotFound, "worker worktree not found")
		return
	}
	if err := s.validateWorkerParent(r.Context(), sess, wt); err != nil {
		writeError(w, http.StatusNotFound, "worker session is not attached to a valid Lead project")
		return
	}
	if expectedRepo := strings.TrimSpace(r.URL.Query().Get("repoId")); expectedRepo != "" && expectedRepo != wt.RepoID {
		writeError(w, http.StatusForbidden, "worker belongs to a different project")
		return
	}
	if expectedParent := strings.TrimSpace(r.URL.Query().Get("parentSessionId")); expectedParent != "" && expectedParent != sess.ParentSessionID {
		writeError(w, http.StatusForbidden, "worker belongs to a different Lead session")
		return
	}
	msgs, err := s.store.ListMessages(r.Context(), sess.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tail := 20
	if rawTail := strings.TrimSpace(r.URL.Query().Get("tail")); rawTail != "" {
		if n, err := strconv.Atoi(rawTail); err == nil && n > 0 {
			if n > 200 {
				n = 200
			}
			tail = n
		}
	}
	if len(msgs) > tail {
		msgs = msgs[len(msgs)-tail:]
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	if s.chatRun != nil {
		if snap, ok := s.chatRun.ActiveTurnSnapshot(sess.ID); ok {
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

	changes, _ := s.gitMgr.ListChanges(r.Context(), wt.Path)
	if changes == nil {
		changes = []git.FileChange{}
	}
	additions := 0
	deletions := 0
	for _, ch := range changes {
		additions += ch.Additions
		deletions += ch.Deletions
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session":      sess,
		"worktree":     wt,
		"messages":     msgs,
		"files":        changes,
		"changedFiles": len(changes),
		"additions":    additions,
		"deletions":    deletions,
	})
}

func (s *Server) validateWorkerParent(ctx context.Context, sess store.Session, wt store.Worktree) error {
	if sess.Role != "worker" || strings.TrimSpace(sess.ParentSessionID) == "" {
		return errors.New("session is not a sub-worker")
	}
	parent, err := s.store.GetSession(ctx, sess.ParentSessionID)
	if err != nil {
		return errors.New("parent Lead session not found")
	}
	if parent.Role != "lead" {
		return errors.New("worker parent is not a Lead session")
	}
	parentWt, err := s.store.GetWorktree(ctx, parent.WorktreeID)
	if err != nil || !parentWt.IsLead || parentWt.RepoID != wt.RepoID {
		return errors.New("worker and parent Lead belong to different projects")
	}
	return nil
}

func (s *Server) handleSendWorker(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionId")
	var body struct {
		Prompt          string `json:"prompt"`
		Model           string `json:"model"`
		PermissionMode  string `json:"permissionMode"`
		Effort          string `json:"effort"`
		RepoID          string `json:"repoId"`
		ParentSessionID string `json:"parentSessionId"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Prompt) == "" {
		writeError(w, http.StatusBadRequest, "prompt is required")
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

	sess, err := s.store.GetSession(r.Context(), sessionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "worker session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	wt, err := s.store.GetWorktree(r.Context(), sess.WorktreeID)
	if err != nil {
		writeError(w, http.StatusNotFound, "worker worktree not found")
		return
	}
	if err := s.validateWorkerParent(r.Context(), sess, wt); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if expectedRepo := strings.TrimSpace(body.RepoID); expectedRepo != "" && expectedRepo != wt.RepoID {
		writeError(w, http.StatusForbidden, "worker belongs to a different project")
		return
	}
	if expectedParent := strings.TrimSpace(body.ParentSessionID); expectedParent != "" && expectedParent != sess.ParentSessionID {
		writeError(w, http.StatusForbidden, "worker belongs to a different Lead session")
		return
	}
	ad, ok := s.cfgMgr.GetAdapter(sess.AdapterID)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("adapter %q not configured", sess.AdapterID))
		return
	}

	turn, err := s.chatRun.SendTurn(r.Context(), sess, wt, ad, chat.SendOptions{
		Prompt:         body.Prompt,
		Model:          body.Model,
		PermissionMode: body.PermissionMode,
		Effort:         body.Effort,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"session": sess,
		"turn":    turn,
	})
}

func truncateSummary(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	var compact []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t != "" {
			compact = append(compact, t)
		}
	}
	joined := strings.Join(compact, " ")
	runes := []rune(joined)
	if len(runes) <= maxRunes {
		return joined
	}
	return string(runes[:maxRunes]) + "…"
}

// handleCompactSession summarizes recent conversation context into a concise handoff memory
// (persisted to <dataDir>/leads/<repoId>/MEMORY.md for Lead sessions), clears cli_session and
// context_tokens so the next turn starts cleanly with low token usage, and appends a system card.
func (s *Server) handleCompactSession(w http.ResponseWriter, r *http.Request) {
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
	wt, err := s.store.GetWorktree(r.Context(), sess.WorktreeID)
	if err != nil {
		writeError(w, http.StatusNotFound, "worktree not found")
		return
	}

	// Stop any active run & evict resident ACP worker before compacting.
	if s.chatRun != nil {
		s.chatRun.ResetSession(sess.ID)
	}

	msgs, _ := s.store.ListMessages(r.Context(), sess.ID)
	prevMemory := ""
	if sess.Role == "lead" && s.chatRun != nil {
		prevMemory = s.chatRun.ReadLeadMemory(wt.RepoID)
	}

	// Collect active/recent sub-workers snapshot when compacting Lead.
	var workerLines []string
	if sess.Role == "lead" {
		if wSessions, wErr := s.store.ListWorkerSessions(r.Context(), wt.RepoID, ""); wErr == nil {
			for i, ws := range wSessions {
				if i >= 8 {
					break
				}
				wBranch := ""
				if wwt, err := s.store.GetWorktree(r.Context(), ws.WorktreeID); err == nil {
					wBranch = wwt.Branch
				}
				workerLines = append(workerLines, fmt.Sprintf("- %s [%s] 分支=%s", ws.Title, ws.Status, wBranch))
			}
		}
	}

	summary := s.generateContextHandoff(r.Context(), sess, prevMemory, msgs, workerLines)
	if sess.Role == "lead" && s.chatRun != nil && summary != "" {
		_ = s.chatRun.WriteLeadMemory(wt.RepoID, summary)
	}

	emptyCLI := ""
	zeroTok := 0
	updated, err := s.store.UpdateSession(r.Context(), sess.ID, store.SessionPatch{
		CLISession:    &emptyCLI,
		ContextTokens: &zeroTok,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	noticeContent := "已压缩上下文并开启新轮次（底层 CLI 会话已重置，保留以下交接记忆）：\n\n" + summary
	if sess.Role != "lead" {
		noticeContent = "已重置底层会话上下文，后续对话将从干净上下文继续（历史记录已保留）。"
	}
	sysMsg := store.Message{
		ID:              "msg_" + uuid.NewString()[:12],
		SessionID:       sess.ID,
		Role:            "system",
		Content:         noticeContent,
		StepsJSON:       "[]",
		ActionsJSON:     "[]",
		AttachmentsJSON: "[]",
		UsageJSON:       "{}",
		Model:           "context-compact",
		CreatedAt:       time.Now().UnixMilli(),
	}
	_ = s.store.CreateMessage(r.Context(), sysMsg)

	s.events.Publish("session.updated", updated)
	s.events.Publish("chat.message", sysMsg)

	writeJSON(w, http.StatusOK, map[string]any{
		"session": updated,
		"memory":  summary,
		"message": sysMsg,
	})
}

func (s *Server) generateContextHandoff(ctx context.Context, sess store.Session, prevMemory string, msgs []store.Message, workerLines []string) string {
	// Build a compact transcript excerpt (last 16 messages, bounded chars).
	start := 0
	if len(msgs) > 16 {
		start = len(msgs) - 16
	}
	var transcript strings.Builder
	for _, m := range msgs[start:] {
		c := strings.TrimSpace(m.Content)
		if c == "" {
			continue
		}
		transcript.WriteString(fmt.Sprintf("[%s] %s\n", m.Role, truncateSummary(c, 360)))
	}

	// Attempt LLM-backed concise summary when there is actual conversation/memory history and adapter is not raw shell.
	if transcript.Len() > 0 || prevMemory != "" || len(workerLines) > 0 {
		if ad, ok := s.cfgMgr.GetAdapter(sess.AdapterID); ok && adapter.EffectiveKind(ad) != "shell" {
			sumCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()

			var prompt strings.Builder
			prompt.WriteString("请将以下项目主控对话记录压缩提炼为一份不超过 500 字的简体中文交接记忆（Markdown 列表格式），包含四部分：\n")
			prompt.WriteString("1. 项目目标与当前阶段\n2. 已拍板的关键决策与文件路径\n3. 近期子 Worker / 分支状态\n4. 下一步待办\n")
			prompt.WriteString("严格要求：不要调用任何工具，直接输出提炼后的 Markdown 内容。\n\n")
			if prevMemory != "" {
				prompt.WriteString("【既有交接记忆】\n" + truncateSummary(prevMemory, 800) + "\n\n")
			}
			if len(workerLines) > 0 {
				prompt.WriteString("【最近子 Worker】\n" + strings.Join(workerLines, "\n") + "\n\n")
			}
			prompt.WriteString("【近期对话】\n" + transcript.String())

			if spec, err := adapter.BuildChatSpecWithOptions(ad, os.TempDir(), adapter.ChatOptions{
				Prompt:         prompt.String(),
				Model:          sess.Model,
				PermissionMode: "plan",
				Effort:         "low",
				DisallowedTools: []string{
					"Bash", "PowerShell", "Read", "Edit", "Write", "NotebookEdit",
					"Glob", "Grep", "Agent", "Task", "Skill", "WebFetch", "WebSearch",
				},
			}); err == nil {
				cmd := exec.CommandContext(sumCtx, spec.Executable, spec.Args...)
				cmd.Dir = spec.Cwd
				cmd.Env = spec.Env
				hideCmdWindow(cmd)
				if outBytes, runErr := cmd.Output(); runErr == nil || len(outBytes) > 0 {
					parser := chat.NewStreamParser(spec.Kind)
					var sb strings.Builder
					sc := bufio.NewScanner(strings.NewReader(string(outBytes)))
					sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
					for sc.Scan() {
						parsed := parser.ParseLine(sc.Text())
						if parsed.ReplaceText != "" {
							sb.Reset()
							sb.WriteString(parsed.ReplaceText)
						} else if parsed.TextDelta != "" {
							sb.WriteString(parsed.TextDelta)
						}
					}
					if trimmed := strings.TrimSpace(sb.String()); len([]rune(trimmed)) >= 16 {
						return trimmed
					}
				}
			}
		}
	}

	// Deterministic local fallback summary (instant, zero failure).
	var fb strings.Builder
	fb.WriteString("### 项目交接摘要（自动提取）\n")
	if prevMemory != "" {
		fb.WriteString("- 既有记忆：" + truncateSummary(prevMemory, 260) + "\n")
	}
	if len(workerLines) > 0 {
		fb.WriteString("- 近期子 Worker：\n")
		for _, wl := range workerLines {
			fb.WriteString("  " + wl + "\n")
		}
	}
	recentAdded := 0
	for i := len(msgs) - 1; i >= 0 && recentAdded < 4; i-- {
		if msgs[i].Role == "system" {
			continue
		}
		txt := truncateSummary(msgs[i].Content, 160)
		if txt == "" {
			continue
		}
		fb.WriteString(fmt.Sprintf("- [%s] %s\n", msgs[i].Role, txt))
		recentAdded++
	}
	return strings.TrimSpace(fb.String())
}

func (s *Server) handleGetLeadMemory(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("id")
	if _, err := s.store.GetRepo(r.Context(), repoID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	mem := ""
	memPath := ""
	if s.chatRun != nil {
		mem = s.chatRun.ReadLeadMemory(repoID)
		memPath = s.chatRun.LeadMemoryPath(repoID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repoId": repoID,
		"memory": mem,
		"path":   memPath,
	})
}

func (s *Server) handlePutLeadMemory(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("id")
	if _, err := s.store.GetRepo(r.Context(), repoID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var body struct {
		Memory string `json:"memory"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.chatRun != nil {
		if err := s.chatRun.WriteLeadMemory(repoID, body.Memory); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repoId": repoID,
		"memory": strings.TrimSpace(body.Memory),
	})
}
