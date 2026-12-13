package chat

import (
	"fmt"
	"strings"
)

// SlashCommand describes a parsed leading slash command (/goal, /plan, /grill-me).
type SlashCommand struct {
	Name      string // "goal" | "plan" | "grill-me"
	Body      string // user prompt text with leading "/<name>" stripped
	ReadOnly  bool   // true for /plan and /grill-me so CLI cannot accidentally modify files
	Directive string // structured execution instructions injected into CLI prompt
}

// ParseSlashCommand inspects the leading token of a user prompt for Forktail's built-in
// slash commands (/goal, /plan, /grill-me). Returns (cmd, true) when matched.
func ParseSlashCommand(prompt, lang string) (SlashCommand, bool) {
	trimmed := strings.TrimSpace(prompt)
	if !strings.HasPrefix(trimmed, "/") {
		return SlashCommand{}, false
	}

	// Split first whitespace-delimited token from the remaining body.
	endIdx := strings.IndexAny(trimmed, " \t\r\n")
	var rawCmd, body string
	if endIdx < 0 {
		rawCmd = trimmed[1:]
		body = ""
	} else {
		rawCmd = trimmed[1:endIdx]
		body = strings.TrimSpace(trimmed[endIdx+1:])
	}

	cmdName := strings.ToLower(strings.TrimSpace(rawCmd))
	switch cmdName {
	case "goal":
		return SlashCommand{
			Name:      "goal",
			Body:      body,
			ReadOnly:  false,
			Directive: buildGoalDirective(lang),
		}, true
	case "plan":
		return SlashCommand{
			Name:      "plan",
			Body:      body,
			ReadOnly:  true,
			Directive: buildPlanDirective(lang),
		}, true
	case "grill-me":
		return SlashCommand{
			Name:      "grill-me",
			Body:      body,
			ReadOnly:  true,
			Directive: buildGrillMeDirective(lang),
		}, true
	default:
		return SlashCommand{}, false
	}
}

func buildGoalDirective(lang string) string {
	if lang == "en" {
		return `[Forktail Mode: /goal — Thorough Autonomous Completion]
1. Define a concrete Definition of Done (verifiable checklist) before making changes.
2. Work systematically through investigation, implementation, edge cases, automated tests, and build verification. If a test or build fails, diagnose and fix it autonomously—do NOT stop halfway or hand back partial work.
3. Only conclude when every requirement is completely satisfied and verified (or if hit by an unavoidable external blocker such as missing credentials or a product decision only the user can make). Report final changes and verification evidence concisely.`
	}
	return `[Forktail 指令模式：/goal — 目标彻底达成闭环模式]
1. 先快速明确可验证的完成标准（Definition of Done / 验收清单），再系统推进。
2. 持续自主完成调研、编码、边界排查、单测与构建验证；若遇到编译报错或测试失败，请自行定位修复并重跑验证，严禁半途而废或交付半成品。
3. 仅当所有目标均已彻底落地并通过验证（或遇到必须由用户拍板/提供外部凭据的硬阻塞）时才结束本轮，并清晰汇报改动文件与实测验证结果。`
}

func buildPlanDirective(lang string) string {
	if lang == "en" {
		return `[Forktail Mode: /plan — Careful Planning Before Execution (Read-Only)]
1. STRICT READ-ONLY TURN: Do NOT edit, write, or delete repository files, and do NOT run mutating commands in this turn.
2. Inspect the relevant code first, then produce a crisp, actionable implementation plan covering:
   - Goal & current state findings
   - Exact files to modify/create and key design changes
   - Edge cases, risks, and verification steps
3. End with concise numbered next options (e.g. 1. Approve and start implementation / 2. Revise plan details) and wait for the user's go-ahead.`
	}
	return `[Forktail 指令模式：/plan — 先深度规划再动手（本轮只读）]
1. 本轮严格只读：严禁修改/新建/删除任何项目源码，也不要执行写操作命令。
2. 先结合仓库实际代码完成调研，然后输出清晰可落地的实施方案，包含：
   - 目标与现状核查结论
   - 涉及改动/新建的精确文件路径与核心设计
   - 边界条件、潜在风险与测试验证计划
3. 结尾给出简洁编号选项（例如：1. 按此方案开始执行；2. 调整部分设计细节），等待用户确认后再动手。`
}

func buildGrillMeDirective(lang string) string {
	if lang == "en" {
		return `[Forktail Mode: /grill-me — Interactive Requirements & Design Interview (Read-Only)]
1. STRICT READ-ONLY TURN: Do NOT write code or modify files yet.
2. First inspect the codebase briefly so you NEVER ask obvious questions whose answers are already in the repository.
3. Interview the user like a staff engineer to resolve ambiguities, scope boundaries, UX/API trade-offs, and failure modes:
   - Ask 2–4 sharp, high-leverage questions at a time (grouped cleanly, not an overwhelming wall of text).
   - For each question, include your recommended default and concise numbered options so the user can answer effortlessly.
4. Once all key decisions are aligned, summarize the agreed plan and ask whether to proceed to implementation.`
	}
	return `[Forktail 指令模式：/grill-me — 深度反向追问对齐模式（本轮只读）]
1. 本轮严格只读：先不要写代码或改动文件。
2. 先快速查阅相关源码，凡是代码里能直接看出来的事实绝不反问用户。
3. 像资深架构师一样，针对需求中尚未明确的关键决策点、交互细节、边界条件与方案取舍向用户发问：
   - 每次聚焦提出 2~4 个最关键的高价值问题，避免一次抛出一长串低价值问卷。
   - 每个问题尽量附带你的推荐方案和简洁编号选项，方便用户快速拍板或一键点选。
4. 等关键决策全部对齐后，再汇总最终确认方案并征询开始执行。`
}

// applySlashCommandToPrompt wraps the user's cleaned prompt body with the slash directive.
func applySlashCommandToPrompt(sc SlashCommand, bodyPrompt, lang string) string {
	taskText := strings.TrimSpace(bodyPrompt)
	if taskText == "" {
		if lang == "en" {
			taskText = fmt.Sprintf("Apply /%s mode to the current task in this conversation.", sc.Name)
		} else {
			taskText = fmt.Sprintf("请对当前对话正在推进的任务启用 /%s 模式。", sc.Name)
		}
	}
	return sc.Directive + "\n\n" + taskText
}
