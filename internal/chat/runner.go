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
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"cove/internal/adapter"
	"cove/internal/config"
	"cove/internal/pty"
	"cove/internal/store"
)

// EventPublisher broadcasts real-time chat and session updates to WebSocket clients.
type EventPublisher func(eventType string, payload any)

// ConfigProvider returns the current global Cove configuration snapshot.
type ConfigProvider func() config.Config

// DiffStatsProvider returns working-tree diff summary counts for a worktree path.
type DiffStatsProvider func(ctx context.Context, wtPath string) (changedFiles, additions, deletions int)

type activeRun struct {
	cancel context.CancelFunc
	job    *pty.JobObject
	done   chan struct{}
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
// with repository and isolated Lead home context.
func BuildLeadSystemPromptWithContext(exePath, repoName, repoPath, leadHome string) string {
	binHint := "cove"
	if base := strings.TrimSpace(filepath.Base(exePath)); base != "" && !strings.EqualFold(base, "cove.exe") && !strings.EqualFold(base, "cove") {
		binHint = fmt.Sprintf(`"$COVE_EXE" (binary: %s; plain "cove" also works if named cove.exe on PATH)`, base)
	}
	var ctxLines strings.Builder
	if strings.TrimSpace(repoName) != "" || strings.TrimSpace(repoPath) != "" {
		ctxLines.WriteString(fmt.Sprintf("Target repository: %s (path: %s)\n", strings.TrimSpace(repoName), strings.TrimSpace(repoPath)))
	}
	if strings.TrimSpace(leadHome) != "" {
		ctxLines.WriteString(fmt.Sprintf("Your isolated coordinator working directory: %s (NOT inside the Git repository).\n", strings.TrimSpace(leadHome)))
	}
	return fmt.Sprintf(`You are the Project Lead / Coordinator Agent for this repository.
%s
COORDINATOR ISOLATION & ORCHESTRATION RULES (NON-NEGOTIABLE):
1. You run in an isolated coordinator folder, NOT inside the Git repository. Edit, Write, NotebookEdit, Agent, and Skill tools are disabled on Lead by design so you stay responsive and never block the chat or pollute the main repository.
2. NEVER run builds, tests, git checkouts, code edits, conflict resolution, or code reviews directly yourself. Dispatch ALL engineering work — coding, bug fixes, refactoring, conflict resolution, builds/tests, AND code reviews — asynchronously to isolated Cove Git Worktree sub-workers:
   a) Check existing sub-workers first when relevant:
      - Git Bash / sh: "$COVE_EXE" worker list   (or: cove worker list)
      - PowerShell:    & "$env:COVE_EXE" worker list
   b) If a relevant sub-worker already exists, send follow-up instructions to it:
      - Git Bash / sh: "$COVE_EXE" worker send <session-id> --prompt "<clear follow-up>"
      - PowerShell:    & "$env:COVE_EXE" worker send <session-id> --prompt "<clear follow-up>"
   c) Otherwise start a new isolated Worktree sub-worker:
      - Git Bash / sh: "$COVE_EXE" worker start --name <short-kebab-name> --prompt "<clear self-contained spec>"
      - PowerShell:    & "$env:COVE_EXE" worker start --name <short-kebab-name> --prompt "<clear self-contained spec>"
      (Optional flags: --agent <adapterId> --model <model> --base <branch>)
3. NON-BLOCKING TURN RULE: After starting or updating worker(s), reply to the user in 1-2 concise sentences stating what you started (worker name, branch, and goal), then end your turn immediately. NEVER poll, sleep, or wait for workers — Cove will automatically wake you with a [worker_done] report when each sub-worker finishes.
4. When you receive an automatic [worker_done] wakeup report, summarize the worker's outcome, changed files, key findings, and clear next options concisely for the user (call "cove worker read <session-id> --tail 6" only if you need extra detail).
5. For status questions ("progress?", "status?"), run "cove worker list" or "cove worker read <session-id> --tail 6" and report concisely.
6. Pure conceptual Q&A can be answered directly.

Environment variables COVE_EXE, COVE_URL, COVE_TOKEN, COVE_REPO_ID, COVE_REPO_NAME, COVE_REPO_PATH, and COVE_PARENT_SESSION_ID are already configured (CLI: %s; the binary directory is also prepended to PATH).`, ctxLines.String(), binHint)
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
	Spec          adapter.CommandSpec
	DisplayPrompt string
	CLIPrompt     string
	Model         string
	Permission    string
	Effort        string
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

	// Build prompt passed to CLI (appending referenced workspace files & local attachment paths cleanly).
	cliPrompt := displayPrompt
	if cliPrompt == "" && len(opts.Attachments) > 0 {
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
			sb.WriteString("\n\n[Referenced workspace files — inspect these exact files:\n")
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
			sb.WriteString("\n\n[Attached images/files — inspect directly at these local paths:\n")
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
	var disallowedTools []string
	effectivePerm := permMode
	effectiveCwd := wt.Path

	// Enforce Orca-style Lead isolation: dedicated coordinator home directory (<dataDir>/leads/<repoId>),
	// physical tool guardrails (disallowing Edit, Write, NotebookEdit, Agent, Skill), and coordinator prompt.
	if sess.Role == "lead" {
		if cfg.LeadStrictOrchestration {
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
			appendSysPrompt = BuildLeadSystemPromptWithContext(exePath, repoName, repoPath, leadHomeHint)
			if cfg.LeadStrictOrchestration {
				disallowedTools = []string{"Edit", "Write", "NotebookEdit", "Agent", "Skill"}
				// In strict orchestration mode, Edit/Write/Agent/Skill are physically blocked anyway;
				// upgrade legacy acceptEdits so Bash can always run `cove worker ...` without approval errors.
				if effectivePerm == "acceptEdits" {
					effectivePerm = "bypassPermissions"
				}
			}
		}
	}

	spec, err := adapter.BuildChatSpecWithOptions(ad, effectiveCwd, adapter.ChatOptions{
		Prompt:             cliPrompt,
		Model:              model,
		CLISession:         sess.CLISession,
		PermissionMode:     effectivePerm,
		Effort:             effort,
		AppendSystemPrompt: appendSysPrompt,
		DisallowedTools:    disallowedTools,
	})
	if err != nil {
		return PreparedTurn{}, err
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
	}

	return PreparedTurn{
		Spec:          spec,
		DisplayPrompt: displayPrompt,
		CLIPrompt:     cliPrompt,
		Model:         model,
		Permission:    effectivePerm,
		Effort:        effort,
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
	spec := prepared.Spec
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

	runCtx, cancel := context.WithCancel(context.Background())
	ar := &activeRun{
		cancel: cancel,
		done:   make(chan struct{}),
	}

	r.mu.Lock()
	r.active[sess.ID] = ar
	r.mu.Unlock()

	go r.executeTurn(runCtx, ar, sess, spec, assistantMsg, model, permMode, len(cliPrompt))

	return TurnResult{
		UserMessage:      userMsg,
		AssistantMessage: assistantMsg,
	}, nil
}

func (r *Runner) executeTurn(
	ctx context.Context,
	ar *activeRun,
	sess store.Session,
	spec adapter.CommandSpec,
	assistantMsg store.Message,
	model string,
	permMode string,
	promptChars int,
) {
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
	)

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

		r.emit("chat.step", map[string]any{
			"sessionId": sess.ID,
			"messageId": assistantMsg.ID,
			"steps":     snapshot,
		})
	}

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
					mu.Lock()
					if !parsed.UsageIsCumulative {
						// Per-call assistant message.usage reflects the real active context window footprint.
						if lastCallUsage == nil {
							uCopy := *parsed.Usage
							lastCallUsage = &uCopy
						} else {
							if parsed.Usage.ContextWindow > lastCallUsage.ContextWindow {
								lastCallUsage.ContextWindow = parsed.Usage.ContextWindow
							}
							if parsed.Usage.InputTokens > 0 || parsed.Usage.CacheReadTokens > 0 || parsed.Usage.CacheCreationTokens > 0 {
								lastCallUsage.InputTokens = parsed.Usage.InputTokens
								lastCallUsage.CacheReadTokens = parsed.Usage.CacheReadTokens
								lastCallUsage.CacheCreationTokens = parsed.Usage.CacheCreationTokens
							}
							if parsed.Usage.OutputTokens > 0 {
								lastCallUsage.OutputTokens = parsed.Usage.OutputTokens
							}
						}
						uCopy := *lastCallUsage
						lastUsage = &uCopy
					} else {
						// Turn-level result/modelUsage is cumulative across multi-step tool loops.
						// Preserve contextWindow, and only adopt its token counts if no per-call usage was seen.
						if lastCallUsage != nil {
							if parsed.Usage.ContextWindow > lastCallUsage.ContextWindow {
								lastCallUsage.ContextWindow = parsed.Usage.ContextWindow
							}
							uCopy := *lastCallUsage
							lastUsage = &uCopy
						} else {
							uCopy := *parsed.Usage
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
					todosBytes, _ := json.Marshal(parsed.Todos)
					todosJSON := string(todosBytes)
					if todosJSON == "" || todosJSON == "null" {
						todosJSON = "[]"
					}
					todosPayload := parsed.Todos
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
	waitErr := cmd.Wait()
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

	r.setSessionStatus(sess.ID, "idle", nil)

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
	r.notifyParentWorkerCompleted(sess, "failed", errText)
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

func buildWorkerDonePrompt(item wakeupItem) string {
	var sb strings.Builder
	sb.WriteString("[worker_done]\n")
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
	sb.WriteString("\nPlease concisely report this sub-worker's result to the user in 2-4 sentences (outcome, key changes/findings, and clear next options). Call `cove worker read ")
	sb.WriteString(item.WorkerSessionID)
	sb.WriteString(" --tail 6` only if you need additional details.")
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

	cliPrompt := buildWorkerDonePrompt(item)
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

	go r.executeTurn(runCtx, ar, parentSess, prepared.Spec, assistantMsg, prepared.Model, prepared.Permission, len(prepared.CLIPrompt))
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

// CloseAll stops every active Chat turn and terminates all child Job Objects.
func (r *Runner) CloseAll() {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.closeCh)
	}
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
}
