package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"cove/internal/store"
)

// DirEntry describes a subdirectory or drive returned by GET /api/fs/list.
type DirEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsGit bool   `json:"isGit"`
}

func (s *Server) handleListFS(w http.ResponseWriter, r *http.Request) {
	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if rawPath == "" {
		if runtime.GOOS == "windows" {
			drives := listWindowsDrives()
			writeJSON(w, http.StatusOK, map[string]any{
				"path":    "",
				"parent":  "",
				"entries": drives,
			})
			return
		}
		rawPath = "/"
	}

	clean := filepath.Clean(rawPath)
	// Ensure bare drive letter like "D:" becomes "D:\" on Windows.
	if runtime.GOOS == "windows" && len(clean) == 2 && clean[1] == ':' {
		clean += `\`
	}

	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("目录不存在或无法访问: %s", clean))
		return
	}

	rawEntries, err := os.ReadDir(clean)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("无法读取目录: %v", err))
		return
	}

	entries := make([]DirEntry, 0, len(rawEntries))
	for _, de := range rawEntries {
		if !de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
			continue
		}
		full := filepath.Join(clean, name)
		_, gitErr := os.Stat(filepath.Join(full, ".git"))
		entries = append(entries, DirEntry{
			Name:  name,
			Path:  full,
			IsGit: gitErr == nil,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsGit != entries[j].IsGit {
			return entries[i].IsGit
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := filepath.Dir(clean)
	if parent == clean {
		if runtime.GOOS == "windows" {
			parent = ""
		}
	}

	_, curGitErr := os.Stat(filepath.Join(clean, ".git"))
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    clean,
		"parent":  parent,
		"isGit":   curGitErr == nil,
		"entries": entries,
	})
}

func listWindowsDrives() []DirEntry {
	out := []DirEntry{}
	for c := 'C'; c <= 'Z'; c++ {
		p := fmt.Sprintf("%c:\\", c)
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			out = append(out, DirEntry{
				Name: fmt.Sprintf("%c:", c),
				Path: p,
			})
		}
	}
	return out
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "windows" {
		writeError(w, http.StatusNotImplemented, "native folder picker is only supported on Windows")
		return
	}

	var body struct {
		InitialPath string `json:"initialPath"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeJSON(w, r, &body)
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	// Use Windows Shell Application BrowseForFolder or WinForms FolderBrowserDialog in STA mode
	// with a TopMost owner form so the dialog always appears in front of the browser window.
	psScript := `
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
[System.Windows.Forms.Application]::EnableVisualStyles()
$owner = New-Object System.Windows.Forms.Form
$owner.TopMost = $true
$owner.StartPosition = 'CenterScreen'
$owner.Width = 1
$owner.Height = 1
$owner.ShowInTaskbar = $false
$owner.Opacity = 0
$owner.Show()
$owner.Activate()
$dlg = New-Object System.Windows.Forms.FolderBrowserDialog
$dlg.Description = '选择本地 Git 项目根目录'
$dlg.UseDescriptionForTitle = $true
$dlg.ShowNewFolderButton = $false
if ($env:COVE_PICK_INIT -and (Test-Path -LiteralPath $env:COVE_PICK_INIT)) {
  $dlg.SelectedPath = $env:COVE_PICK_INIT
}
$res = $dlg.ShowDialog($owner)
$owner.Close()
$owner.Dispose()
if ($res -eq [System.Windows.Forms.DialogResult]::OK -and $dlg.SelectedPath) {
  [Console]::Write($dlg.SelectedPath)
}
`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command", psScript)
	cmd.Env = append(os.Environ(), "COVE_PICK_INIT="+strings.TrimSpace(body.InitialPath))
	hideCmdWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			writeJSON(w, http.StatusOK, map[string]any{"path": "", "cancelled": true})
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("无法打开系统文件夹选择窗口: %v", err))
		return
	}
	picked := strings.TrimSpace(string(out))
	if picked == "" {
		writeJSON(w, http.StatusOK, map[string]any{"path": "", "cancelled": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": filepath.Clean(picked), "cancelled": false})
}

// WorkspaceCleanupItem summarizes a single removable worktree under a repo.
type WorkspaceCleanupItem struct {
	Worktree     store.Worktree `json:"worktree"`
	Status       string         `json:"status"` // running | waiting | idle
	ChangedFiles int            `json:"changedFiles"`
	Additions    int            `json:"additions"`
	Deletions    int            `json:"deletions"`
	ExistsOnDisk bool           `json:"existsOnDisk"`
	SessionCount int            `json:"sessionCount"`
}

func (s *Server) handleRepoWorkspaceSummary(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("id")
	if _, err := s.store.GetRepo(r.Context(), repoID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	wts, err := s.store.ListWorktrees(r.Context(), repoID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	items := make([]WorkspaceCleanupItem, 0, len(wts))
	for _, wt := range wts {
		if wt.IsLead {
			continue
		}
		sessions, _ := s.store.ListSessions(r.Context(), wt.ID)
		status := "idle"
		for _, sess := range sessions {
			if sess.Status == "waiting" {
				status = "waiting"
				break
			}
			if sess.Status == "running" || sess.Status == "starting" {
				status = "running"
			}
		}
		_, statErr := os.Stat(wt.Path)
		exists := statErr == nil
		changed, add, del := 0, 0, 0
		if exists && s.gitMgr != nil {
			if changes, cErr := s.gitMgr.ListChanges(r.Context(), wt.Path); cErr == nil {
				changed = len(changes)
				for _, ch := range changes {
					add += ch.Additions
					del += ch.Deletions
				}
			}
		}
		items = append(items, WorkspaceCleanupItem{
			Worktree:     wt,
			Status:       status,
			ChangedFiles: changed,
			Additions:    add,
			Deletions:    del,
			ExistsOnDisk: exists,
			SessionCount: len(sessions),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"worktrees": items})
}

func (s *Server) handleCleanupRepoWorkspaces(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("id")
	repo, err := s.store.GetRepo(r.Context(), repoID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var body struct {
		WorktreeIDs []string `json:"worktreeIds"`
		Force       bool     `json:"force"`
		PruneOnly   bool     `json:"pruneOnly"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	deletedIDs := []string{}
	failed := []map[string]string{}

	if !body.PruneOnly {
		idSet := make(map[string]bool, len(body.WorktreeIDs))
		for _, id := range body.WorktreeIDs {
			idSet[strings.TrimSpace(id)] = true
		}

		wts, err := s.store.ListWorktrees(r.Context(), repoID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, wt := range wts {
			if wt.IsLead {
				continue
			}
			if len(idSet) > 0 && !idSet[wt.ID] {
				continue
			}
			s.stopWorktreeSessions(r.Context(), wt.ID)
			if s.gitMgr != nil {
				if rmErr := s.gitMgr.RemoveWorktree(r.Context(), repo.RootPath, wt.Path, body.Force); rmErr != nil {
					failed = append(failed, map[string]string{
						"id":    wt.ID,
						"name":  wt.Name,
						"error": rmErr.Error(),
					})
					continue
				}
			}
			if delErr := s.store.DeleteWorktree(r.Context(), wt.ID); delErr != nil {
				failed = append(failed, map[string]string{
					"id":    wt.ID,
					"name":  wt.Name,
					"error": delErr.Error(),
				})
				continue
			}
			deletedIDs = append(deletedIDs, wt.ID)
			s.events.Publish("worktree.deleted", map[string]any{"id": wt.ID, "repoId": wt.RepoID})
		}
	}

	// Always prune stale git worktree administrative metadata on the repo.
	if s.gitMgr != nil {
		_ = s.gitMgr.PruneWorktrees(r.Context(), repo.RootPath)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"deletedIds": deletedIDs,
		"failed":     failed,
		"pruned":     true,
	})
}
