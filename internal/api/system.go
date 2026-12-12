package api

import (
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"marc/internal/config"
	"marc/internal/skills"
)

func (s *Server) handleSetDataDir(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DataDir       string `json:"dataDir"`
		MarkOnboarded bool   `json:"markOnboarded"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target := strings.TrimSpace(body.DataDir)
	if target == "" {
		target = s.cfgMgr.DataDir()
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的路径: "+err.Error())
		return
	}

	curDir := s.cfgMgr.DataDir()
	changed := !strings.EqualFold(filepath.Clean(curDir), filepath.Clean(absTarget))

	if changed {
		// Stop active chat/PTY turns cleanly before relocating SQLite and workspaces.
		if s.chatRun != nil {
			s.chatRun.StopAll()
		}
		if s.ptyMgr != nil {
			s.ptyMgr.CloseAll()
		}
	}

	newDir, err := s.cfgMgr.Relocate(absTarget, body.MarkOnboarded)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if changed {
		if err := s.store.Relocate(s.cfgMgr.DBPath()); err != nil {
			writeError(w, http.StatusInternalServerError, "迁移数据库失败: "+err.Error())
			return
		}
		if s.chatRun != nil {
			s.chatRun.SetDataDir(newDir)
		}
	}

	_ = skills.EnsureMaterialized(s.cfgMgr.SkillsDir())
	// Write portable cove-home.json next to executable (best-effort; ignore read-only test binary dirs).
	_ = config.WriteHomePointer(newDir)

	updated := s.cfgMgr.Get()
	s.events.Publish("config.updated", updated)

	writeJSON(w, http.StatusOK, map[string]any{
		"config":        updated,
		"dataDir":       s.cfgMgr.DataDir(),
		"configPath":    s.cfgMgr.ConfigPath(),
		"workspacesDir": s.cfgMgr.WorkspacesDir(),
		"relocated":     changed,
	})
}

func (s *Server) handleSystemShutdown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"shuttingDown": true})
	if s.shutdownFunc != nil {
		go func() {
			time.Sleep(150 * time.Millisecond)
			s.shutdownFunc()
		}()
	}
}
