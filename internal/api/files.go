package api

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxFileSearchResults = 50
	maxFileWalkEntries   = 8000
	maxFilePreviewBytes  = 256 * 1024 // 256 KB
)

var skippedWorkspaceDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"dist":         true,
	"target":       true,
	"vendor":       true,
	".vite":        true,
	"data":         true,
}

// WorkspaceFileEntry describes a single file matched by workspace search.
type WorkspaceFileEntry struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	Ext  string `json:"ext"`
}

// WorkspaceFileContent holds the safely-read contents of a workspace file for preview.
type WorkspaceFileContent struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Ext       string `json:"ext"`
	Size      int64  `json:"size"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated"`
	Binary    bool   `json:"binary"`
}

// safeResolveWorkspaceFile verifies relPath stays strictly inside rootDir (including symlink escape check).
func safeResolveWorkspaceFile(rootDir, relPath string) (absPath string, cleanRel string, err error) {
	raw := strings.TrimSpace(relPath)
	if raw == "" {
		return "", "", errors.New("path is required")
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", "", errors.New("invalid path")
	}
	// Normalize slashes and reject absolute paths or drive-letter prefixes (e.g. C:\...)
	norm := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(norm, "/") || filepath.IsAbs(raw) || (len(norm) >= 2 && norm[1] == ':') {
		return "", "", errors.New("absolute paths are not allowed")
	}

	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", "", err
	}
	joined := filepath.Clean(filepath.Join(absRoot, filepath.FromSlash(norm)))
	rel, err := filepath.Rel(absRoot, joined)
	if err != nil {
		return "", "", err
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", errors.New("path escapes workspace directory")
	}

	// Also verify resolved symlinks stay inside resolved root when possible.
	if evalRoot, errR := filepath.EvalSymlinks(absRoot); errR == nil {
		if evalTarget, errT := filepath.EvalSymlinks(joined); errT == nil {
			evalRel, errRel := filepath.Rel(evalRoot, evalTarget)
			if errRel != nil || evalRel == ".." || strings.HasPrefix(evalRel, ".."+string(filepath.Separator)) || filepath.IsAbs(evalRel) {
				return "", "", errors.New("path escapes workspace directory via symlink")
			}
		}
	}

	return joined, filepath.ToSlash(rel), nil
}

// searchWorkspaceFiles walks rootDir skipping heavy/VCS directories and returns up to maxResults matching files.
func searchWorkspaceFiles(rootDir, query string, maxResults int) ([]WorkspaceFileEntry, error) {
	if maxResults <= 0 {
		maxResults = maxFileSearchResults
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absRoot)
	if err != nil || !info.IsDir() {
		return []WorkspaceFileEntry{}, nil
	}

	q := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(query, "\\", "/")))

	type scoredEntry struct {
		entry WorkspaceFileEntry
		score int
		depth int
	}

	matches := make([]scoredEntry, 0, maxResults*2)
	visited := 0

	_ = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if path == absRoot {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if skippedWorkspaceDirs[strings.ToLower(name)] {
				return filepath.SkipDir
			}
			return nil
		}

		visited++
		if visited > maxFileWalkEntries {
			return fs.SkipAll
		}

		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		depth := strings.Count(relSlash, "/")

		score := 0
		if q != "" {
			s, ok := matchFileScore(relSlash, name, q)
			if !ok {
				return nil
			}
			score = s
		}

		var size int64
		if fi, err := d.Info(); err == nil {
			size = fi.Size()
		}

		matches = append(matches, scoredEntry{
			entry: WorkspaceFileEntry{
				Path: relSlash,
				Name: name,
				Size: size,
				Ext:  strings.ToLower(filepath.Ext(name)),
			},
			score: score,
			depth: depth,
		})
		return nil
	})

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		if matches[i].depth != matches[j].depth {
			return matches[i].depth < matches[j].depth
		}
		return strings.ToLower(matches[i].entry.Path) < strings.ToLower(matches[j].entry.Path)
	})

	if len(matches) > maxResults {
		matches = matches[:maxResults]
	}
	out := make([]WorkspaceFileEntry, len(matches))
	for i, m := range matches {
		out[i] = m.entry
	}
	return out, nil
}

// matchFileScore returns a positive rank score for substring or fuzzy subsequence matches.
func matchFileScore(relPath, baseName, qLower string) (int, bool) {
	pathLower := strings.ToLower(relPath)
	baseLower := strings.ToLower(baseName)

	if baseLower == qLower || pathLower == qLower {
		return 1000, true
	}
	if strings.HasPrefix(baseLower, qLower) {
		return 800 - len(baseLower), true
	}
	if strings.HasPrefix(pathLower, qLower) {
		return 700 - len(pathLower), true
	}
	if idx := strings.Index(baseLower, qLower); idx >= 0 {
		return 600 - idx*2 - len(baseLower), true
	}
	if idx := strings.Index(pathLower, qLower); idx >= 0 {
		return 450 - idx - len(pathLower), true
	}
	// Fuzzy subsequence match across pathLower
	qi := 0
	qRunes := []rune(qLower)
	consecutive := 0
	bonus := 0
	for _, r := range pathLower {
		if qi < len(qRunes) && r == qRunes[qi] {
			qi++
			consecutive++
			bonus += consecutive * 4
		} else {
			consecutive = 0
		}
	}
	if qi == len(qRunes) {
		return 100 + bonus - len(pathLower), true
	}
	return 0, false
}

// readWorkspaceFile reads a workspace file safely up to maxFilePreviewBytes.
func readWorkspaceFile(rootDir, relPath string) (WorkspaceFileContent, error) {
	absPath, cleanRel, err := safeResolveWorkspaceFile(rootDir, relPath)
	if err != nil {
		return WorkspaceFileContent{}, err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return WorkspaceFileContent{}, err
	}
	if info.IsDir() {
		return WorkspaceFileContent{}, errors.New("path is a directory")
	}

	f, err := os.Open(absPath)
	if err != nil {
		return WorkspaceFileContent{}, err
	}
	defer f.Close()

	limited := io.LimitReader(f, maxFilePreviewBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return WorkspaceFileContent{}, err
	}
	truncated := len(raw) > maxFilePreviewBytes
	if truncated {
		raw = raw[:maxFilePreviewBytes]
	}

	isBinary := bytes.IndexByte(raw, 0) >= 0
	content := ""
	if !isBinary {
		content = string(raw)
	}

	name := filepath.Base(cleanRel)
	return WorkspaceFileContent{
		Path:      cleanRel,
		Name:      name,
		Ext:       strings.ToLower(filepath.Ext(name)),
		Size:      info.Size(),
		Content:   content,
		Truncated: truncated,
		Binary:    isBinary,
	}, nil
}

func (s *Server) handleWorktreeFiles(w http.ResponseWriter, r *http.Request) {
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
	q := r.URL.Query().Get("q")
	files, err := searchWorkspaceFiles(wt.Path, q, maxFileSearchResults)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleWorktreeFile(w http.ResponseWriter, r *http.Request) {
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
	relPath := r.URL.Query().Get("path")
	fileRes, err := readWorkspaceFile(wt.Path, relPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, fileRes)
}

func (s *Server) handleRepoFiles(w http.ResponseWriter, r *http.Request) {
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
	q := r.URL.Query().Get("q")
	files, err := searchWorkspaceFiles(repo.RootPath, q, maxFileSearchResults)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleRepoFile(w http.ResponseWriter, r *http.Request) {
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
	relPath := r.URL.Query().Get("path")
	fileRes, err := readWorkspaceFile(repo.RootPath, relPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, fileRes)
}
