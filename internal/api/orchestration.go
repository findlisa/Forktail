package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"cove/internal/chat"
	"cove/internal/config"
	"cove/internal/git"
	"cove/internal/store"
)

// WorkerSummary aggregates live session, worktree, git diff stats, and latest output for a sub-worker.
type WorkerSummary struct {
	Session       store.Session  `json:"session"`
	Worktree      store.Worktree `json:"worktree"`
	Status        string         `json:"status"`
	Branch        string         `json:"branch"`
	ChangedFiles  int            `json:"changedFiles"`
	Additions     int            `json:"additions"`
	Deletions     int            `json:"deletions"`
	LatestSummary string         `json:"latestSummary"`
}

func (s *Server) resolveAdapterForLead(preferredID string) (config.AdapterConfig, bool) {
	if id := strings.TrimSpace(preferredID); id != "" {
		if ad, ok := s.cfgMgr.GetAdapter(id); ok {
			return ad, true
		}
	}
	for _, fallback := range []string{"claude-deepseek", "claude", "trae", "codex", "gemini", "shell"} {
		if ad, ok := s.cfgMgr.GetAdapter(fallback); ok {
			return ad, true
		}
	}
	return config.AdapterConfig{}, false
}

func (s *Server) handlePatchRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		LeadAdapterID *string `json:"leadAdapterId"`
		LeadModel     *string `json:"leadModel"`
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

	// Ensure internal lead worktree anchored to repo.RootPath exists.
	leadWt, err := s.store.FindLeadWorktree(r.Context(), repo.ID)
	if errors.Is(err, sql.ErrNoRows) {
		leadWt = store.Worktree{
			ID:        "wt_lead_" + repo.ID,
			RepoID:    repo.ID,
			Name:      "主控 Agent",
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
		if strings.TrimSpace(body.AdapterID) != "" && ad.ID != existingSess.AdapterID {
			aID := ad.ID
			emptyCLI := ""
			patch.AdapterID = &aID
			patch.CLISession = &emptyCLI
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
			// Upgrade legacy acceptEdits Lead sessions to bypassPermissions so Bash can invoke `cove worker ...`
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
		// Default Lead sessions to bypassPermissions so running `$COVE_EXE worker ...` is never blocked.
		permMode = "bypassPermissions"
	}

	sessID := "sess_lead_" + uuid.NewString()[:10]
	now := time.Now().UnixMilli()
	leadSess := store.Session{
		ID:             sessID,
		WorktreeID:     leadWt.ID,
		AdapterID:      ad.ID,
		Title:          "主控 Agent",
		Status:         "idle",
		Mode:           "chat",
		Model:          model,
		PermissionMode: permMode,
		Effort:         "medium",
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
		parentSess = &ps
		if repoID == "" {
			if pwt, err := s.store.GetWorktree(r.Context(), ps.WorktreeID); err == nil {
				repoID = pwt.RepoID
			}
		}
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
		branch = "cove/" + slug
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

	adapterID := strings.TrimSpace(body.AdapterID)
	if adapterID == "" && parentSess != nil {
		adapterID = parentSess.AdapterID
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

	model := strings.TrimSpace(body.Model)
	if model == "" && parentSess != nil && parentSess.AdapterID == ad.ID {
		model = parentSess.Model
	}
	if model == "" {
		model = ad.DefaultModel
	}

	permMode := strings.TrimSpace(body.PermissionMode)
	if !store.IsValidPermissionMode(permMode) {
		cfgPerm := s.cfgMgr.Get().DefaultPermissionMode
		if store.IsValidPermissionMode(cfgPerm) {
			permMode = cfgPerm
		} else if parentSess != nil && store.IsValidPermissionMode(parentSess.PermissionMode) {
			permMode = parentSess.PermissionMode
		} else {
			permMode = "bypassPermissions"
		}
	}
	effort := strings.TrimSpace(body.Effort)
	if !store.IsValidEffort(effort) {
		effort = "medium"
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
		if changes, err := s.gitMgr.ListChanges(r.Context(), wt.Path); err == nil {
			changedFiles = len(changes)
			for _, ch := range changes {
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
			Session:       sess,
			Worktree:      wt,
			Status:        sess.Status,
			Branch:        wt.Branch,
			ChangedFiles:  changedFiles,
			Additions:     additions,
			Deletions:     deletions,
			LatestSummary: latestSummary,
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

func (s *Server) handleSendWorker(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionId")
	var body struct {
		Prompt         string `json:"prompt"`
		Model          string `json:"model"`
		PermissionMode string `json:"permissionMode"`
		Effort         string `json:"effort"`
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
