// Package editor detects locally installed IDEs and opens registered project
// directories in them. Launching is intentionally limited to directories that
// the API handler resolved from Cove's own repo/worktree registry.
package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	IDEA     = "idea"
	VSCode   = "vscode"
	Explorer = "explorer"
)

var (
	// ErrNotAvailable means the editor is known but no launcher was detected.
	ErrNotAvailable = errors.New("editor launcher not found")
	// ErrInvalidDir means the target path is missing or not a directory.
	ErrInvalidDir = errors.New("target directory does not exist")
)

// Editor is a detected external editor exposed to the UI.
type Editor struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
	Source    string `json:"source,omitempty"`
}

// Detect returns the supported editors with their current launcher status.
func Detect() []Editor {
	ideaPath, ideaSource := detectIDEA()
	codePath, codeSource := detectVSCode()
	return []Editor{
		{ID: IDEA, Name: "IntelliJ IDEA", Available: ideaPath != "", Path: ideaPath, Source: ideaSource},
		{ID: VSCode, Name: "Visual Studio Code", Available: codePath != "", Path: codePath, Source: codeSource},
		{ID: Explorer, Name: "文件资源管理器", Available: true, Source: "system"},
	}
}

// Lookup returns one editor by id.
func Lookup(id string) (Editor, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, ed := range Detect() {
		if ed.ID == id {
			return ed, ed.Available
		}
	}
	return Editor{}, false
}

// DisplayName returns the user-facing name for a supported editor id.
func DisplayName(id string) string {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case IDEA:
		return "IntelliJ IDEA"
	case VSCode:
		return "Visual Studio Code"
	case Explorer:
		return "文件资源管理器"
	default:
		return id
	}
}

// Open launches editorID against dir. dir must already exist; callers should
// only pass paths resolved from a registered repo or worktree.
func Open(editorID, dir string) error {
	if strings.TrimSpace(dir) == "" {
		return ErrInvalidDir
	}
	target, err := filepath.Abs(filepath.Clean(dir))
	if err != nil {
		return fmt.Errorf("解析目录失败: %w", err)
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return ErrInvalidDir
	}

	switch strings.ToLower(strings.TrimSpace(editorID)) {
	case Explorer:
		return openFolder(target)
	case IDEA, VSCode:
		ed, ok := Lookup(editorID)
		if !ok {
			return ErrNotAvailable
		}
		return launch(ed.Path, target)
	default:
		return fmt.Errorf("不支持的编辑器: %s", editorID)
	}
}

func detectIDEA() (string, string) {
	candidates := collectPathLaunchers("idea64.exe", "idea.exe", "idea.cmd", "idea.bat", "idea")
	if len(candidates) > 0 {
		sort.SliceStable(candidates, func(i, j int) bool {
			return ideaLauncherScore(candidates[i]) > ideaLauncherScore(candidates[j])
		})
		return preferExecutable(candidates[0]), "PATH"
	}
	for _, pattern := range ideaSearchPatterns() {
		if p := newestGlobMatch(pattern); p != "" {
			return preferExecutable(p), "本地安装"
		}
	}
	return "", ""
}

func detectVSCode() (string, string) {
	candidates := collectPathLaunchers("code.cmd", "code.exe", "code", "code.bat")
	if len(candidates) > 0 {
		sort.SliceStable(candidates, func(i, j int) bool {
			return vsCodeLauncherScore(candidates[i]) > vsCodeLauncherScore(candidates[j])
		})
		return preferExecutable(candidates[0]), "PATH"
	}
	for _, pattern := range vscodeSearchPatterns() {
		if p := newestGlobMatch(pattern); p != "" {
			return preferExecutable(p), "本地安装"
		}
	}
	return "", ""
}

// collectPathLaunchers scans every PATH entry instead of taking the first
// LookPath hit. This matters on machines where a VS Code fork (Cursor/Qoder)
// comes before the real Microsoft VS Code in PATH.
func collectPathLaunchers(names ...string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, dir := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		dir = strings.Trim(strings.TrimSpace(dir), `"`)
		if dir == "" {
			continue
		}
		for _, name := range names {
			if runtime.GOOS == "windows" && filepath.Ext(name) == "" {
				continue
			}
			p := filepath.Join(dir, name)
			if !fileExists(p) {
				continue
			}
			abs, err := filepath.Abs(p)
			if err != nil {
				abs = p
			}
			key := strings.ToLower(abs)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, abs)
		}
	}
	return out
}

func ideaLauncherScore(p string) int {
	lower := strings.ToLower(filepath.ToSlash(p))
	score := 0
	if strings.HasSuffix(lower, "idea64.exe") {
		score += 30
	}
	if strings.HasSuffix(lower, ".exe") {
		score += 10
	}
	if strings.Contains(lower, "jetbrains") {
		score += 20
	}
	if strings.Contains(lower, "toolbox") {
		score += 10
	}
	return score
}

func vsCodeLauncherScore(p string) int {
	lower := strings.ToLower(filepath.ToSlash(p))
	score := 0
	if strings.Contains(lower, "microsoft vs code") {
		score += 100
	}
	if strings.HasSuffix(lower, "code.exe") {
		score += 20
	}
	if strings.HasSuffix(lower, ".exe") {
		score += 10
	}
	// Only prefer the Microsoft build when both are present; forks remain a
	// usable fallback on machines without the official build.
	if strings.Contains(lower, "qoder") || strings.Contains(lower, "cursor") {
		score -= 50
	}
	return score
}

func ideaSearchPatterns() []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	local := os.Getenv("LOCALAPPDATA")
	programFiles := os.Getenv("ProgramFiles")
	programFilesX86 := os.Getenv("ProgramFiles(x86)")
	var out []string
	add := func(base string, parts ...string) {
		if strings.TrimSpace(base) == "" {
			return
		}
		out = append(out, filepath.Join(append([]string{base}, parts...)...))
	}
	// JetBrains Toolbox installs channel builds under apps/IDEA-*/ch-*/bin.
	add(local, "JetBrains", "Toolbox", "apps", "IDEA-*", "ch-*", "bin", "idea64.exe")
	add(local, "JetBrains", "Toolbox", "apps", "IDEA-*", "bin", "idea64.exe")
	// Standalone installers.
	add(local, "Programs", "IntelliJ IDEA*", "bin", "idea64.exe")
	add(programFiles, "JetBrains", "IntelliJ IDEA*", "bin", "idea64.exe")
	add(programFilesX86, "JetBrains", "IntelliJ IDEA*", "bin", "idea64.exe")
	// Toolbox shell launcher as a last resort.
	add(local, "JetBrains", "Toolbox", "scripts", "idea.cmd")
	return out
}

func vscodeSearchPatterns() []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	local := os.Getenv("LOCALAPPDATA")
	programFiles := os.Getenv("ProgramFiles")
	programFilesX86 := os.Getenv("ProgramFiles(x86)")
	var out []string
	add := func(base string, parts ...string) {
		if strings.TrimSpace(base) == "" {
			return
		}
		out = append(out, filepath.Join(append([]string{base}, parts...)...))
	}
	add(local, "Programs", "Microsoft VS Code", "Code.exe")
	add(local, "Programs", "Microsoft VS Code", "bin", "code.cmd")
	add(programFiles, "Microsoft VS Code", "Code.exe")
	add(programFiles, "Microsoft VS Code", "bin", "code.cmd")
	add(programFilesX86, "Microsoft VS Code", "Code.exe")
	return out
}

// preferExecutable upgrades code.cmd-style shims to their adjacent GUI exe so
// launching never flashes a console window.
func preferExecutable(p string) string {
	ext := strings.ToLower(filepath.Ext(p))
	if ext != ".cmd" && ext != ".bat" {
		return p
	}
	dir := filepath.Dir(p)
	for _, rel := range []string{
		filepath.Join("..", "Code.exe"),
		filepath.Join("..", "Code - Insiders.exe"),
		"idea64.exe",
		"idea.exe",
	} {
		candidate := filepath.Clean(filepath.Join(dir, rel))
		if fileExists(candidate) {
			return candidate
		}
	}
	return p
}

func newestGlobMatch(pattern string) string {
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return ""
	}
	type match struct {
		path    string
		modTime time.Time
	}
	found := make([]match, 0, len(matches))
	for _, m := range matches {
		info, statErr := os.Stat(m)
		if statErr != nil || info.IsDir() {
			continue
		}
		found = append(found, match{path: m, modTime: info.ModTime()})
	}
	if len(found) == 0 {
		return ""
	}
	sort.Slice(found, func(i, j int) bool {
		if !found[i].modTime.Equal(found[j].modTime) {
			return found[i].modTime.After(found[j].modTime)
		}
		return strings.ToLower(found[i].path) > strings.ToLower(found[j].path)
	})
	return found[0].path
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
