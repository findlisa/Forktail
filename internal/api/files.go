package api

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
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
	Path           string `json:"path"`
	Name           string `json:"name"`
	Ext            string `json:"ext"`
	Size           int64  `json:"size"`
	Content        string `json:"content"`
	Truncated      bool   `json:"truncated"`
	Binary         bool   `json:"binary"`
	SourceWorktree string `json:"sourceWorktree,omitempty"`
	SourceBranch   string `json:"sourceBranch,omitempty"`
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
	rawPath := r.URL.Query().Get("path")
	fileRes, err := readWorkspaceFileFlexible(wt.Path, rawPath)
	if err != nil {
		// Fallback to repo root or sibling/unregistered worktrees of the same repo
		// if a Lead/worker cited another worktree's file or bare filename.
		if repo, rErr := s.store.GetRepo(r.Context(), wt.RepoID); rErr == nil {
			if fallbackRes, fErr := s.readRepoOrWorktreeFile(r, repo.ID, repo.Name, repo.RootPath, rawPath, wt.ID); fErr == nil {
				writeJSON(w, http.StatusOK, fallbackRes)
				return
			}
		}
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
	rawPath := r.URL.Query().Get("path")
	preferWtID := strings.TrimSpace(r.URL.Query().Get("worktreeId"))
	fileRes, err := s.readRepoOrWorktreeFile(r, repo.ID, repo.Name, repo.RootPath, rawPath, preferWtID)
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

var (
	trailingLineAnchorRe = regexp.MustCompile(`(?:#L\d+(?:-L?\d+)?|:\d+(?::\d+)?)$`)
)

// sanitizeRequestedFilePath normalizes AI-emitted file references (stripping quotes, line anchors,
// Git Bash /d/... drive prefixes, and leading ./).
func sanitizeRequestedFilePath(rawPath string) string {
	s := strings.TrimSpace(rawPath)
	s = strings.Trim(s, "`\"'<>()")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Strip line anchors like foo.md#L12-L30 or foo.md:42:3 (preserving drive letter like D:\foo.md).
	if loc := trailingLineAnchorRe.FindStringIndex(s); loc != nil && loc[0] > 2 {
		s = s[:loc[0]]
	}
	s = strings.ReplaceAll(s, "\\", "/")
	// Convert Git Bash / MSYS style paths (/d/code/... -> D:/code/...)
	if len(s) >= 3 && s[0] == '/' && ((s[1] >= 'a' && s[1] <= 'z') || (s[1] >= 'A' && s[1] <= 'Z')) && s[2] == '/' {
		s = strings.ToUpper(s[1:2]) + ":" + s[2:]
	}
	s = strings.TrimPrefix(s, "./")
	return s
}

func isAbsLikePath(norm string) bool {
	if norm == "" {
		return false
	}
	return strings.HasPrefix(norm, "/") || filepath.IsAbs(norm) || (len(norm) >= 2 && norm[1] == ':')
}

// readWorkspaceFileFlexible supports both safe relative paths AND absolute paths that strictly
// resolve inside rootDir (converting them to a validated relative path).
func readWorkspaceFileFlexible(rootDir, rawPath string) (WorkspaceFileContent, error) {
	norm := sanitizeRequestedFilePath(rawPath)
	if norm == "" {
		return WorkspaceFileContent{}, errors.New("path is required")
	}
	if isAbsLikePath(norm) {
		absRoot, err := filepath.Abs(rootDir)
		if err != nil {
			return WorkspaceFileContent{}, err
		}
		absTarget, err := filepath.Abs(filepath.FromSlash(norm))
		if err != nil {
			return WorkspaceFileContent{}, err
		}
		rel, err := filepath.Rel(absRoot, absTarget)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return WorkspaceFileContent{}, errors.New("path escapes workspace directory")
		}
		return readWorkspaceFile(rootDir, filepath.ToSlash(rel))
	}
	return readWorkspaceFile(rootDir, norm)
}

type worktreeCandidate struct {
	id     string
	name   string
	branch string
	path   string
	at     int64
}

// findFileBySuffixOrBasename walks rootDir (skipping heavy/VCS dirs) looking for a file whose
// normalized relative path ends with "/"+target or whose basename equals target.
func findFileBySuffixOrBasename(rootDir, target string) (string, time.Time, bool) {
	cleanTarget := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(target), "\\", "/"), "/"))
	if cleanTarget == "" || strings.Contains(cleanTarget, "..") {
		return "", time.Time{}, false
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", time.Time{}, false
	}
	info, err := os.Stat(absRoot)
	if err != nil || !info.IsDir() {
		return "", time.Time{}, false
	}

	hasSlash := strings.Contains(cleanTarget, "/")
	bestRel := ""
	bestScore := -1
	var bestMod time.Time
	visited := 0

	_ = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || path == absRoot {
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
		relLower := strings.ToLower(relSlash)

		score := -1
		if relLower == cleanTarget {
			score = 100
		} else if hasSlash && strings.HasSuffix(relLower, "/"+cleanTarget) {
			score = 80
		} else if !hasSlash && strings.EqualFold(name, cleanTarget) {
			score = 60
		}
		if score < 0 {
			return nil
		}
		var mod time.Time
		if fi, err := d.Info(); err == nil {
			mod = fi.ModTime()
		}
		if score > bestScore || (score == bestScore && mod.After(bestMod)) {
			bestScore = score
			bestRel = relSlash
			bestMod = mod
		}
		return nil
	})
	if bestRel == "" {
		return "", time.Time{}, false
	}
	return bestRel, bestMod, true
}

func (s *Server) collectWorktreeCandidates(ctx context.Context, repoID, repoRoot string) []worktreeCandidate {
	wts, _ := s.store.ListWorktrees(ctx, repoID)
	absRepoRoot, _ := filepath.Abs(repoRoot)

	seenPaths := map[string]bool{}
	if absRepoRoot != "" {
		seenPaths[strings.ToLower(filepath.Clean(absRepoRoot))] = true
	}

	childWts := make([]worktreeCandidate, 0, len(wts)+4)
	for _, wt := range wts {
		if wt.IsLead {
			continue
		}
		cleanP := filepath.Clean(wt.Path)
		seenPaths[strings.ToLower(cleanP)] = true
		childWts = append(childWts, worktreeCandidate{
			id:     wt.ID,
			name:   wt.Name,
			branch: wt.Branch,
			path:   cleanP,
			at:     wt.CreatedAt,
		})
	}

	// Also discover unregistered git worktrees (e.g. created directly by a worker via `git worktree add`).
	if s.gitMgr != nil && strings.TrimSpace(repoRoot) != "" {
		if gitWts, err := s.gitMgr.ListGitWorktrees(ctx, repoRoot); err == nil {
			for _, gw := range gitWts {
				cleanP := filepath.Clean(gw.Path)
				key := strings.ToLower(cleanP)
				if seenPaths[key] {
					continue
				}
				seenPaths[key] = true
				var ts int64
				if fi, statErr := os.Stat(cleanP); statErr == nil {
					ts = fi.ModTime().UnixMilli()
				}
				name := filepath.Base(cleanP)
				childWts = append(childWts, worktreeCandidate{
					id:     "",
					name:   name,
					branch: gw.Branch,
					path:   cleanP,
					at:     ts,
				})
			}
		}
	}

	sort.Slice(childWts, func(i, j int) bool {
		return childWts[i].at > childWts[j].at
	})
	return childWts
}

// readRepoOrWorktreeFile resolves a file path for Lead/repo previews across:
// 1) preferred worktree (if specified via ?worktreeId=..., exact or suffix/basename match),
// 2) exact absolute-path containment inside any worktree (SQLite + `git worktree list`) or repoRoot,
// 3) leading-slash / worktree-name / repo-name / branch prefix normalization,
// 4) exact relative match in repoRoot and all child worktrees,
// 5) suffix / bare-filename search across child worktrees and repoRoot (e.g. `立项报告.md` -> `docs/.../立项报告.md`),
// 6) committed Git branch ref fallback (`git show <branch>:<path>`).
func (s *Server) readRepoOrWorktreeFile(r *http.Request, repoID, repoName, repoRoot, rawPath, preferWtID string) (WorkspaceFileContent, error) {
	norm := sanitizeRequestedFilePath(rawPath)
	if norm == "" {
		return WorkspaceFileContent{}, errors.New("path is required")
	}

	childWts := s.collectWorktreeCandidates(r.Context(), repoID, repoRoot)

	// 1. If a specific sub-worker worktreeId hint was passed, try it first (exact, then suffix/basename).
	if preferWtID != "" {
		for _, cw := range childWts {
			if cw.id == preferWtID {
				if res, err := readWorkspaceFileFlexible(cw.path, norm); err == nil {
					res.SourceWorktree = cw.name
					res.SourceBranch = cw.branch
					return res, nil
				}
				if !isAbsLikePath(norm) {
					if rel, _, ok := findFileBySuffixOrBasename(cw.path, norm); ok {
						if res, err := readWorkspaceFile(cw.path, rel); err == nil {
							res.SourceWorktree = cw.name
							res.SourceBranch = cw.branch
							return res, nil
						}
					}
				}
			}
		}
	}

	// 2. If norm is an absolute path (including converted /d/...), check every worktree and repoRoot.
	hadLeadingSlash := false
	if isAbsLikePath(norm) {
		for _, cw := range childWts {
			if res, err := readWorkspaceFileFlexible(cw.path, norm); err == nil {
				res.SourceWorktree = cw.name
				res.SourceBranch = cw.branch
				return res, nil
			}
		}
		if res, err := readWorkspaceFileFlexible(repoRoot, norm); err == nil {
			return res, nil
		}
		// If the AI wrote a repo-root-relative path with a leading slash (e.g. "/docs/foo.md"),
		// retry it as a clean relative path; if it still doesn't exist, report escape error.
		if strings.HasPrefix(norm, "/") && !(len(norm) >= 2 && norm[1] == ':') {
			hadLeadingSlash = true
			norm = strings.TrimLeft(norm, "/")
			if norm == "" {
				return WorkspaceFileContent{}, errors.New("absolute paths are not allowed")
			}
		} else {
			return WorkspaceFileContent{}, errors.New("path escapes workspace directory")
		}
	}

	// 3. Try stripping `<worktreeName>/`, `<basename(wt.Path)>/`, `<branch>/`, or `<repoName>/` prefixes.
	for _, cw := range childWts {
		for _, prefix := range []string{cw.name, filepath.Base(cw.path), cw.branch} {
			if prefix == "" {
				continue
			}
			if strings.HasPrefix(strings.ToLower(norm), strings.ToLower(prefix)+"/") {
				trimmed := norm[len(prefix)+1:]
				if res, err := readWorkspaceFile(cw.path, trimmed); err == nil {
					res.SourceWorktree = cw.name
					res.SourceBranch = cw.branch
					return res, nil
				}
			}
		}
	}
	if rn := strings.TrimSpace(repoName); rn != "" && strings.HasPrefix(strings.ToLower(norm), strings.ToLower(rn)+"/") {
		trimmed := norm[len(rn)+1:]
		if res, err := readWorkspaceFile(repoRoot, trimmed); err == nil {
			return res, nil
		}
		for _, cw := range childWts {
			if res, err := readWorkspaceFile(cw.path, trimmed); err == nil {
				res.SourceWorktree = cw.name
				res.SourceBranch = cw.branch
				return res, nil
			}
		}
	}

	// 4. Try exact relative path in main repo root, then all child/unregistered worktrees.
	res, rootErr := readWorkspaceFile(repoRoot, norm)
	if rootErr == nil {
		return res, nil
	}
	if !errors.Is(rootErr, os.ErrNotExist) {
		return WorkspaceFileContent{}, rootErr
	}

	for _, cw := range childWts {
		if res, err := readWorkspaceFile(cw.path, norm); err == nil {
			res.SourceWorktree = cw.name
			res.SourceBranch = cw.branch
			return res, nil
		}
	}

	// 5. Bare-filename / partial-suffix search fallback (e.g. `立项报告.md` -> `docs/execution-engine/立项报告.md`).
	type suffixHit struct {
		rootDir string
		relPath string
		wtName  string
		branch  string
		modTime time.Time
	}
	var bestHit *suffixHit
	considerHit := func(rootDir, wtName, branch string) {
		rel, mod, ok := findFileBySuffixOrBasename(rootDir, norm)
		if !ok {
			return
		}
		if bestHit == nil || mod.After(bestHit.modTime) {
			bestHit = &suffixHit{
				rootDir: rootDir,
				relPath: rel,
				wtName:  wtName,
				branch:  branch,
				modTime: mod,
			}
		}
	}
	for _, cw := range childWts {
		considerHit(cw.path, cw.name, cw.branch)
	}
	considerHit(repoRoot, "", "")
	if bestHit != nil {
		if res, err := readWorkspaceFile(bestHit.rootDir, bestHit.relPath); err == nil {
			res.SourceWorktree = bestHit.wtName
			res.SourceBranch = bestHit.branch
			return res, nil
		}
	}

	// 6. Git branch ref fallback (when a worker committed to a branch and the worktree was later cleaned up).
	if s.gitMgr != nil {
		if res, ok := s.readFileFromGitBranches(r.Context(), repoRoot, norm); ok {
			return res, nil
		}
	}

	if hadLeadingSlash {
		return WorkspaceFileContent{}, errors.New("absolute paths are not allowed")
	}
	return WorkspaceFileContent{}, os.ErrNotExist
}

func (s *Server) readFileFromGitBranches(ctx context.Context, repoRoot, normRel string) (WorkspaceFileContent, bool) {
	branches, err := s.gitMgr.ListBranches(ctx, repoRoot)
	if err != nil || len(branches) == 0 {
		return WorkspaceFileContent{}, false
	}
	// Prioritize current and legacy product branches, then feature branches.
	sort.SliceStable(branches, func(i, j int) bool {
		score := func(b string) int {
			switch {
			case strings.HasPrefix(b, "marc/") || strings.HasPrefix(b, "cove/"):
				return 0
			case strings.HasPrefix(b, "feature/") || strings.HasPrefix(b, "feat/"):
				return 1
			default:
				return 2
			}
		}
		return score(branches[i]) < score(branches[j])
	})
	limit := len(branches)
	if limit > 15 {
		limit = 15
	}
	lowerTarget := strings.ToLower(normRel)
	hasSlash := strings.Contains(lowerTarget, "/")

	for _, br := range branches[:limit] {
		targetPath := normRel
		data, err := s.gitMgr.ShowFileAtRef(ctx, repoRoot, br, targetPath)
		if err != nil {
			// Try basename / suffix match in the branch tree.
			files, lErr := s.gitMgr.ListFilesAtRef(ctx, repoRoot, br)
			if lErr != nil {
				continue
			}
			matched := ""
			for _, f := range files {
				fl := strings.ToLower(f)
				if fl == lowerTarget || (hasSlash && strings.HasSuffix(fl, "/"+lowerTarget)) || (!hasSlash && strings.EqualFold(filepath.Base(f), normRel)) {
					matched = f
					break
				}
			}
			if matched == "" {
				continue
			}
			data, err = s.gitMgr.ShowFileAtRef(ctx, repoRoot, br, matched)
			if err != nil {
				continue
			}
			targetPath = matched
		}
		totalSize := int64(len(data))
		truncated := false
		if len(data) > maxFilePreviewBytes {
			data = data[:maxFilePreviewBytes]
			truncated = true
		}
		isBinary := bytes.IndexByte(data, 0) >= 0
		content := ""
		if !isBinary {
			content = string(data)
		}
		name := filepath.Base(targetPath)
		return WorkspaceFileContent{
			Path:           targetPath,
			Name:           name,
			Ext:            strings.ToLower(filepath.Ext(name)),
			Size:           totalSize,
			Content:        content,
			Truncated:      truncated,
			Binary:         isBinary,
			SourceWorktree: "分支 " + br,
			SourceBranch:   br,
		}, true
	}
	return WorkspaceFileContent{}, false
}
