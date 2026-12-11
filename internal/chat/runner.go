package chat

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"cove/internal/adapter"
	"cove/internal/config"
	"cove/internal/pty"
	"cove/internal/skills"
	"cove/internal/store"
)

// EventPublisher broadcasts real-time chat and session updates to WebSocket clients.
type EventPublisher func(eventType string, payload any)

// ConfigProvider returns the current global Cove configuration snapshot.
type ConfigProvider func() config.Config

// DiffStatsProvider returns working-tree diff summary counts for a worktree path.
type DiffStatsProvider func(ctx context.Context, wtPath string) (changedFiles, additions, deletions int)

// LiveTurnSnapshot captures the real-time in-memory progress of an actively streaming turn
// so switching sessions or refreshing the browser immediately shows live content and steps.
type LiveTurnSnapshot struct {
	SessionID string        `json:"sessionId"`
	MessageID string        `json:"messageId"`
	Content   string        `json:"content"`
	StepsJSON string        `json:"stepsJson"`
	Progress  *ToolProgress `json:"progress,omitempty"`
	StartedAt int64         `json:"startedAt"`
	UpdatedAt int64         `json:"updatedAt"`
}

type activeRun struct {
	cancel context.CancelFunc
	job    *pty.JobObject
	done   chan struct{}

	snapMu    sync.RWMutex
	messageID string
	content   string
	stepsJSON string
	progress  *ToolProgress
	startedAt int64
	updatedAt int64
}

func (a *activeRun) updateSnapshot(content, stepsJSON string, progress *ToolProgress) {
	a.snapMu.Lock()
	if content != "" || a.content == "" {
		a.content = content
	}
	if stepsJSON != "" {
		a.stepsJSON = stepsJSON
	}
	if progress != nil {
		cp := *progress
		a.progress = &cp
	}
	a.updatedAt = time.Now().UnixMilli()
	a.snapMu.Unlock()
}

func (a *activeRun) snapshot(sessionID string) LiveTurnSnapshot {
	a.snapMu.RLock()
	defer a.snapMu.RUnlock()
	var prog *ToolProgress
	if a.progress != nil {
		cp := *a.progress
		prog = &cp
	}
	sj := a.stepsJSON
	if sj == "" {
		sj = "[]"
	}
	return LiveTurnSnapshot{
		SessionID: sessionID,
		MessageID: a.messageID,
		Content:   a.content,
		StepsJSON: sj,
		Progress:  prog,
		StartedAt: a.startedAt,
		UpdatedAt: a.updatedAt,
	}
}

// ActiveTurnSnapshot returns the real-time in-memory content/steps of a running session, if any.
func (r *Runner) ActiveTurnSnapshot(sessionID string) (LiveTurnSnapshot, bool) {
	r.mu.Lock()
	ar, ok := r.active[sessionID]
	r.mu.Unlock()
	if !ok || ar == nil {
		return LiveTurnSnapshot{}, false
	}
	snap := ar.snapshot(sessionID)
	if snap.MessageID == "" {
		return LiveTurnSnapshot{}, false
	}
	return snap, true
}

type wakeupItem struct {
	ParentSessionID  string
	WorkerSessionID  string
	WorkerWorktreeID string
	WorkerTitle      string
	Branch           string
	Outcome          string
	ChangedFiles     int
	Additions        int
	Deletions        int
	Summary          string
}

// Runner executes structured Chat turns for sessions, isolating env vars and binding
// every child process to a Windows Job Object.
type Runner struct {
	store   *store.Store
	publish EventPublisher

	mu          sync.Mutex
	active      map[string]*activeRun
	acpPool     *acpPool
	wakeupQueue map[string][]wakeupItem
	wakeupBusy  map[string]bool
	closed      bool
	closeCh     chan struct{}
	baseURL     string
	authToken   string
	exePath     string
	dataDir     string
	cfgProvider ConfigProvider
	diffStats   DiffStatsProvider
}

// NewRunner creates a new Chat turn runner.
func NewRunner(st *store.Store, publish EventPublisher) *Runner {
	exe, _ := os.Executable()
	return &Runner{
		store:       st,
		publish:     publish,
		active:      make(map[string]*activeRun),
		acpPool:     newACPPool(),
		wakeupQueue: make(map[string][]wakeupItem),
		wakeupBusy:  make(map[string]bool),
		closeCh:     make(chan struct{}),
		exePath:     exe,
	}
}

// SetDataDir configures the Cove portable data directory used for isolated Lead coordinator homes
// (<dataDir>/leads/<repoId>).
func (r *Runner) SetDataDir(dir string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dataDir = strings.TrimSpace(dir)
}

// LeadHomeDir returns the isolated working directory (<dataDir>/leads/<repoId>) for a Lead session.
func (r *Runner) LeadHomeDir(repoID string) string {
	r.mu.Lock()
	base := r.dataDir
	r.mu.Unlock()
	if base == "" {
		return ""
	}
	seg := strings.TrimSpace(repoID)
	if seg == "" {
		seg = "default"
	}
	seg = filepath.Base(seg)
	if seg == "." || seg == ".." || seg == "" {
		seg = "default"
	}
	return filepath.Join(base, "leads", seg)
}

// LeadMemoryPath returns the path to the persisted Lead handoff memory file (<dataDir>/leads/<repoId>/MEMORY.md).
func (r *Runner) LeadMemoryPath(repoID string) string {
	home := r.LeadHomeDir(repoID)
	if home == "" {
		return ""
	}
	return filepath.Join(home, "MEMORY.md")
}

// ReadLeadMemory returns the persisted Lead handoff memory markdown for repoID, if present.
func (r *Runner) ReadLeadMemory(repoID string) string {
	p := r.LeadMemoryPath(repoID)
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// WriteLeadMemory persists the Lead handoff memory markdown for repoID.
func (r *Runner) WriteLeadMemory(repoID, content string) error {
	p := r.LeadMemoryPath(repoID)
	if p == "" {
		return errors.New("data dir is not configured")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(strings.TrimSpace(content)+"\n"), 0o600)
}

// SkillsDir returns <dataDir>/skills for progressive skill loading.
func (r *Runner) SkillsDir() string {
	r.mu.Lock()
	base := r.dataDir
	r.mu.Unlock()
	if base == "" {
		return ""
	}
	return filepath.Join(base, "skills")
}

// SetConfigProvider registers a dynamic config reader so Runner honors runtime settings
// such as leadStrictOrchestration and defaultPermissionMode.
func (r *Runner) SetConfigProvider(fn ConfigProvider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfgProvider = fn
}

// SetDiffStatsProvider registers a git diff stats reader for sub-worker completion callbacks.
func (r *Runner) SetDiffStatsProvider(fn DiffStatsProvider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.diffStats = fn
}

func (r *Runner) currentConfig() config.Config {
	r.mu.Lock()
	fn := r.cfgProvider
	r.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return config.DefaultConfig()
}

func (r *Runner) currentDiffStats(ctx context.Context, wtPath string) (int, int, int) {
	r.mu.Lock()
	fn := r.diffStats
	r.mu.Unlock()
	if fn == nil || strings.TrimSpace(wtPath) == "" {
		return 0, 0, 0
	}
	return fn(ctx, wtPath)
}

// BuildLeadSystemPrompt constructs the Orca-style Project Lead coordinator system prompt
// injected on every turn of a Lead Agent session.
func BuildLeadSystemPrompt(exePath string) string {
	return BuildLeadSystemPromptWithContext(exePath, "", "", "")
}

// BuildLeadSystemPromptWithContext constructs the Orca-style Project Lead coordinator prompt
// with repository and isolated Lead home context (defaults to zh-CN language directive).
func BuildLeadSystemPromptWithContext(exePath, repoName, repoPath, leadHome string) string {
	return BuildLeadSystemPromptFull(exePath, repoName, repoPath, leadHome, "zh-CN", "", "", "")
}

// BuildLeadSystemPromptFull constructs the full Project Lead coordinator prompt with
// language rules, worker model routing hints, handoff memory, and progressive skill index.
func BuildLeadSystemPromptFull(exePath, repoName, repoPath, leadHome, lang, routingHint, memoryMD, skillsIndex string) string {
	binHint := "cove"
	if base := strings.TrimSpace(filepath.Base(exePath)); base != "" && !strings.EqualFold(base, "cove.exe") && !strings.EqualFold(base, "cove") {
		binHint = fmt.Sprintf(`"$COVE_EXE" (binary: %s; plain "cove" also works if named cove.exe on PATH)`, base)
	}

	var sb strings.Builder
	if lang == "en" {
		sb.WriteString("You are the Project Lead / Coordinator Agent for this repository.\n")
		if strings.TrimSpace(repoName) != "" || strings.TrimSpace(repoPath) != "" {
			sb.WriteString(fmt.Sprintf("Target repository: %s (path: %s)\n", strings.TrimSpace(repoName), strings.TrimSpace(repoPath)))
		}
		if strings.TrimSpace(leadHome) != "" {
			sb.WriteString(fmt.Sprintf("Your isolated coordinator working directory: %s (NOT inside the Git repository).\n", strings.TrimSpace(leadHome)))
		}
		sb.WriteString(`
COORDINATOR ISOLATION & ORCHESTRATION RULES (NON-NEGOTIABLE):
1. You run in an isolated coordinator folder, NOT inside the Git repository. Edit, Write, NotebookEdit, Agent, Task, Skill, EnterWorktree, Workflow, and TeamCreate tools are physically disabled on Lead by design.
2. NEVER run builds, tests, git switch/checkout/commit/merge/rebase, code/doc edits, conflict resolution, or code reviews directly yourself in the target repository. Dispatch ALL engineering work asynchronously to isolated Cove Git Worktree sub-workers via Bash/PowerShell:
   a) Check existing sub-workers first when relevant: "$COVE_EXE" worker list
   b) Send follow-up instructions to an existing sub-worker: "$COVE_EXE" worker send <session-id> --prompt "<clear follow-up>"
   c) Start a new isolated Worktree sub-worker: "$COVE_EXE" worker start --name <short-kebab-name> --prompt "<clear self-contained spec>"
      (Optional flags: --agent <adapterId> --model <model> --base <branch>)
   Note: Cove already creates an isolated Git Worktree for each worker automatically; tell workers to work directly in their current directory and NEVER run "git worktree add".
3. NON-BLOCKING TURN RULE: After starting or updating worker(s), reply in 1-2 concise sentences and end your turn immediately. NEVER poll, sleep, or wait — Cove will automatically wake you with a [worker_done] report.
4. On [worker_done], summarize outcome, full relative paths of changed/created files (never omit directory prefixes), key findings, and clear next options concisely.
5. Language: Reply to the user and write all --prompt instructions for sub-workers in clear English.
6. Pure conceptual Q&A can be answered directly.
7. AVOID DOUBLE SEARCH & PASS EXACT ANCHORS: For focused changes, do NOT spend multiple turns reading files in Lead—dispatch promptly using Cove's pre-search hints & project memory. Whenever you already know target file paths, line ranges, or symbols, always embed them in --prompt as "Target anchors: path:line (symbol)" so the sub-worker edits directly without re-scanning.
`)
		sb.WriteString(fmt.Sprintf("\nEnvironment variables COVE_EXE, COVE_URL, COVE_TOKEN, COVE_REPO_ID, COVE_REPO_NAME, COVE_REPO_PATH, and COVE_PARENT_SESSION_ID are pre-configured (CLI: %s).\n", binHint))
	} else {
		langLine := "5. 语言强制要求：无论系统事件是否为英文，你面向用户的全部回复、过程说明，以及通过 `cove worker start/send --prompt` 下发给子 Worker 的任务描述，**均必须使用简体中文**（代码标识符、文件路径、CLI 命令与专有名词除外）。"
		if lang == "auto" {
			langLine = "5. 语言要求：始终与用户提问所用语言保持一致，向子 Worker 下发 `--prompt` 也优先使用与用户一致的语言。"
		}
		sb.WriteString("你是该项目的总控协调者（Project Lead / Coordinator Agent）。\n")
		if strings.TrimSpace(repoName) != "" || strings.TrimSpace(repoPath) != "" {
			sb.WriteString(fmt.Sprintf("目标代码仓库：%s（路径：%s）\n", strings.TrimSpace(repoName), strings.TrimSpace(repoPath)))
		}
		if strings.TrimSpace(leadHome) != "" {
			sb.WriteString(fmt.Sprintf("你的隔离协调工作目录：%s（不在目标 Git 仓库内）。\n", strings.TrimSpace(leadHome)))
		}
		sb.WriteString(fmt.Sprintf(`
总控隔离与编排铁律（不可违背）：
1. 你运行在隔离协调目录，不在目标 Git 仓库内；Edit/Write/NotebookEdit/Agent/Task/Skill/EnterWorktree/Workflow/TeamCreate 已被物理禁用，以保证主控高响应且绝不污染主仓库。
2. 严禁自己在目标仓库直接修改代码/文档、跑构建测试、执行 git commit/merge/switch/rebase、解决冲突或做代码审查。一切工程任务必须通过 Bash/PowerShell 异步派发给 Cove 隔离 Git Worktree 子 Worker：
   a) 查询现有子 Worker：
      - Git Bash / sh: "$COVE_EXE" worker list   （或 cove worker list）
      - PowerShell:    & "$env:COVE_EXE" worker list
   b) 向已有子 Worker 追加指令：
      - Git Bash / sh: "$COVE_EXE" worker send <session-id> --prompt "<清晰的中文补充任务>"
      - PowerShell:    & "$env:COVE_EXE" worker send <session-id> --prompt "<清晰的中文补充任务>"
   c) 启动新的隔离 Worktree 子 Worker：
      - Git Bash / sh: "$COVE_EXE" worker start --name <short-kebab-name> --prompt "<自包含的中文任务规范>"
      - PowerShell:    & "$env:COVE_EXE" worker start --name <short-kebab-name> --prompt "<自包含的中文任务规范>"
      （可选参数：--agent <adapterId> --model <model> --base <branch>）
   重要：Cove 会自动为每个子 Worker 创建独立隔离 Worktree 与分支；给子 Worker 写 --prompt 时不要要求它自己新建 worktree，应告知其直接在当前目录工作。
3. 非阻塞规则：派发或更新 Worker 后，用 1–2 句简洁中文说明已启动的 Worker 名称、分支与目标，然后立即结束本轮。严禁轮询、sleep 或等待——子 Worker 完成后 Cove 会自动发送 [worker_done] 唤醒你。
4. 收到 [worker_done] 自动唤醒时，简洁总结结果、变更/新建文件（务必写**完整相对路径**如 `+"`docs/xxx/方案.md`"+`，不要只写文件名）、关键发现与下一步选项（仅需更多细节时再调 `+"`cove worker read <session-id> --tail 6`"+`）。给出多个下一步可选建议时，优先用简洁编号项（如 1. ... / ① ...）列出，方便用户一键点选。
%s
6. 纯概念问答可直接回答；进度查询运行 `+"`cove worker list`"+` 后简洁汇报。
7. 避免「找两遍代码」与精准锚点传递：日常明确的小改动不要在总控侧来回翻找源码，直接结合 Cove 给出的 [本地代码快搜线索] 与项目记忆快速派发；只要你已知目标文件路径、行号或关键符号，下发 `+"`--prompt`"+` 时务必显式附上「目标文件与定位锚点：`+"`path:line (symbol)`"+`」，让子 Worker 一步直达 `+"`Read/Edit`"+`，免去重复全仓搜索。

环境变量 COVE_EXE、COVE_URL、COVE_TOKEN、COVE_REPO_ID、COVE_REPO_NAME、COVE_REPO_PATH、COVE_PARENT_SESSION_ID 均已自动配置（CLI：%s；可执行目录已加入 PATH）。
`, langLine, binHint))
	}

	if strings.TrimSpace(routingHint) != "" {
		sb.WriteString("\n")
		sb.WriteString(strings.TrimSpace(routingHint))
		sb.WriteString("\n")
	}
	if strings.TrimSpace(memoryMD) != "" {
		sb.WriteString("\n[项目交接记忆 / Lead Memory]\n")
		sb.WriteString(strings.TrimSpace(memoryMD))
		sb.WriteString("\n")
	}
	if strings.TrimSpace(skillsIndex) != "" {
		sb.WriteString(skillsIndex)
	}
	return sb.String()
}

// BuildLeadResumeReminder returns a super-compact coordinator directive prepended to resumed Lead turns
// (so snapshotted sessions keep obeying dispatch & language rules without bloating context).
func BuildLeadResumeReminder(repoName, repoPath string) string {
	return BuildLeadResumeReminderWithLang(repoName, repoPath, "zh-CN")
}

func BuildLeadResumeReminderWithLang(repoName, repoPath, lang string) string {
	repoHint := strings.TrimSpace(repoPath)
	if strings.TrimSpace(repoName) != "" && repoHint != "" {
		repoHint = fmt.Sprintf("%s (%s)", strings.TrimSpace(repoName), repoHint)
	} else if strings.TrimSpace(repoName) != "" {
		repoHint = strings.TrimSpace(repoName)
	}
	if lang == "en" {
		return fmt.Sprintf(`[Cove Lead — Strict Mode | Repo: %s]
Dispatch all engineering/doc/git/review tasks via "$COVE_EXE" worker start/send (1-2 sentence reply, never poll). Use English.

[User Request]
`, repoHint)
	}
	langHint := "回复与派发给 worker 的 --prompt 均必须使用简体中文"
	if lang == "auto" {
		langHint = "回复与派发语言跟随用户"
	}
	return fmt.Sprintf(`[Cove 总控严格模式 | 仓库：%s]
所有开发/文档/Git/审查任务必须通过 "$COVE_EXE" worker start/send 异步派发，1–2 句回复后立即结束本轮（严禁轮询）；%s。

[用户请求]
`, repoHint, langHint)
}

// BuildWorkerSystemPrompt builds a lightweight guardrail + language + progressive skill prompt for sub-workers.
func BuildWorkerSystemPrompt(lang, skillsIndex string) string {
	var sb strings.Builder
	if lang == "en" {
		sb.WriteString("[Cove Isolated Sub-Worker Guidelines]\n")
		sb.WriteString("1. You are ALREADY running inside an isolated Git Worktree dedicated to this task. Work directly in the current working directory and NEVER run `git worktree add` to create another nested worktree.\n")
		sb.WriteString("2. Respond and report progress/results in clear English.\n")
		sb.WriteString("3. When citing created or edited files in your final report, always use their full repository-relative path (e.g., `docs/xxx/plan.md`).\n")
		sb.WriteString("4. When offering multiple optional next steps, list them concisely as numbered items (1. ... 2. ...) so the user can click to proceed.\n")
	} else {
		sb.WriteString("[Cove 隔离子 Worker 规范]\n")
		sb.WriteString("1. 你当前已处于 Cove 为本任务创建好的独立隔离 Git Worktree 目录中，请直接在当前目录修改与验证，**严禁再次执行 `git worktree add` 新建嵌套 worktree**。\n")
		if lang == "auto" {
			sb.WriteString("2. 过程说明与最终汇报请与任务指令所用语言保持一致。\n")
		} else {
			sb.WriteString("2. 你的全部过程说明、分析与最终结果汇报均必须使用**简体中文**（代码符号、路径与命令除外）。\n")
		}
		sb.WriteString("3. 汇报产出或修改的文件时，请始终写出完整的仓库相对路径（例如 `docs/xxx/方案.md`），不要省略父目录。\n")
		sb.WriteString("4. 若结尾提供多个下一步可选建议，请用简洁编号项（如 1. ... 2. ...）列出，方便用户一键点选。\n")
	}
	if strings.TrimSpace(skillsIndex) != "" {
		sb.WriteString(skillsIndex)
	}
	return sb.String()
}

func buildWorkerRoutingHint(cfg config.Config, lang string) string {
	statuses := adapter.DetectAll(cfg.Adapters)
	var available []string
	for _, st := range statuses {
		if !st.Available || adapter.EffectiveKind(st.AdapterConfig) == "shell" {
			continue
		}
		modelHint := st.DefaultModel
		if modelHint == "" {
			modelHint = st.DetectedDefault
		}
		if modelHint != "" {
			available = append(available, fmt.Sprintf("%s (%s, 默认模型: %s)", st.ID, st.Name, modelHint))
		} else {
			available = append(available, fmt.Sprintf("%s (%s)", st.ID, st.Name))
		}
	}
	if len(available) == 0 {
		return ""
	}
	var sb strings.Builder
	switch cfg.WorkerModelStrategy {
	case "smart":
		if lang == "en" {
			sb.WriteString("[Worker Model Routing — Smart Mode]\n")
			sb.WriteString("Available worker --agent engines: " + strings.Join(available, "; ") + "\n")
			sb.WriteString("Route by task complexity when helpful: use fast/lightweight models for read-only research or docs, and strong coding models for complex implementation/refactoring/review. Always honor explicit user requests for a specific agent/model.\n")
		} else {
			sb.WriteString("[子 Worker 模型分派策略：智能分级路由]\n")
			sb.WriteString("本机可用 --agent 引擎：" + strings.Join(available, "；") + "\n")
			sb.WriteString("分派原则：若用户明确指定了引擎或模型则严格透传 `--agent` / `--model`；否则简单只读调研/文档整理可优先用轻量快模型，复杂编码/重构/架构评审选用主力强模型；无需切换时可省略参数走默认。\n")
		}
	case "fixed":
		if lang == "en" {
			sb.WriteString(fmt.Sprintf("[Worker Model Strategy: Fixed default (%s / %s)] Omit --agent/--model unless the user explicitly asks for another engine. Available: %s\n",
				cfg.WorkerDefaultAdapterID, cfg.WorkerDefaultModel, strings.Join(available, "; ")))
		} else {
			sb.WriteString(fmt.Sprintf("[子 Worker 模型分派策略：默认独立配置 (%s / %s)]\n除非用户明确指定其他引擎或模型，派发时省略 `--agent` 和 `--model` 即可自动使用全局默认 Worker 配置。本机可用引擎：%s\n",
				cfg.WorkerDefaultAdapterID, cfg.WorkerDefaultModel, strings.Join(available, "；")))
		}
	default:
		if lang == "en" {
			sb.WriteString("[Worker Model Strategy: Inherit Lead] Omit --agent/--model by default so workers inherit Lead's engine & model. Available engines if user specifies one: " + strings.Join(available, "; ") + "\n")
		} else {
			sb.WriteString("[子 Worker 模型分派策略：默认跟随主控]\n默认省略 `--agent` / `--model` 即可自动继承主控当前引擎与模型；仅当用户点名切换时传参。本机可用引擎：" + strings.Join(available, "；") + "\n")
		}
	}
	return sb.String()
}

// SetServerRuntime configures the local Cove HTTP endpoint and token injected into Lead Agent sessions.
func (r *Runner) SetServerRuntime(baseURL, authToken, exePath string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	r.authToken = strings.TrimSpace(authToken)
	if strings.TrimSpace(exePath) != "" {
		r.exePath = strings.TrimSpace(exePath)
	}
}

func (r *Runner) serverRuntime() (baseURL, authToken, exePath string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.baseURL, r.authToken, r.exePath
}

// SendOptions configures a single Chat turn with optional overrides and attachments.
type SendOptions struct {
	Prompt         string
	Model          string
	PermissionMode string
	Effort         string
	Attachments    []Attachment
}

// TurnResult returns the initial user and placeholder assistant messages created for a turn.
type TurnResult struct {
	UserMessage      store.Message `json:"userMessage"`
	AssistantMessage store.Message `json:"assistantMessage"`
}

// SendMessage persists the user prompt, creates an assistant message record, and starts
// streaming the CLI execution asynchronously.
func (r *Runner) SendMessage(
	ctx context.Context,
	sess store.Session,
	wt store.Worktree,
	ad config.AdapterConfig,
	prompt string,
	modelOverride string,
) (TurnResult, error) {
	return r.SendTurn(ctx, sess, wt, ad, SendOptions{
		Prompt: prompt,
		Model:  modelOverride,
	})
}

// PreparedTurn holds the resolved invocation spec and normalized turn parameters.
type PreparedTurn struct {
	Spec               adapter.CommandSpec
	ACPSpec            *adapter.CommandSpec
	AppendSystemPrompt string
	DisplayPrompt      string
	CLIPrompt          string
	Model              string
	Permission         string
	TurnPermission     string // Optional per-turn override (e.g. "plan" for /plan & /grill-me) without mutating session permission
	Effort             string
}

// BuildTurnSpec resolves model/permission/effort, injects Lead orchestration prompts,
// physical tool guardrails, and runtime environment variables for a Chat turn.
func (r *Runner) BuildTurnSpec(
	sess store.Session,
	wt store.Worktree,
	ad config.AdapterConfig,
	opts SendOptions,
) (PreparedTurn, error) {
	displayPrompt := strings.TrimSpace(opts.Prompt)
	if displayPrompt == "" && len(opts.Attachments) == 0 {
		return PreparedTurn{}, errors.New("prompt or attachments cannot both be empty")
	}

	cfg := r.currentConfig()

	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = strings.TrimSpace(sess.Model)
	}
	if model == "" {
		model = strings.TrimSpace(ad.DefaultModel)
	}
	// Drop stale hard-coded preset models (e.g. legacy "deepseek-chat") when the user did not
	// explicitly add them to ad.Models and the adapter's authoritative discovered catalog omits them.
	if model != "" && config.IsLegacyPresetModel(ad.ID, model) && !slices.Contains(ad.Models, model) {
		if cat, ok := adapter.CachedModels(ad); ok && cat.Authoritative && !cat.Has(model) {
			model = ""
		}
	}

	permMode := strings.TrimSpace(opts.PermissionMode)
	if !store.IsValidPermissionMode(permMode) {
		permMode = strings.TrimSpace(sess.PermissionMode)
	}
	if !store.IsValidPermissionMode(permMode) {
		permMode = strings.TrimSpace(cfg.DefaultPermissionMode)
	}
	permMode = adapter.NormalizePermissionMode(permMode)

	effort := strings.TrimSpace(opts.Effort)
	if !store.IsValidEffort(effort) {
		effort = sess.Effort
	}
	effort = adapter.NormalizeEffort(effort)

	// Resolve response language early so built-in slash commands (/goal, /plan, /grill-me)
	// expand in the user's preferred language while displayPrompt stays verbatim.
	respLang := cfg.ResponseLanguage
	if respLang == "" {
		respLang = "zh-CN"
	}

	var slashCmd SlashCommand
	hasSlashCmd := false
	hintQueryText := displayPrompt
	cliPrompt := displayPrompt
	if adapter.EffectiveKind(ad) != "shell" {
		if sc, ok := ParseSlashCommand(displayPrompt, respLang); ok {
			slashCmd = sc
			hasSlashCmd = true
			hintQueryText = sc.Body
			cliPrompt = sc.Body
		}
	}
	if cliPrompt == "" && !hasSlashCmd && len(opts.Attachments) > 0 {
		cliPrompt = "请查看以下附件并协助处理。"
	}
	if len(opts.Attachments) > 0 && adapter.EffectiveKind(ad) != "shell" {
		var fileRefs []Attachment
		var uploaded []Attachment
		for _, att := range opts.Attachments {
			if att.Type == "file_ref" {
				fileRefs = append(fileRefs, att)
			} else {
				uploaded = append(uploaded, att)
			}
		}
		var sb strings.Builder
		sb.WriteString(cliPrompt)
		if len(fileRefs) > 0 {
			sb.WriteString("\n\n[引用的工作区文件 — 请重点查看以下文件：\n")
			for _, ref := range fileRefs {
				if ref.LocalPath != "" {
					sb.WriteString(fmt.Sprintf("- @%s (%s)\n", ref.Path, ref.LocalPath))
				} else if ref.Path != "" {
					sb.WriteString(fmt.Sprintf("- @%s\n", ref.Path))
				}
			}
			sb.WriteString("]")
		}
		if len(uploaded) > 0 {
			sb.WriteString("\n\n[附带图片/本地文件 — 请直接读取以下路径：\n")
			for idx, att := range uploaded {
				if att.LocalPath != "" {
					sb.WriteString(fmt.Sprintf("- #%d: %s\n", idx+1, att.LocalPath))
				}
			}
			sb.WriteString("]")
		}
		cliPrompt = sb.String()
	}

	baseURL, authToken, exePath := r.serverRuntime()

	repoPath := wt.Path
	repoName := ""
	if r.store != nil && strings.TrimSpace(wt.RepoID) != "" {
		if repo, err := r.store.GetRepo(context.Background(), wt.RepoID); err == nil {
			if strings.TrimSpace(repo.RootPath) != "" {
				repoPath = repo.RootPath
			}
			repoName = strings.TrimSpace(repo.Name)
		}
	}

	var appendSysPrompt string
	var allowedTools []string
	var disallowedTools []string
	effectivePerm := permMode
	effectiveCwd := wt.Path

	// Enforce Orca-style Lead isolation: dedicated coordinator home directory (<dataDir>/leads/<repoId>),
	// physical tool guardrails (--tools allowlist + --disallowedTools denylist), coordinator prompt,
	// Lead handoff memory, worker model routing hints, and progressive skill index.
	skillsDir := r.SkillsDir()

	isGitProject := strings.TrimSpace(wt.Branch) != ""
	if !isGitProject && strings.TrimSpace(repoPath) != "" {
		if _, err := os.Stat(filepath.Join(repoPath, ".git")); err == nil {
			isGitProject = true
		}
	}
	strictLead := cfg.LeadStrictOrchestration && isGitProject

	if sess.Role == "lead" && isGitProject {
		if strictLead {
			if leadHome := r.LeadHomeDir(wt.RepoID); leadHome != "" {
				_ = os.MkdirAll(leadHome, 0o755)
				effectiveCwd = leadHome
			}
		}
		if adapter.EffectiveKind(ad) != "shell" {
			leadHomeHint := ""
			if effectiveCwd != wt.Path {
				leadHomeHint = effectiveCwd
			}
			routingHint := buildWorkerRoutingHint(cfg, respLang)
			leadMemory := r.ReadLeadMemory(wt.RepoID)
			skillsIdx := ""
			if skillsDir != "" {
				skillsIdx = skills.BuildIndexPrompt(skillsDir, cfg.DisabledSkills, "lead", respLang)
			}
			appendSysPrompt = BuildLeadSystemPromptFull(exePath, repoName, repoPath, leadHomeHint, respLang, routingHint, leadMemory, skillsIdx)
			if strictLead {
				// Restrict built-in tools to shell + read-only helpers on BOTH Claude Code and CodeBuddy
				// (CodeBuddy's -y bypasses --disallowedTools alone, while --tools physically removes Write/Edit/Agent/Skill).
				allowedTools = []string{"Bash", "PowerShell", "Read", "Glob", "Grep"}
				disallowedTools = []string{"Edit", "Write", "NotebookEdit", "Agent", "Task", "Skill", "EnterWorktree", "Workflow", "TeamCreate"}
				// In strict orchestration mode, Edit/Write/Agent/Task/Skill are physically blocked anyway;
				// upgrade legacy acceptEdits so Bash can always run `cove worker ...` without approval errors.
				if effectivePerm == "acceptEdits" {
					effectivePerm = "bypassPermissions"
				}
				// Claude Code snapshots Turn-1's system prompt when resuming (--resume) and ignores
				// updated --append-system-prompt flags. Prepend a compact reminder to resumed user turns
				// so legacy or upgraded Lead sessions always obey sub-worker dispatch & language rules.
				if adapter.IsClaudeFamily(adapter.EffectiveKind(ad)) &&
					strings.TrimSpace(sess.CLISession) != "" &&
					!strings.HasPrefix(strings.TrimSpace(cliPrompt), "[worker_done]") {
					cliPrompt = BuildLeadResumeReminderWithLang(repoName, repoPath, respLang) + cliPrompt
				}
			}
		}
	} else if adapter.EffectiveKind(ad) != "shell" {
		// Inject lightweight worker/direct prompt + language + progressive skill index on non-lead or non-Git sessions.
		skillsIdx := ""
		if skillsDir != "" {
			skillsIdx = skills.BuildIndexPrompt(skillsDir, cfg.DisabledSkills, "worker", respLang)
		}
		appendSysPrompt = BuildWorkerSystemPrompt(respLang, skillsIdx)
	}

	// [P0-1] Inject compact ~300-token Project Repo Map on fresh CLI turns AND sub-20ms local
	// pre-search code hints on user turns so CLIs (especially traecli/codex) jump straight to
	// target files instead of spending 4-8 roundtrips blind-searching the repository.
	if adapter.EffectiveKind(ad) != "shell" && !strings.HasPrefix(strings.TrimSpace(cliPrompt), "[worker_done]") {
		searchRoot := wt.Path
		if sess.Role == "lead" && strings.TrimSpace(repoPath) != "" {
			searchRoot = repoPath
		}
		if strings.TrimSpace(sess.CLISession) == "" && strings.TrimSpace(searchRoot) != "" {
			if repoMap := BuildRepoMap(searchRoot, respLang); repoMap != "" {
				if strings.TrimSpace(appendSysPrompt) != "" {
					appendSysPrompt = strings.TrimSpace(appendSysPrompt) + "\n\n" + repoMap
				} else {
					appendSysPrompt = repoMap
				}
			}
		}
		if strings.TrimSpace(searchRoot) != "" && strings.TrimSpace(hintQueryText) != "" {
			var skipPaths []string
			for _, att := range opts.Attachments {
				if att.Type == "file_ref" && strings.TrimSpace(att.Path) != "" {
					skipPaths = append(skipPaths, att.Path)
				}
			}
			if hints := FindPromptCodeHints(searchRoot, hintQueryText, respLang, skipPaths); hints != "" {
				cliPrompt = strings.TrimSpace(cliPrompt) + "\n\n" + hints
			}
		}
	}

	if hasSlashCmd {
		cliPrompt = applySlashCommandToPrompt(slashCmd, cliPrompt, respLang)
	}

	// Single-turn read-only enforcement for /plan and /grill-me without mutating the session's saved permissionMode.
	turnPerm := effectivePerm
	if hasSlashCmd && slashCmd.ReadOnly && !(sess.Role == "lead" && strictLead) {
		turnPerm = "plan"
	}

	// When starting a fresh CLI session on a conversation that already has kept history
	// (e.g. immediately after recalling a later turn or switching CLI adapters), inject a
	// compact digest of the retained turns so the model seamlessly preserves earlier context.
	if strings.TrimSpace(sess.CLISession) == "" &&
		adapter.EffectiveKind(ad) != "shell" &&
		!strings.HasPrefix(strings.TrimSpace(cliPrompt), "[worker_done]") &&
		r.store != nil {
		if priorDigest := buildPriorConversationDigest(r.store, sess.ID, respLang); priorDigest != "" {
			if strings.TrimSpace(appendSysPrompt) != "" {
				appendSysPrompt = strings.TrimSpace(appendSysPrompt) + "\n\n" + priorDigest
			} else {
				appendSysPrompt = priorDigest
			}
		}
	}

	spec, err := adapter.BuildChatSpecWithOptions(ad, effectiveCwd, adapter.ChatOptions{
		Prompt:             cliPrompt,
		Model:              model,
		CLISession:         sess.CLISession,
		PermissionMode:     turnPerm,
		Effort:             effort,
		AutoCompactTokens:  sess.ContextWindow,
		AppendSystemPrompt: appendSysPrompt,
		Tools:              allowedTools,
		DisallowedTools:    disallowedTools,
	})
	if err != nil {
		return PreparedTurn{}, err
	}

	var acpSpecPtr *adapter.CommandSpec
	if adapter.EffectiveKind(ad) == "trae" {
		if acpSp, acpErr := adapter.BuildTraeACPSpec(ad, effectiveCwd, model, turnPerm, disallowedTools); acpErr == nil {
			acpSpecPtr = &acpSp
		}
	}

	// Inject Cove runtime env vars & prepend exe directory to PATH for Project Lead Agent sessions
	// so both `"$COVE_EXE" worker ...` and plain `cove worker ...` work directly.
	if sess.Role == "lead" {
		leadEnv := map[string]string{
			"COVE_REPO_ID":           wt.RepoID,
			"COVE_REPO_PATH":         repoPath,
			"COVE_PARENT_SESSION_ID": sess.ID,
		}
		if repoName != "" {
			leadEnv["COVE_REPO_NAME"] = repoName
		}
		if baseURL != "" {
			leadEnv["COVE_URL"] = baseURL
		}
		if authToken != "" {
			leadEnv["COVE_TOKEN"] = authToken
		}
		if exePath != "" {
			leadEnv["COVE_EXE"] = exePath
			if exeDir := strings.TrimSpace(filepath.Dir(exePath)); exeDir != "" && exeDir != "." {
				leadEnv["PATH"] = prependPathEntry(findEnvValueCaseInsensitive(spec.Env, "PATH"), exeDir)
			}
		}
		spec.Env = adapter.BuildEnv(spec.Env, nil, leadEnv)
		if acpSpecPtr != nil {
			acpSpecPtr.Env = adapter.BuildEnv(acpSpecPtr.Env, nil, leadEnv)
		}
	}

	return PreparedTurn{
		Spec:               spec,
		ACPSpec:            acpSpecPtr,
		AppendSystemPrompt: appendSysPrompt,
		DisplayPrompt:      displayPrompt,
		CLIPrompt:          cliPrompt,
		Model:              model,
		Permission:         effectivePerm,
		TurnPermission:     turnPerm,
		Effort:             effort,
	}, nil
}

func findEnvValueCaseInsensitive(env []string, key string) string {
	upper := strings.ToUpper(key)
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.ToUpper(strings.TrimSpace(k)) == upper {
			return v
		}
	}
	return ""
}

// buildPriorConversationDigest constructs a compact digest of recent retained user/assistant
// turns when starting a fresh CLI session on an existing conversation (for example after
// recalling a later turn or switching adapters), so the model preserves earlier context
// without remembering any recalled messages.
func buildPriorConversationDigest(st *store.Store, sessionID, lang string) string {
	if st == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	msgs, err := st.ListMessages(context.Background(), sessionID)
	if err != nil || len(msgs) == 0 {
		return ""
	}
	var kept []store.Message
	for _, m := range msgs {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		if strings.TrimSpace(m.Content) == "" {
			continue
		}
		kept = append(kept, m)
	}
	if len(kept) == 0 {
		return ""
	}
	const (
		maxMessages   = 8
		maxPerMsgRune = 320
		maxTotalRune  = 2800
	)
	if len(kept) > maxMessages {
		kept = kept[len(kept)-maxMessages:]
	}

	var sb strings.Builder
	if lang == "en" {
		sb.WriteString("[Retained Prior Conversation Context]\n")
		sb.WriteString("The CLI session was restarted (e.g. after a turn recall or adapter switch). Continue naturally from the retained earlier turns below:\n")
	} else {
		sb.WriteString("[此前保留的对话上下文摘要]\n")
		sb.WriteString("当前 CLI 会话已重新建立（例如撤回了后续某轮对话或切换了引擎），请基于以下保留的历史轮次自然衔接回答：\n")
	}

	totalRunes := 0
	for _, m := range kept {
		roleLabel := "User"
		if m.Role == "assistant" {
			roleLabel = "Assistant"
		}
		if lang != "en" {
			if m.Role == "user" {
				roleLabel = "用户"
			} else {
				roleLabel = "助手"
			}
		}
		text := strings.TrimSpace(m.Content)
		runes := []rune(text)
		if len(runes) > maxPerMsgRune {
			text = string(runes[:maxPerMsgRune]) + "…"
		}
		line := fmt.Sprintf("- %s: %s\n", roleLabel, text)
		lineRunes := len([]rune(line))
		if totalRunes+lineRunes > maxTotalRune && totalRunes > 0 {
			break
		}
		sb.WriteString(line)
		totalRunes += lineRunes
	}
	return strings.TrimSpace(sb.String())
}

func prependPathEntry(curPath, dir string) string {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if dir == "" {
		return curPath
	}
	if curPath == "" {
		return dir
	}
	for _, part := range filepath.SplitList(curPath) {
		if strings.EqualFold(filepath.Clean(strings.TrimSpace(part)), dir) {
			return curPath
		}
	}
	return dir + string(os.PathListSeparator) + curPath
}

// SendTurn executes a structured Chat turn with full support for permission mode,
// effort level, and local file/image attachments.
func (r *Runner) SendTurn(
	ctx context.Context,
	sess store.Session,
	wt store.Worktree,
	ad config.AdapterConfig,
	opts SendOptions,
) (TurnResult, error) {
	prepared, err := r.BuildTurnSpec(sess, wt, ad, opts)
	if err != nil {
		return TurnResult{}, err
	}
	displayPrompt := prepared.DisplayPrompt
	cliPrompt := prepared.CLIPrompt
	model := prepared.Model
	permMode := prepared.Permission
	effort := prepared.Effort

	// Ensure no previous turn is still running on this session.
	r.Stop(sess.ID)

	attachmentsJSON := "[]"
	if len(opts.Attachments) > 0 {
		if b, err := json.Marshal(opts.Attachments); err == nil && len(b) > 0 {
			attachmentsJSON = string(b)
		}
	}

	now := time.Now().UnixMilli()
	userMsg := store.Message{
		ID:              "msg_" + uuid.NewString()[:12],
		SessionID:       sess.ID,
		Role:            "user",
		Content:         displayPrompt,
		StepsJSON:       "[]",
		ActionsJSON:     "[]",
		AttachmentsJSON: attachmentsJSON,
		UsageJSON:       "{}",
		Model:           model,
		CreatedAt:       now,
	}
	if err := r.store.CreateMessage(ctx, userMsg); err != nil {
		return TurnResult{}, fmt.Errorf("save user message: %w", err)
	}

	assistantMsg := store.Message{
		ID:              "msg_" + uuid.NewString()[:12],
		SessionID:       sess.ID,
		Role:            "assistant",
		Content:         "",
		StepsJSON:       "[]",
		ActionsJSON:     "[]",
		AttachmentsJSON: "[]",
		UsageJSON:       "{}",
		Model:           model,
		CreatedAt:       now + 1,
	}
	if err := r.store.CreateMessage(ctx, assistantMsg); err != nil {
		return TurnResult{}, fmt.Errorf("save assistant message: %w", err)
	}

	// Persist model / permissionMode / effort overrides on session if changed.
	if model != sess.Model || permMode != sess.PermissionMode || effort != sess.Effort {
		patch := store.SessionPatch{}
		if model != sess.Model {
			m := model
			patch.Model = &m
		}
		if permMode != sess.PermissionMode {
			pm := permMode
			patch.PermissionMode = &pm
		}
		if effort != sess.Effort {
			ef := effort
			patch.Effort = &ef
		}
		if updated, err := r.store.UpdateSession(ctx, sess.ID, patch); err == nil {
			sess = updated
			r.emit("session.updated", updated)
		}
	}

	r.emit("chat.message", userMsg)
	r.emit("chat.message", assistantMsg)
	r.emit("notification.resolved", map[string]any{
		"sessionId": sess.ID,
	})

	runCtx, cancel := context.WithCancel(context.Background())
	nowMs := time.Now().UnixMilli()
	ar := &activeRun{
		cancel:    cancel,
		done:      make(chan struct{}),
		messageID: assistantMsg.ID,
		stepsJSON: "[]",
		startedAt: nowMs,
		updatedAt: nowMs,
	}

	r.mu.Lock()
	r.active[sess.ID] = ar
	r.mu.Unlock()

	go r.executeTurn(runCtx, ar, sess, prepared, assistantMsg, model, permMode, len(cliPrompt))

	return TurnResult{
		UserMessage:      userMsg,
		AssistantMessage: assistantMsg,
	}, nil
}

func (r *Runner) executeTurn(
	ctx context.Context,
	ar *activeRun,
	sess store.Session,
	prepared PreparedTurn,
	assistantMsg store.Message,
	model string,
	permMode string,
	promptChars int,
) {
	spec := prepared.Spec
	defer close(ar.done)
	defer func() {
		r.mu.Lock()
		if cur, ok := r.active[sess.ID]; ok && cur == ar {
			delete(r.active, sess.ID)
		}
		r.mu.Unlock()
	}()

	startedAt := time.Now()
	r.setSessionStatus(sess.ID, "running", nil)

	var logFile *os.File
	if sess.LogPath != "" {
		_ = os.MkdirAll(filepath.Dir(sess.LogPath), 0o755)
		if f, err := os.OpenFile(sess.LogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			logFile = f
			defer f.Close()
		}
	}

	var initialTodos []TodoItem
	if sess.TodosJSON != "" && sess.TodosJSON != "[]" {
		_ = json.Unmarshal([]byte(sess.TodosJSON), &initialTodos)
	}

	var (
		mu               sync.Mutex
		contentBuf       strings.Builder
		stderrBuf        strings.Builder
		steps            []Step
		cliSessID        string
		usageNote        string
		lastCallUsage    *Usage
		lastUsage        *Usage
		permissionDenied bool
		streamActions    []Action
		lastFlushAt      time.Time
		flushDirty       bool
	)

	syncLiveState := func(prog *ToolProgress, forceFlush bool) {
		mu.Lock()
		curContent := contentBuf.String()
		stepsCopy := append([]Step(nil), steps...)
		flushDirty = true
		shouldFlush := forceFlush || time.Since(lastFlushAt) >= 2*time.Second
		if shouldFlush {
			lastFlushAt = time.Now()
			flushDirty = false
		}
		mu.Unlock()

		stepsBytes, _ := MarshalJSONNoEscape(stepsCopy)
		stepsStr := string(stepsBytes)
		if stepsStr == "" || stepsStr == "null" {
			stepsStr = "[]"
		}
		ar.updateSnapshot(curContent, stepsStr, prog)
		if shouldFlush {
			_ = r.store.UpdateMessage(context.Background(), assistantMsg.ID, curContent, stepsStr, model, nil)
		}
	}
	_ = flushDirty

	upsertStep := func(st Step) {
		mu.Lock()
		var snapshot []Step
		updated := false
		for i := range steps {
			if st.ID != "" && steps[i].ID == st.ID {
				if st.Name != "" {
					steps[i].Name = st.Name
				}
				if st.Input != "" {
					steps[i].Input = st.Input
				}
				if st.Output != "" {
					steps[i].Output = st.Output
				}
				if st.Status != "" {
					steps[i].Status = st.Status
					if st.Status == "done" || st.Status == "error" {
						steps[i].Heartbeat = false
					}
				}
				if st.ElapsedSeconds > 0 {
					steps[i].ElapsedSeconds = st.ElapsedSeconds
				}
				updated = true
				break
			}
		}
		if !updated {
			if st.Name == "" {
				st.Name = "Step"
			}
			steps = append(steps, st)
		}
		snapshot = append([]Step(nil), steps...)
		mu.Unlock()

		syncLiveState(nil, false)
		r.emit("chat.step", map[string]any{
			"sessionId": sess.ID,
			"messageId": assistantMsg.ID,
			"steps":     snapshot,
		})
	}

	recordUsage := func(u Usage, isCumulative bool) {
		mu.Lock()
		if !isCumulative {
			if lastCallUsage == nil {
				uCopy := u
				lastCallUsage = &uCopy
			} else {
				if u.ContextWindow > lastCallUsage.ContextWindow {
					lastCallUsage.ContextWindow = u.ContextWindow
				}
				if u.InputTokens > 0 || u.CacheReadTokens > 0 || u.CacheCreationTokens > 0 {
					lastCallUsage.InputTokens = u.InputTokens
					lastCallUsage.CacheReadTokens = u.CacheReadTokens
					lastCallUsage.CacheCreationTokens = u.CacheCreationTokens
				}
				if u.OutputTokens > 0 {
					lastCallUsage.OutputTokens = u.OutputTokens
				}
			}
			uCopy := *lastCallUsage
			lastUsage = &uCopy
		} else {
			if lastCallUsage != nil {
				if u.ContextWindow > lastCallUsage.ContextWindow {
					lastCallUsage.ContextWindow = u.ContextWindow
				}
				uCopy := *lastCallUsage
				lastUsage = &uCopy
			} else {
				uCopy := u
				lastUsage = &uCopy
			}
		}
		snapshot := *lastUsage
		mu.Unlock()

		if fp := snapshot.ContextFootprint(); fp > 0 {
			_ = r.store.UpdateSessionContextTokens(context.Background(), sess.ID, fp)
			r.emit("session.usage", map[string]any{
				"sessionId":     sess.ID,
				"contextTokens": fp,
				"contextWindow": snapshot.ContextWindow,
				"usage":         snapshot,
			})
		}
	}

	updateTodos := func(todos []TodoItem) {
		todosBytes, _ := json.Marshal(todos)
		todosJSON := string(todosBytes)
		if todosJSON == "" || todosJSON == "null" {
			todosJSON = "[]"
		}
		todosPayload := todos
		if todosPayload == nil {
			todosPayload = []TodoItem{}
		}
		_ = r.store.UpdateSessionTodos(context.Background(), sess.ID, todosJSON)
		r.emit("session.todos", map[string]any{
			"sessionId": sess.ID,
			"todos":     todosPayload,
			"todosJson": todosJSON,
		})
	}

	var (
		waitErr    error
		handledACP bool
	)

	// Fast path: resident `traecli acp serve` eliminates cold-start latency (~2.5s/turn) and streams token-by-token.
	if prepared.ACPSpec != nil && r.acpPool != nil {
		acpPerm := prepared.TurnPermission
		if acpPerm == "" {
			acpPerm = permMode
		}
		acpOut := r.acpPool.RunTurn(
			ctx,
			sess.ID,
			*prepared.ACPSpec,
			sess.CLISession,
			acpPerm,
			prepared.AppendSystemPrompt,
			prepared.CLIPrompt,
			acpTurnCallbacks{
				OnLogLine: func(line string) {
					if logFile != nil {
						_, _ = logFile.WriteString("[acp] " + line)
					}
				},
				OnTextDelta: func(delta string) {
					mu.Lock()
					contentBuf.WriteString(delta)
					mu.Unlock()
					syncLiveState(nil, false)
					r.emit("chat.delta", map[string]any{
						"sessionId": sess.ID,
						"messageId": assistantMsg.ID,
						"delta":     delta,
					})
				},
				OnStepUpsert: upsertStep,
				OnTodosUpdate: updateTodos,
				OnUsage: recordUsage,
				OnPermissionDenied: func() {
					mu.Lock()
					permissionDenied = true
					mu.Unlock()
				},
				OnCLISessionID: func(sid string) {
					mu.Lock()
					cliSessID = sid
					mu.Unlock()
				},
			},
		)
		if acpOut.UsedACP {
			handledACP = true
			if acpOut.CLISession != "" {
				mu.Lock()
				cliSessID = acpOut.CLISession
				mu.Unlock()
			}
			waitErr = acpOut.Err
		} else if acpOut.Err != nil && logFile != nil {
			_, _ = logFile.WriteString(fmt.Sprintf("[acp-fallback] %v\n", acpOut.Err))
		}
	}

	if !handledACP {
		cmd := exec.CommandContext(ctx, spec.Executable, spec.Args...)
		cmd.Dir = spec.Cwd
		cmd.Env = spec.Env
		configureCmdSysProcAttr(cmd)

		stdoutPipe, err := cmd.StdoutPipe()
		if err != nil {
			r.finishWithError(sess, assistantMsg, model, startedAt, fmt.Sprintf("stdout pipe error: %v", err), nil)
			return
		}
		stderrPipe, err := cmd.StderrPipe()
		if err != nil {
			r.finishWithError(sess, assistantMsg, model, startedAt, fmt.Sprintf("stderr pipe error: %v", err), nil)
			return
		}

		job, jobErr := pty.NewJobObject()
		if jobErr == nil {
			ar.job = job
			defer job.Close()
		}

		if err := cmd.Start(); err != nil {
			r.finishWithError(sess, assistantMsg, model, startedAt, fmt.Sprintf("Failed to launch %s: %v", spec.Executable, err), nil)
			return
		}

		pid := cmd.Process.Pid
		if job != nil {
			_ = job.AssignPID(pid)
		}
		r.setSessionStatus(sess.ID, "running", &pid)

		var wg sync.WaitGroup
		wg.Add(2)

		// Read stdout line by line
		go func() {
			defer wg.Done()
			parser := NewStreamParserWithTodos(spec.Kind, initialTodos)
			reader := bufio.NewReaderSize(stdoutPipe, 64*1024)
			for {
				line, readErr := reader.ReadString('\n')
				if len(line) > 0 {
					if logFile != nil {
						_, _ = logFile.WriteString(line)
					}
					cleanLine := strings.TrimRight(line, "\r\n")
					parsed := parser.ParseLine(cleanLine)

					if parsed.CLISessionID != "" {
						mu.Lock()
						cliSessID = parsed.CLISessionID
						mu.Unlock()
					}
					if parsed.UsageNote != "" {
						mu.Lock()
						usageNote = parsed.UsageNote
						mu.Unlock()
					}
					if parsed.Usage != nil {
						recordUsage(*parsed.Usage, parsed.UsageIsCumulative)
					}
					if parsed.PermissionDenied {
						mu.Lock()
						permissionDenied = true
						mu.Unlock()
					}
					if len(parsed.Actions) > 0 {
						mu.Lock()
						streamActions = append(streamActions, parsed.Actions...)
						mu.Unlock()
					}
					if parsed.TodosUpdated {
						updateTodos(parsed.Todos)
					}
					if len(parsed.StepsUpsert) > 0 {
						for _, st := range parsed.StepsUpsert {
							upsertStep(st)
						}
					} else if parsed.StepUpsert != nil {
						upsertStep(*parsed.StepUpsert)
					}
					if parsed.Progress != nil {
						mu.Lock()
						stepUpdated := ApplyToolProgress(steps, *parsed.Progress)
						var snapshot []Step
						if stepUpdated {
							snapshot = append([]Step(nil), steps...)
						}
						mu.Unlock()
						if stepUpdated {
							r.emit("chat.step", map[string]any{
								"sessionId": sess.ID,
								"messageId": assistantMsg.ID,
								"steps":     snapshot,
							})
						}
						syncLiveState(parsed.Progress, false)
						r.emit("chat.progress", map[string]any{
							"sessionId":       sess.ID,
							"messageId":       assistantMsg.ID,
							"toolUseId":       parsed.Progress.ToolUseID,
							"parentToolUseId": parsed.Progress.ParentToolUseID,
							"toolName":        parsed.Progress.ToolName,
							"elapsedSeconds":  parsed.Progress.ElapsedSeconds,
							"heartbeat":       parsed.Progress.Heartbeat,
						})
					}
					if parsed.TextDelta != "" {
						mu.Lock()
						contentBuf.WriteString(parsed.TextDelta)
						mu.Unlock()
						syncLiveState(nil, false)
						r.emit("chat.delta", map[string]any{
							"sessionId": sess.ID,
							"messageId": assistantMsg.ID,
							"delta":     parsed.TextDelta,
						})
					}
					if parsed.ReplaceText != "" {
						mu.Lock()
						if strings.TrimSpace(contentBuf.String()) == "" {
							contentBuf.WriteString(parsed.ReplaceText)
							mu.Unlock()
							syncLiveState(nil, false)
							r.emit("chat.delta", map[string]any{
								"sessionId": sess.ID,
								"messageId": assistantMsg.ID,
								"delta":     parsed.ReplaceText,
							})
						} else {
							mu.Unlock()
						}
					}
				}
				if readErr != nil {
					if !errors.Is(readErr, io.EOF) {
						mu.Lock()
						stderrBuf.WriteString(readErr.Error() + "\n")
						mu.Unlock()
					}
					return
				}
			}
		}()

		// Read stderr
		go func() {
			defer wg.Done()
			scanner := bufio.NewScanner(stderrPipe)
			scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
			for scanner.Scan() {
				line := scanner.Text()
				if logFile != nil {
					_, _ = logFile.WriteString("[stderr] " + line + "\n")
				}
				mu.Lock()
				if stderrBuf.Len() < 32*1024 {
					stderrBuf.WriteString(line + "\n")
				}
				mu.Unlock()
			}
		}()

		wg.Wait()
		waitErr = cmd.Wait()
	}
	durationMs := time.Since(startedAt).Milliseconds()

	mu.Lock()
	finalContent := strings.TrimSpace(contentBuf.String())
	errText := strings.TrimSpace(stderrBuf.String())
	finalSteps := append([]Step(nil), steps...)
	finalCLISess := cliSessID
	note := usageNote
	finalUsage := lastUsage
	permDenied := permissionDenied
	finalActions := append([]Action(nil), streamActions...)
	mu.Unlock()

	if spec.Kind == "shell" {
		var sb strings.Builder
		if finalContent != "" {
			sb.WriteString("```powershell\n")
			sb.WriteString(finalContent)
			sb.WriteString("\n```")
		}
		if errText != "" {
			if sb.Len() > 0 {
				sb.WriteString("\n\n")
			}
			sb.WriteString("**stderr:**\n```text\n")
			sb.WriteString(errText)
			sb.WriteString("\n```")
		}
		if sb.Len() == 0 {
			sb.WriteString("*(command completed with no output)*")
		}
		finalContent = sb.String()
	} else {
		if ctx.Err() != nil {
			if finalContent == "" {
				finalContent = "*(Stopped by user)*"
			} else {
				finalContent += "\n\n*(Stopped by user)*"
			}
		} else if waitErr != nil {
			if finalContent == "" {
				if errText != "" {
					finalContent = fmt.Sprintf("**Command failed:**\n```text\n%s\n```", errText)
				} else {
					finalContent = fmt.Sprintf("**Command failed:** %v", waitErr)
				}
			} else if errText != "" {
				finalSteps = append(finalSteps, Step{
					ID:     "stderr",
					Kind:   "error",
					Name:   "stderr",
					Output: truncateStr(errText, 2000),
					Status: "error",
				})
			}
		} else if finalContent == "" && errText != "" {
			finalContent = fmt.Sprintf("```text\n%s\n```", errText)
		}
	}

	if note != "" {
		finalSteps = append(finalSteps, Step{
			ID:     "usage",
			Kind:   "info",
			Name:   "Usage",
			Output: note,
			Status: "done",
		})
	}

	// Determine clickable actions for this assistant turn.
	if spec.Kind != "shell" && ctx.Err() == nil {
		if !permDenied && DetectPermissionDeniedText(finalContent, errText, permMode) {
			permDenied = true
		}
		if permDenied {
			finalActions = PermissionDenialActions()
		} else if len(finalActions) == 0 {
			if choices := ExtractChoiceActions(finalContent); len(choices) > 0 {
				finalActions = choices
			}
		}
	}

	stepsBytes, _ := MarshalJSONNoEscape(finalSteps)
	stepsJSON := string(stepsBytes)
	if stepsJSON == "" || stepsJSON == "null" {
		stepsJSON = "[]"
	}

	actionsBytes, _ := MarshalJSONNoEscape(finalActions)
	actionsJSON := string(actionsBytes)
	if actionsJSON == "" || actionsJSON == "null" {
		actionsJSON = "[]"
	}

	// Fallback to cumulative char-based token estimate (~chars/3) if CLI omitted token stats,
	// so the context meter always shows a live, meaningful value instead of 0.
	if finalUsage == nil || finalUsage.ContextFootprint() == 0 {
		prevInChars := promptChars
		if priorMsgs, err := r.store.ListMessages(context.Background(), sess.ID); err == nil {
			sumChars := 0
			for _, pm := range priorMsgs {
				if pm.ID == assistantMsg.ID {
					continue
				}
				sumChars += len(pm.Content)
			}
			if sumChars > prevInChars {
				prevInChars = sumChars
			}
		}
		outChars := len(finalContent)
		for _, st := range finalSteps {
			outChars += len(st.Input) + len(st.Output)
		}
		estIn := EstimateTokensFromChars(prevInChars)
		estOut := EstimateTokensFromChars(outChars)
		if estIn > 0 || estOut > 0 {
			cw := 0
			if finalUsage != nil {
				cw = finalUsage.ContextWindow
			}
			finalUsage = &Usage{
				InputTokens:   estIn,
				OutputTokens:  estOut,
				ContextWindow: cw,
				Estimated:     true,
			}
		}
	}

	usageJSON := "{}"
	contextTokens := 0
	reportedWindow := 0
	if finalUsage != nil {
		contextTokens = finalUsage.ContextFootprint()
		reportedWindow = finalUsage.ContextWindow
		if ub, err := json.Marshal(finalUsage); err == nil && len(ub) > 0 {
			usageJSON = string(ub)
		}
	}

	_ = r.store.UpdateMessageFull(context.Background(), assistantMsg.ID, finalContent, stepsJSON, actionsJSON, usageJSON, model, &durationMs)
	if finalCLISess != "" {
		cs := finalCLISess
		_, _ = r.store.UpdateSessionFields(context.Background(), sess.ID, nil, nil, nil, &cs)
	}
	if contextTokens > 0 {
		_ = r.store.UpdateSessionContextTokens(context.Background(), sess.ID, contextTokens)
		r.emit("session.usage", map[string]any{
			"sessionId":     sess.ID,
			"contextTokens": contextTokens,
			"contextWindow": reportedWindow,
			"usage":         finalUsage,
		})
	}

	// Determine whether this turn needs blocking user attention (permission approval, blocking choice, question, or error).
	// Non-blocking next-step suggestions keep the session idle and never spam unread badges.
	hasBlockingAction := false
	for _, a := range finalActions {
		if !a.NonBlocking {
			hasBlockingAction = true
			break
		}
	}
	notifKind := ""
	nextStatus := "idle"
	if spec.Kind != "shell" && ctx.Err() == nil {
		if permDenied {
			notifKind = "permission"
			nextStatus = "waiting"
		} else if waitErr != nil {
			notifKind = "error"
		} else if hasBlockingAction {
			notifKind = "question"
			nextStatus = "waiting"
		} else if len(finalActions) == 0 && DetectQuestionPrompt(finalContent) {
			notifKind = "question"
			nextStatus = "waiting"
		}
	}

	r.setSessionStatus(sess.ID, nextStatus, nil)

	assistantMsg.Content = finalContent
	assistantMsg.StepsJSON = stepsJSON
	assistantMsg.ActionsJSON = actionsJSON
	assistantMsg.UsageJSON = usageJSON
	assistantMsg.Model = model
	assistantMsg.DurationMs = &durationMs
	r.emit("chat.done", map[string]any{
		"sessionId":  sess.ID,
		"message":    assistantMsg,
		"cliSession": finalCLISess,
	})

	if notifKind != "" {
		r.emitAttentionNotification(sess, notifKind, assistantMsg.ID, finalContent, finalActions)
	}

	// Notify parent Lead Agent automatically when a sub-worker finishes a turn.
	outcome := "succeeded"
	if ctx.Err() != nil {
		outcome = "stopped"
	} else if waitErr != nil {
		outcome = "failed"
	}
	r.notifyParentWorkerCompleted(sess, outcome, finalContent)
}

func (r *Runner) finishWithError(sess store.Session, msg store.Message, model string, startedAt time.Time, errText string, steps []Step) {
	dur := time.Since(startedAt).Milliseconds()
	if steps == nil {
		steps = []Step{}
	}
	stepsBytes, _ := MarshalJSONNoEscape(steps)
	msg.Content = fmt.Sprintf("**Error:** %s", errText)
	msg.StepsJSON = string(stepsBytes)
	msg.ActionsJSON = "[]"
	msg.UsageJSON = "{}"
	msg.Model = model
	msg.DurationMs = &dur

	_ = r.store.UpdateMessageFull(context.Background(), msg.ID, msg.Content, msg.StepsJSON, msg.ActionsJSON, msg.UsageJSON, model, &dur)
	r.setSessionStatus(sess.ID, "idle", nil)
	r.emit("chat.error", map[string]any{
		"sessionId": sess.ID,
		"message":   msg,
		"error":     errText,
	})
	r.emitAttentionNotification(sess, "error", msg.ID, errText, nil)
	r.notifyParentWorkerCompleted(sess, "failed", errText)
}

func (r *Runner) emitAttentionNotification(sess store.Session, kind, messageID, content string, actions []Action) {
	bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var repoID, repoName, branch string
	if r.store != nil {
		if wt, err := r.store.GetWorktree(bgCtx, sess.WorktreeID); err == nil {
			repoID = wt.RepoID
			branch = wt.Branch
			if repo, rErr := r.store.GetRepo(bgCtx, wt.RepoID); rErr == nil {
				repoName = repo.Name
			}
		}
	}
	if actions == nil {
		actions = []Action{}
	}
	r.emit("notification.created", map[string]any{
		"id":           "notif_" + uuid.NewString()[:12],
		"kind":         kind, // permission | question | error | worker_done
		"sessionId":    sess.ID,
		"worktreeId":   sess.WorktreeID,
		"repoId":       repoID,
		"repoName":     repoName,
		"branch":       branch,
		"sessionTitle": sess.Title,
		"sessionRole":  sess.Role,
		"messageId":    messageID,
		"summary":      compactWorkerSummary(content, 200),
		"actions":      actions,
		"read":         false,
		"createdAt":    time.Now().UnixMilli(),
	})
}

func (r *Runner) notifyParentWorkerCompleted(sess store.Session, outcome, finalContent string) {
	if sess.Role != "worker" || strings.TrimSpace(sess.ParentSessionID) == "" {
		return
	}

	bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Ensure parent Lead session still exists before inserting a completion card.
	parentSess, err := r.store.GetSession(bgCtx, sess.ParentSessionID)
	if err != nil {
		return
	}

	wt, wtErr := r.store.GetWorktree(bgCtx, sess.WorktreeID)
	branch := ""
	repoID := ""
	changedFiles, additions, deletions := 0, 0, 0
	if wtErr == nil {
		branch = wt.Branch
		repoID = wt.RepoID
		changedFiles, additions, deletions = r.currentDiffStats(bgCtx, wt.Path)
	}

	title := strings.TrimSpace(sess.Title)
	if title == "" && wtErr == nil {
		title = strings.TrimSpace(wt.Name)
	}
	if title == "" {
		title = sess.ID
	}

	summary := compactWorkerSummary(finalContent, 320)

	statusBadge := "已完成"
	if outcome == "failed" {
		statusBadge = "执行失败"
	} else if outcome == "stopped" {
		statusBadge = "已停止"
	}

	cfg := r.currentConfig()
	parentAd, hasParentAd := cfg.Adapters[parentSess.AdapterID]
	canAutoWake := cfg.LeadAutoReport &&
		hasParentAd &&
		adapter.EffectiveKind(parentAd) != "shell" &&
		(outcome == "succeeded" || outcome == "failed")

	reportMessageID := ""
	if !canAutoWake {
		var md strings.Builder
		md.WriteString(fmt.Sprintf("**子 Worker 回报 · %s**（%s）\n\n", title, statusBadge))
		if branch != "" {
			md.WriteString(fmt.Sprintf("- 分支：`%s`", branch))
		} else {
			md.WriteString(fmt.Sprintf("- 会话：`%s`", sess.ID))
		}
		if changedFiles > 0 {
			md.WriteString(fmt.Sprintf(" · 变更：%d 个文件 (`+%d` / `-%d`)", changedFiles, additions, deletions))
		} else {
			md.WriteString(" · 工作区暂无未提交变更")
		}
		md.WriteString("\n")
		if summary != "" {
			md.WriteString("\n> ")
			md.WriteString(strings.ReplaceAll(summary, "\n", "\n> "))
		}

		reviewPrompt := fmt.Sprintf(
			"子 Worker「%s」(%s，分支 %s) %s。请使用 worker read %s --tail 6 检查其改动与输出，并向我汇总审查结果。",
			title, sess.ID, branch, statusBadge, sess.ID,
		)
		actions := []Action{
			{
				ID:        "review-worker-" + sess.ID,
				Label:     "让主控汇总/审查",
				Style:     "primary",
				Kind:      "reply",
				ReplyText: reviewPrompt,
			},
			{
				ID:              "open-worker-" + sess.ID,
				Label:           "查看 Worker",
				Style:           "secondary",
				Kind:            "open_worker",
				WorkerSessionID: sess.ID,
				WorktreeID:      sess.WorktreeID,
			},
		}
		actionsBytes, _ := MarshalJSONNoEscape(actions)
		actionsJSON := string(actionsBytes)
		if actionsJSON == "" || actionsJSON == "null" {
			actionsJSON = "[]"
		}

		reportMsg := store.Message{
			ID:              "msg_" + uuid.NewString()[:12],
			SessionID:       parentSess.ID,
			Role:            "assistant",
			Content:         md.String(),
			StepsJSON:       "[]",
			ActionsJSON:     actionsJSON,
			AttachmentsJSON: "[]",
			UsageJSON:       "{}",
			Model:           "worker-report",
			CreatedAt:       time.Now().UnixMilli(),
		}
		if err := r.store.CreateMessage(bgCtx, reportMsg); err == nil {
			reportMessageID = reportMsg.ID
			r.emit("chat.message", reportMsg)
		}
	}

	r.emit("worker.completed", map[string]any{
		"sessionId":       sess.ID,
		"parentSessionId": parentSess.ID,
		"repoId":          repoID,
		"worktreeId":      sess.WorktreeID,
		"title":           title,
		"branch":          branch,
		"status":          "idle",
		"outcome":         outcome,
		"changedFiles":    changedFiles,
		"additions":       additions,
		"deletions":       deletions,
		"latestSummary":   summary,
		"reportMessageId": reportMessageID,
	})

	if canAutoWake {
		r.enqueueLeadWakeup(wakeupItem{
			ParentSessionID:  parentSess.ID,
			WorkerSessionID:  sess.ID,
			WorkerWorktreeID: sess.WorktreeID,
			WorkerTitle:      title,
			Branch:           branch,
			Outcome:          outcome,
			ChangedFiles:     changedFiles,
			Additions:        additions,
			Deletions:        deletions,
			Summary:          summary,
		})
	}
}

func (r *Runner) enqueueLeadWakeup(item wakeupItem) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.wakeupQueue[item.ParentSessionID] = append(r.wakeupQueue[item.ParentSessionID], item)
	if !r.wakeupBusy[item.ParentSessionID] {
		r.wakeupBusy[item.ParentSessionID] = true
		go r.drainLeadWakeups(item.ParentSessionID)
	}
	r.mu.Unlock()
}

func (r *Runner) drainLeadWakeups(parentSessionID string) {
	for {
		r.mu.Lock()
		if r.closed || len(r.wakeupQueue[parentSessionID]) == 0 {
			delete(r.wakeupBusy, parentSessionID)
			delete(r.wakeupQueue, parentSessionID)
			r.mu.Unlock()
			return
		}
		if ar, running := r.active[parentSessionID]; running {
			doneCh := ar.done
			closeCh := r.closeCh
			r.mu.Unlock()
			select {
			case <-doneCh:
				continue
			case <-closeCh:
				r.mu.Lock()
				delete(r.wakeupBusy, parentSessionID)
				r.mu.Unlock()
				return
			}
		}
		item := r.wakeupQueue[parentSessionID][0]
		r.wakeupQueue[parentSessionID] = r.wakeupQueue[parentSessionID][1:]
		r.mu.Unlock()

		if !r.currentConfig().LeadAutoReport {
			continue
		}

		ar, err := r.startLeadWakeupTurn(item)
		if err != nil || ar == nil {
			continue
		}

		select {
		case <-ar.done:
		case <-r.closeCh:
			return
		}
	}
}

func buildWorkerDonePrompt(item wakeupItem, lang string) string {
	var sb strings.Builder
	sb.WriteString("[worker_done]\n")
	if lang == "en" {
		sb.WriteString(fmt.Sprintf("Sub-worker: %s (session: %s)\n", item.WorkerTitle, item.WorkerSessionID))
		if item.Branch != "" {
			sb.WriteString(fmt.Sprintf("Branch: %s\n", item.Branch))
		}
		sb.WriteString(fmt.Sprintf("Outcome: %s\n", item.Outcome))
		if item.ChangedFiles > 0 {
			sb.WriteString(fmt.Sprintf("Changed files: %d (+%d / -%d)\n", item.ChangedFiles, item.Additions, item.Deletions))
		} else {
			sb.WriteString("Changed files: 0 (no uncommitted working tree changes)\n")
		}
		if item.Summary != "" {
			sb.WriteString("Summary:\n")
			sb.WriteString(item.Summary)
			sb.WriteString("\n")
		}
		sb.WriteString("\nPlease concisely report this sub-worker's result to the user in 2-4 sentences (outcome, full relative paths of changed/created files, key findings, and clear next options) in English. Call `cove worker read ")
		sb.WriteString(item.WorkerSessionID)
		sb.WriteString(" --tail 6` only if you need additional details.")
		return sb.String()
	}

	statusCN := "已完成"
	if item.Outcome == "failed" {
		statusCN = "执行失败"
	} else if item.Outcome == "stopped" {
		statusCN = "已停止"
	}
	sb.WriteString(fmt.Sprintf("子 Worker：%s（会话：%s）\n", item.WorkerTitle, item.WorkerSessionID))
	if item.Branch != "" {
		sb.WriteString(fmt.Sprintf("分支：%s\n", item.Branch))
	}
	sb.WriteString(fmt.Sprintf("执行状态：%s（%s）\n", statusCN, item.Outcome))
	if item.ChangedFiles > 0 {
		sb.WriteString(fmt.Sprintf("未提交变更：%d 个文件（+%d / -%d）\n", item.ChangedFiles, item.Additions, item.Deletions))
	} else {
		sb.WriteString("未提交变更：0 个文件（可能已提交或仅只读分析）\n")
	}
	if item.Summary != "" {
		sb.WriteString("子 Worker 最新摘要：\n")
		sb.WriteString(item.Summary)
		sb.WriteString("\n")
	}
	sb.WriteString("\n请用 2–4 句简洁简体中文向用户汇报此子 Worker 的成果（结果、产出/改动文件的完整相对路径、关键发现与下一步选项）。仅在摘要不足以准确汇报时，再调用 `cove worker read ")
	sb.WriteString(item.WorkerSessionID)
	sb.WriteString(" --tail 6` 查看详情。")
	return sb.String()
}

func buildWorkerDoneSystemNotice(item wakeupItem) string {
	statusText := "已完成"
	if item.Outcome == "failed" {
		statusText = "执行失败"
	} else if item.Outcome == "stopped" {
		statusText = "已停止"
	}
	parts := []string{fmt.Sprintf("子 Worker「%s」%s", item.WorkerTitle, statusText)}
	if item.Branch != "" {
		parts = append(parts, fmt.Sprintf("分支 %s", item.Branch))
	}
	if item.ChangedFiles > 0 {
		parts = append(parts, fmt.Sprintf("%d 个文件 (+%d/-%d)", item.ChangedFiles, item.Additions, item.Deletions))
	}
	return strings.Join(parts, " · ")
}

func (r *Runner) startLeadWakeupTurn(item wakeupItem) (*activeRun, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	parentSess, err := r.store.GetSession(ctx, item.ParentSessionID)
	if err != nil {
		return nil, err
	}
	wt, err := r.store.GetWorktree(ctx, parentSess.WorktreeID)
	if err != nil {
		return nil, err
	}
	cfg := r.currentConfig()
	ad, ok := cfg.Adapters[parentSess.AdapterID]
	if !ok || adapter.EffectiveKind(ad) == "shell" {
		return nil, nil
	}

	cliPrompt := buildWorkerDonePrompt(item, cfg.ResponseLanguage)
	prepared, err := r.BuildTurnSpec(parentSess, wt, ad, SendOptions{
		Prompt: cliPrompt,
	})
	if err != nil {
		return nil, err
	}

	runCtx, runCancel := context.WithCancel(context.Background())
	ar := &activeRun{
		cancel: runCancel,
		done:   make(chan struct{}),
	}

	// Atomically verify Lead is still idle before claiming it; if a user turn snuck in,
	// re-queue this wakeup at the head so we NEVER interrupt the user's active turn.
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		runCancel()
		close(ar.done)
		return nil, nil
	}
	if _, busy := r.active[parentSess.ID]; busy {
		r.wakeupQueue[parentSess.ID] = append([]wakeupItem{item}, r.wakeupQueue[parentSess.ID]...)
		r.mu.Unlock()
		runCancel()
		close(ar.done)
		return nil, nil
	}
	r.active[parentSess.ID] = ar
	r.mu.Unlock()

	actions := []Action{
		{
			ID:              "open-worker-" + item.WorkerSessionID,
			Label:           "查看 Worker",
			Style:           "secondary",
			Kind:            "open_worker",
			WorkerSessionID: item.WorkerSessionID,
			WorktreeID:      item.WorkerWorktreeID,
		},
	}
	actionsBytes, _ := MarshalJSONNoEscape(actions)
	actionsJSON := string(actionsBytes)
	if actionsJSON == "" || actionsJSON == "null" {
		actionsJSON = "[]"
	}

	now := time.Now().UnixMilli()
	sysMsg := store.Message{
		ID:              "msg_" + uuid.NewString()[:12],
		SessionID:       parentSess.ID,
		Role:            "system",
		Content:         buildWorkerDoneSystemNotice(item),
		StepsJSON:       "[]",
		ActionsJSON:     actionsJSON,
		AttachmentsJSON: "[]",
		UsageJSON:       "{}",
		Model:           "worker-done",
		CreatedAt:       now,
	}
	assistantMsg := store.Message{
		ID:              "msg_" + uuid.NewString()[:12],
		SessionID:       parentSess.ID,
		Role:            "assistant",
		Content:         "",
		StepsJSON:       "[]",
		ActionsJSON:     "[]",
		AttachmentsJSON: "[]",
		UsageJSON:       "{}",
		Model:           prepared.Model,
		CreatedAt:       now + 1,
	}
	ar.snapMu.Lock()
	ar.messageID = assistantMsg.ID
	ar.stepsJSON = "[]"
	ar.startedAt = now
	ar.updatedAt = now
	ar.snapMu.Unlock()

	if err := r.store.CreateMessage(ctx, sysMsg); err != nil {
		r.mu.Lock()
		if cur, ok := r.active[parentSess.ID]; ok && cur == ar {
			delete(r.active, parentSess.ID)
		}
		r.mu.Unlock()
		runCancel()
		close(ar.done)
		return nil, err
	}
	if err := r.store.CreateMessage(ctx, assistantMsg); err != nil {
		r.mu.Lock()
		if cur, ok := r.active[parentSess.ID]; ok && cur == ar {
			delete(r.active, parentSess.ID)
		}
		r.mu.Unlock()
		runCancel()
		close(ar.done)
		return nil, err
	}

	r.emit("chat.message", sysMsg)
	r.emit("chat.message", assistantMsg)

	go r.executeTurn(runCtx, ar, parentSess, prepared, assistantMsg, prepared.Model, prepared.Permission, len(prepared.CLIPrompt))
	return ar, nil
}

func compactWorkerSummary(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	var kept []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "```") {
			continue
		}
		kept = append(kept, t)
		if len(kept) >= 4 {
			break
		}
	}
	joined := strings.Join(kept, " ")
	runes := []rune(joined)
	if len(runes) <= maxRunes {
		return joined
	}
	return string(runes[:maxRunes]) + "…"
}

func (r *Runner) setSessionStatus(sessionID, status string, pid *int) {
	_ = r.store.UpdateSessionStatus(context.Background(), sessionID, status, pid, nil)
	r.emit("session.status", map[string]any{
		"sessionId": sessionID,
		"status":    status,
		"pid":       pid,
	})
}

func (r *Runner) emit(eventType string, payload any) {
	if r.publish != nil {
		r.publish(eventType, payload)
	}
}

// Stop cancels any active Chat turn for sessionID and terminates its Job Object.
func (r *Runner) Stop(sessionID string) {
	r.mu.Lock()
	ar, ok := r.active[sessionID]
	r.mu.Unlock()
	if !ok {
		return
	}
	if ar.job != nil {
		_ = ar.job.Close()
	}
	ar.cancel()
	select {
	case <-ar.done:
	case <-time.After(2 * time.Second):
	}
}

// ResetSession stops any active turn AND evicts any resident ACP worker for sessionID
// (used on message recall, context compact, adapter switch, and session deletion).
func (r *Runner) ResetSession(sessionID string) {
	r.Stop(sessionID)
	if r.acpPool != nil {
		r.acpPool.Evict(sessionID)
	}
}

// StopAll stops every active Chat turn and clears pending wakeups without permanently
// closing the runner (safe for in-process dataDir relocation).
func (r *Runner) StopAll() {
	r.mu.Lock()
	r.wakeupQueue = make(map[string][]wakeupItem)
	runs := make([]*activeRun, 0, len(r.active))
	for _, ar := range r.active {
		runs = append(runs, ar)
	}
	r.mu.Unlock()

	var wg sync.WaitGroup
	for _, ar := range runs {
		wg.Add(1)
		go func(run *activeRun) {
			defer wg.Done()
			if run.job != nil {
				_ = run.job.Close()
			}
			run.cancel()
			select {
			case <-run.done:
			case <-time.After(2 * time.Second):
			}
		}(ar)
	}
	wg.Wait()
	if r.acpPool != nil {
		r.acpPool.EvictAll()
	}
}

// CloseAll stops every active Chat turn and terminates all child Job Objects.
func (r *Runner) CloseAll() {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.closeCh)
	}
	r.mu.Unlock()
	r.StopAll()
	if r.acpPool != nil {
		r.acpPool.CloseAll()
	}
}
