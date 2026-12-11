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

// EnsureMaterialized writes embedded built-in SKILL.md files into <skillsDir>/<id>/SKILL.md
// if they do not already exist on disk, so CLI agents can read them via progressive disclosure.
func EnsureMaterialized(skillsDir string) error {
	if strings.TrimSpace(skillsDir) == "" {
		return nil
	}
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		return err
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
		if _, statErr := os.Stat(targetFile); errors.Is(statErr, os.ErrNotExist) {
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
		sb.WriteString("\n[Available Cove Skills (Progressive Disclosure)]\n")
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

// BuiltinPromptTemplates returns curated prompt engineering patterns synthesized from mainstream agent tools.
func BuiltinPromptTemplates() []PromptTemplate {
	return []PromptTemplate{
		{
			ID:          "progressive-skill-disclosure",
			Name:        "三级渐进式 Skill 按需加载架构",
			Source:      "agentskills",
			Category:    "standard",
			Description: "Claude Code、Antigravity 与智谱 GLM-skills 共同遵循的开放标准：启动仅注入轻量索引，命中意图再按需读取完整 SKILL.md。",
			Content:     "【第一级：元数据索引（常驻 ~100 tokens/项）】\n启动时仅向 System Prompt 注入已启用 Skill 的 id、简述与本地 SKILL.md 路径。\n\n【第二级：完整流程指令（命中时按需 Read）】\n当任务命中某个 Skill 场景时，Agent 主动调用 Read 读取对应 SKILL.md 的完整步骤与检查清单。\n\n【第三级：脚本与参考模板（执行时按需引用）】\n高频全局硬约束写在 System Prompt / AGENTS.md；低频专业多步工作流沉淀在 SKILL.md。",
		},
		{
			ID:          "claude-verification-before-claim",
			Name:        "实证闭环与防幻觉工程护栏",
			Source:      "claude-code",
			Category:    "claude-code",
			Description: "Claude Code 核心编码准则：先读后改、最小改动、真实命令验证后才能宣称完成。",
			Content:     "1. 先读后改：修改任何文件前必须先读取目标文件上下文，严禁臆测函数签名、字段名或配置项。\n2. 最小变更：聚焦当前需求根因，不做无关顺手重构或过度抽象。\n3. 实证门禁：完成修改后必须运行真实构建/测试命令核对输出；未跑通或未覆盖的边界如实汇报，绝不凭猜测宣称“已通过”。",
		},
		{
			ID:          "claude-tool-boundary-hygiene",
			Name:        "工具权限分级与上下文精简策略",
			Source:      "claude-code",
			Category:    "claude-code",
			Description: "利用专用工具替代裸 Shell 抓取大文件，配合 --autocompact 与 MEMORY.md 控制长会话信噪比。",
			Content:     "- 优先使用精确检索（Glob / Grep / Read 指定行区间），避免一次性把超大日志或生成产物灌入上下文。\n- 角色工具物理隔离：协调者禁用 Edit/Write，执行者在独立 Worktree 内放开完整读写与测试工具。\n- 当上下文占用升高时，提炼四段式交接记忆（目标/已拍板决策/分支状态/待办）写入 MEMORY.md 后开启干净轮次。",
		},
		{
			ID:          "antigravity-async-orchestration",
			Name:        "主控/Worker 物理隔离与异步响应式编排",
			Source:      "antigravity",
			Category:    "antigravity",
			Description: "Antigravity / Cove 多 Agent 协作模式：主控只做拆解、派发与验收，子任务在独立 Git Worktree 异步并行。",
			Content:     "1. 边界互不重叠：派发多个并行 Worker 前，先按模块或目录切分职责，确保不同 Worker 不改同一批文件。\n2. 严禁同步轮询：派发 Worker 后立即结束当前轮次，等待系统推送 [worker_done] 自动唤醒验收，零 Token 空转。\n3. 禁止嵌套建树：子 Worker 已处于独立分支目录，严禁再次执行 git worktree add。",
		},
		{
			ID:          "antigravity-structured-artifact-delivery",
			Name:        "结构化交付物与可点击文件锚点规范",
			Source:      "antigravity",
			Category:    "antigravity",
			Description: "复杂分析、架构评审与阶段汇报沉淀为结构化 Markdown 文档，并在回复中给出精确相对路径。",
			Content:     "- 汇报结论先行：先给 3~5 条核心结论与风险分级（P0/P1/P2），再展开关键依据。\n- 引用仓库内文档或代码时，统一书写相对于仓库根目录的完整路径（如 `docs/execution-engine/立项报告.md`），方便一键预览与定位。",
		},
		{
			ID:          "glm-prd-to-milestone",
			Name:        "复杂需求分阶段推进（PRD → RFC 方案 → 里程碑实施）",
			Source:      "zhipu-glm",
			Category:    "zhipu-glm",
			Description: "智谱 GLM-skills 企业工程范式：先产出含多方案对比与迁移回滚的技术方案，确认后再按 M0/M1/M2 落地。",
			Content:     "1. 现状勘察：结合真实代码与表结构列出锚点与约束。\n2. 多方案权衡：给出至少 2 套备选架构对比表（复杂度/性能/兼容性）及明确推荐方案。\n3. 数据与接口契约：明确表结构变更、兼容迁移（如 Flyway 基线）与回滚预案。\n4. 里程碑拆解：按 M0（基础设施）→ M1（核心闭环）→ M2（边界与压测）设置硬性验收门禁。",
		},
		{
			ID:          "glm-frontend-visual-craft",
			Name:        "前端视觉一致性与交互状态完整性规范",
			Source:      "zhipu-glm",
			Category:    "zhipu-glm",
			Description: "智谱 GLM 前端构建 Skill 核心要求：统一设计 Token、兼顾深浅主题与全交互状态。",
			Content:     "- 严格复用项目既有 CSS 变量与色板 Token，深色/浅色主题同步适配，杜绝硬编码刺眼色值。\n- 所有列表、弹窗与异步操作必须覆盖「加载中 / 空状态 / 错误提示 / 正常态」四类状态。\n- 交付前必须通过 TypeScript 类型检查（tsc --noEmit）与生产打包构建验证。",
		},
	}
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
