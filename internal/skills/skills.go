package skills

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

//go:embed builtin/*.md
var builtinFS embed.FS

// Skill represents one modular Agent Skill following the open SKILL.md progressive-disclosure standard
// shared by Claude Code (anthropics/skills), Zhipu (zai-org/GLM-skills), and Google Antigravity.
type Skill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Source      string   `json:"source"`   // claude-code | zhipu-glm | antigravity | cove | custom
	Category    string   `json:"category"` // engineering | review | docs | architecture | orchestration | security
	Roles       []string `json:"roles"`    // lead | worker
	Builtin     bool     `json:"builtin"`
	Customized  bool     `json:"customized,omitempty"`
	Enabled     bool     `json:"enabled"`
	FilePath    string   `json:"filePath"`
	Content     string   `json:"content"`
}

// PromptTemplate describes a reusable system prompt pattern shipped with Cove for inspection/reference.
type PromptTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Source      string `json:"source"`
	Category    string `json:"category"` // standard | claude-code | antigravity | zhipu-glm
	Description string `json:"description"`
	Content     string `json:"content"`
}

// legacyBuiltinIDs lists pre-v0.5 built-in skill directories that were superseded by the curated 8-skill catalog.
var legacyBuiltinIDs = []string{
	"context-handoff-memory",
	"doc-synthesis",
	"frontend-ui-craft",
	"git-worktree-hygiene",
	"lead-task-decomposition",
	"prd-to-architecture",
	"systematic-debugging",
	"test-driven-verification",
}

func isLegacyBuiltinSource(raw string) bool {
	sk := parseSkillMarkdown("", raw)
	switch strings.ToLower(strings.TrimSpace(sk.Source)) {
	case "claude-code", "zhipu-glm", "antigravity":
		return true
	default:
		return false
	}
}

func skillOrderRank(id string) int {
	switch id {
	case "lead-orchestration":
		return 1
	case "memory-handoff":
		return 2
	case "rfc-architecture":
		return 3
	case "systematic-debug":
		return 4
	case "worktree-hygiene":
		return 5
	case "frontend-craft":
		return 6
	case "code-review-gate":
		return 7
	case "security-audit":
		return 8
	default:
		return 99
	}
}

// EnsureMaterialized writes embedded built-in SKILL.md files into <skillsDir>/<id>/SKILL.md
// if they do not already exist on disk, and cleans up superseded pre-v0.5 built-in templates.
func EnsureMaterialized(skillsDir string) error {
	if strings.TrimSpace(skillsDir) == "" {
		return nil
	}
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		return err
	}

	// Clean up deprecated pre-v0.5 built-in skill folders if untouched by user.
	for _, oldID := range legacyBuiltinIDs {
		oldDir := filepath.Join(skillsDir, oldID)
		rawBytes, err := os.ReadFile(filepath.Join(oldDir, "SKILL.md"))
		if err != nil {
			continue
		}
		sk := parseSkillMarkdown(oldID, string(rawBytes))
		src := strings.ToLower(strings.TrimSpace(sk.Source))
		if src == "claude-code" || src == "zhipu-glm" || src == "antigravity" || src == "cove" {
			_ = os.RemoveAll(oldDir)
		}
	}

	entries, err := fs.ReadDir(builtinFS, "builtin")
	if err != nil {
		return err
	}
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(strings.ToLower(de.Name()), ".md") {
			continue
		}
		raw, err := builtinFS.ReadFile("builtin/" + de.Name())
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(de.Name(), filepath.Ext(de.Name()))
		targetDir := filepath.Join(skillsDir, id)
		targetFile := filepath.Join(targetDir, "SKILL.md")
		existing, readErr := os.ReadFile(targetFile)
		if errors.Is(readErr, os.ErrNotExist) || (readErr == nil && isLegacyBuiltinSource(string(existing))) {
			_ = os.MkdirAll(targetDir, 0o755)
			_ = os.WriteFile(targetFile, raw, 0o644)
		}
	}
	return nil
}

// List returns all built-in and user custom skills from skillsDir, annotated with enabled state.
func List(skillsDir string, disabledIDs []string) ([]Skill, error) {
	_ = EnsureMaterialized(skillsDir)

	disabledSet := make(map[string]bool, len(disabledIDs))
	for _, id := range disabledIDs {
		disabledSet[strings.TrimSpace(id)] = true
	}

	builtinRaw := map[string]string{}
	entries, err := fs.ReadDir(builtinFS, "builtin")
	if err == nil {
		for _, de := range entries {
			if de.IsDir() || !strings.HasSuffix(strings.ToLower(de.Name()), ".md") {
				continue
			}
			if raw, rErr := builtinFS.ReadFile("builtin/" + de.Name()); rErr == nil {
				id := strings.TrimSuffix(de.Name(), filepath.Ext(de.Name()))
				builtinRaw[id] = string(raw)
			}
		}
	}

	byID := map[string]Skill{}
	for id, raw := range builtinRaw {
		sk := parseSkillMarkdown(id, raw)
		sk.Builtin = true
		sk.Enabled = !disabledSet[id]
		if skillsDir != "" {
			sk.FilePath = filepath.Join(skillsDir, id, "SKILL.md")
		}
		byID[id] = sk
	}

	// Overlay on-disk skills (customized builtins + user custom skills)
	if strings.TrimSpace(skillsDir) != "" {
		if dirEntries, err := os.ReadDir(skillsDir); err == nil {
			for _, de := range dirEntries {
				if !de.IsDir() {
					continue
				}
				id := strings.TrimSpace(de.Name())
				if id == "" || strings.HasPrefix(id, ".") {
					continue
				}
				mdPath := filepath.Join(skillsDir, id, "SKILL.md")
				rawBytes, err := os.ReadFile(mdPath)
				if err != nil {
					continue
				}
				raw := string(rawBytes)
				sk := parseSkillMarkdown(id, raw)
				sk.FilePath = mdPath
				sk.Enabled = !disabledSet[id]
				if orig, isBuiltin := builtinRaw[id]; isBuiltin {
					sk.Builtin = true
					sk.Customized = strings.TrimSpace(normalizeLF(raw)) != strings.TrimSpace(normalizeLF(orig))
				} else {
					sk.Builtin = false
					if sk.Source == "" {
						sk.Source = "custom"
					}
				}
				byID[id] = sk
			}
		}
	}

	out := make([]Skill, 0, len(byID))
	for _, sk := range byID {
		out = append(out, sk)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Builtin != out[j].Builtin {
			return out[i].Builtin
		}
		ri, rj := skillOrderRank(out[i].ID), skillOrderRank(out[j].ID)
		if ri != rj {
			return ri < rj
		}
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// SaveCustomOrOverride writes a SKILL.md under <skillsDir>/<id>/SKILL.md.
func Save(skillsDir string, id, content string) (Skill, error) {
	id = sanitizeSkillID(id)
	if id == "" {
		return Skill{}, errors.New("invalid skill id: use lowercase letters, digits, '-' or '_'")
	}
	if strings.TrimSpace(content) == "" {
		return Skill{}, errors.New("skill content cannot be empty")
	}
	targetDir := filepath.Join(skillsDir, id)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return Skill{}, err
	}
	targetFile := filepath.Join(targetDir, "SKILL.md")
	if err := os.WriteFile(targetFile, []byte(content), 0o644); err != nil {
		return Skill{}, err
	}
	sk := parseSkillMarkdown(id, content)
	sk.FilePath = targetFile
	sk.Enabled = true
	if orig, err := builtinFS.ReadFile("builtin/" + id + ".md"); err == nil {
		sk.Builtin = true
		sk.Customized = strings.TrimSpace(normalizeLF(content)) != strings.TrimSpace(normalizeLF(string(orig)))
	}
	return sk, nil
}

// DeleteOrReset deletes a custom skill directory, or resets a built-in skill back to its embedded default.
func DeleteOrReset(skillsDir, id string) (wasReset bool, err error) {
	id = sanitizeSkillID(id)
	if id == "" {
		return false, errors.New("invalid skill id")
	}
	targetDir := filepath.Join(skillsDir, id)
	if orig, rErr := builtinFS.ReadFile("builtin/" + id + ".md"); rErr == nil {
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return false, err
		}
		if err := os.WriteFile(filepath.Join(targetDir, "SKILL.md"), orig, 0o644); err != nil {
			return false, err
		}
		return true, nil
	}
	if _, statErr := os.Stat(targetDir); errors.Is(statErr, os.ErrNotExist) {
		return false, os.ErrNotExist
	}
	if err := os.RemoveAll(targetDir); err != nil {
		return false, err
	}
	return false, nil
}

// BuildIndexPrompt builds a compact progressive-disclosure skill index for a given role ("lead" or "worker").
// Only enabled skills matching the role are listed; agents read the full SKILL.md on demand when relevant.
func BuildIndexPrompt(skillsDir string, disabledIDs []string, role, lang string) string {
	all, err := List(skillsDir, disabledIDs)
	if err != nil || len(all) == 0 {
		return ""
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		role = "worker"
	}

	var matched []Skill
	for _, sk := range all {
		if !sk.Enabled {
			continue
		}
		if len(sk.Roles) == 0 || slices.Contains(sk.Roles, role) {
			matched = append(matched, sk)
		}
	}
	if len(matched) == 0 {
		return ""
	}

	var sb strings.Builder
	if lang == "en" {
		sb.WriteString("\n[Available Forktail Skills (Progressive Disclosure)]\n")
		sb.WriteString("When a task matches a skill below, read its SKILL.md file first and follow its workflow:\n")
	} else {
		sb.WriteString("\n[可用内置 Skill（按需渐进加载）]\n")
		sb.WriteString("当任务命中以下某个 Skill 的适用场景时，先用 Read 工具读取对应 SKILL.md 并按其流程执行：\n")
	}
	for _, sk := range matched {
		p := filepath.ToSlash(sk.FilePath)
		sb.WriteString(fmt.Sprintf("- %s (%s): %s\n", sk.ID, p, sk.Description))
	}
	return sb.String()
}

// BuiltinPromptTemplates returns an empty list (deprecated in v0.5 settings simplification).
func BuiltinPromptTemplates() []PromptTemplate {
	return []PromptTemplate{}
}

func parseSkillMarkdown(fallbackID, raw string) Skill {
	sk := Skill{
		ID:       fallbackID,
		Name:     fallbackID,
		Source:   "cove",
		Category: "engineering",
		Roles:    []string{"worker"},
		Content:  raw,
	}
	text := normalizeLF(raw)
	if !strings.HasPrefix(text, "---\n") {
		return sk
	}
	rest := text[4:]
	endIdx := strings.Index(rest, "\n---\n")
	if endIdx < 0 {
		return sk
	}
	fm := rest[:endIdx]
	for _, line := range strings.Split(fm, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.Trim(strings.TrimSpace(v), `"'`)
		switch key {
		case "id":
			if val != "" {
				sk.ID = val
			}
		case "name":
			if val != "" {
				sk.Name = val
			}
		case "description":
			sk.Description = val
		case "source":
			if val != "" {
				sk.Source = val
			}
		case "category":
			if val != "" {
				sk.Category = val
			}
		case "roles":
			var roles []string
			cleanVal := strings.Trim(val, "[]")
			for _, part := range strings.Split(cleanVal, ",") {
				r := strings.ToLower(strings.Trim(strings.TrimSpace(part), `"'`))
				if r == "lead" || r == "worker" {
					roles = append(roles, r)
				}
			}
			if len(roles) > 0 {
				sk.Roles = roles
			}
		}
	}
	return sk
}

func sanitizeSkillID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" || len(id) > 64 {
		return ""
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return ""
		}
	}
	return id
}

func normalizeLF(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}
