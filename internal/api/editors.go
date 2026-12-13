package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"forktail/internal/editor"
)

// handleListEditors reports which supported external editors are installed.
func (s *Server) handleListEditors(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"editors": editor.Detect()})
}

// handleOpenEditor opens a registered repo root or worktree directory in the
// selected editor. It deliberately accepts IDs instead of raw paths so a
// request can never launch an unregistered directory.
func (s *Server) handleOpenEditor(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EditorID   string `json:"editorId"`
		RepoID     string `json:"repoId"`
		WorktreeID string `json:"worktreeId"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	editorID := strings.ToLower(strings.TrimSpace(body.EditorID))
	switch editorID {
	case editor.IDEA, editor.VSCode, editor.Explorer:
	default:
		writeError(w, http.StatusBadRequest, "不支持的编辑器")
		return
	}

	var (
		targetPath string
		targetName string
	)
	if worktreeID := strings.TrimSpace(body.WorktreeID); worktreeID != "" {
		wt, err := s.store.GetWorktree(r.Context(), worktreeID)
		if err != nil {
			writeError(w, http.StatusNotFound, "worktree not found")
			return
		}
		targetPath = wt.Path
		targetName = wt.Name
	} else if repoID := strings.TrimSpace(body.RepoID); repoID != "" {
		repo, err := s.store.GetRepo(r.Context(), repoID)
		if err != nil {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		targetPath = repo.RootPath
		targetName = repo.Name
	} else {
		writeError(w, http.StatusBadRequest, "必须指定 repoId 或 worktreeId")
		return
	}

	if err := editor.Open(editorID, targetPath); err != nil {
		name := editor.DisplayName(editorID)
		switch {
		case errors.Is(err, editor.ErrNotAvailable):
			writeError(w, http.StatusConflict, fmt.Sprintf("未检测到 %s 启动器，请先安装或加入 PATH", name))
		case errors.Is(err, editor.ErrInvalidDir):
			writeError(w, http.StatusBadRequest, "目录不存在或已被清理")
		default:
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("启动 %s 失败: %v", name, err))
		}
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"editorId": editorID,
		"path":     targetPath,
		"target":   targetName,
	})
}
