package chat

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cove/internal/adapter"
	"cove/internal/config"
	"cove/internal/store"
)

func TestStreamParserClaudeEvents(t *testing.T) {
	p := NewStreamParser("claude")

	r1 := p.ParseLine(`{"type":"system","subtype":"init","session_id":"cli-sess-99"}`)
	if r1.CLISessionID != "cli-sess-99" {
		t.Fatalf("expected cli-sess-99, got %q", r1.CLISessionID)
	}

	r2 := p.ParseLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_1","name":"Read","input":{"path":"main.go"}}]}}`)
	if r2.StepUpsert == nil || r2.StepUpsert.Name != "Read" || r2.StepUpsert.Status != "running" {
		t.Fatalf("unexpected tool_use step: %+v", r2.StepUpsert)
	}

	r3 := p.ParseLine(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu_1","content":"package main","is_error":false}]}}`)
	if r3.StepUpsert == nil || r3.StepUpsert.ID != "tu_1" || r3.StepUpsert.Status != "done" {
		t.Fatalf("unexpected tool_result step: %+v", r3.StepUpsert)
	}

	r4 := p.ParseLine(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"All set!"}}`)
	if r4.TextDelta != "All set!" {
		t.Fatalf("expected delta 'All set!', got %q", r4.TextDelta)
	}

	r5 := p.ParseLine(`{"type":"result","session_id":"cli-sess-99","usage":{"input_tokens":120,"output_tokens":45}}`)
	if r5.UsageNote == "" {
		t.Fatalf("expected usage note")
	}
}

func TestStreamParserTraeFallback(t *testing.T) {
	p := NewStreamParser("trae")
	r1 := p.ParseLine(`[Read] internal/config/config.go`)
	if r1.StepUpsert == nil || r1.StepUpsert.Name != "Read" {
		t.Fatalf("expected Read step, got %+v", r1.StepUpsert)
	}
	r2 := p.ParseLine(`Hello from Trae`)
	if r2.TextDelta != "Hello from Trae\n" {
		t.Fatalf("unexpected fallback text: %q", r2.TextDelta)
	}
}

func TestStreamParserPermissionDenialsAndUsage(t *testing.T) {
	p := NewStreamParser("claude")

	// Result event containing permission_denials and modelUsage
	r := p.ParseLine(`{"type":"result","session_id":"s-1","permission_denials":[{"tool_name":"Bash","tool_use_id":"tu_9"}],"usage":{"input_tokens":1200,"output_tokens":340,"cache_read_input_tokens":800},"modelUsage":{"claude-sonnet-4-6":{"contextWindow":200000}}}`)
	if !r.PermissionDenied {
		t.Fatalf("expected PermissionDenied=true from permission_denials")
	}
	if r.Usage == nil || r.Usage.InputTokens != 1200 || r.Usage.OutputTokens != 340 || r.Usage.CacheReadTokens != 800 || r.Usage.ContextWindow != 200000 {
		t.Fatalf("unexpected parsed usage: %+v", r.Usage)
	}

	actions := PermissionDenialActions()
	if len(actions) != 3 || actions[0].ID != "allow-bash-continue" || actions[0].Kind != "set_permission_and_reply" || actions[0].PermissionMode != "bypassPermissions" {
		t.Fatalf("unexpected PermissionDenialActions: %+v", actions)
	}

	// Tool error mentioning permission denial
	rErr := p.ParseLine(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu_9","content":"Claude requested permissions to use Bash, but you haven't granted it yet.","is_error":true}]}}`)
	if !rErr.PermissionDenied {
		t.Fatalf("expected PermissionDenied=true from denied tool_result")
	}
}

func TestStreamParserTodosAndAskUserQuestion(t *testing.T) {
	p := NewStreamParser("claude")

	// TodoWrite
	r1 := p.ParseLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_todo","name":"TodoWrite","input":{"todos":[{"content":"检查仓库结构","status":"completed"},{"content":"修复列表编号","status":"in_progress","activeForm":"正在修复列表编号"},{"content":"运行单元测试","status":"pending"}]}}]}}`)
	if !r1.TodosUpdated || len(r1.Todos) != 3 {
		t.Fatalf("expected 3 todos from TodoWrite, got updated=%v todos=%+v", r1.TodosUpdated, r1.Todos)
	}
	if r1.Todos[0].Status != "completed" || r1.Todos[1].Status != "in_progress" || r1.Todos[2].Status != "pending" {
		t.Fatalf("unexpected todo statuses: %+v", r1.Todos)
	}

	// TaskCreate + TaskUpdate
	p2 := NewStreamParser("claude")
	rc := p2.ParseLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_c1","name":"TaskCreate","input":{"subject":"Build frontend","activeForm":"Building frontend"}}]}}`)
	if !rc.TodosUpdated || len(rc.Todos) != 1 || rc.Todos[0].ID != "1" || rc.Todos[0].Status != "pending" {
		t.Fatalf("unexpected TaskCreate result: %+v", rc)
	}
	ru := p2.ParseLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_u1","name":"TaskUpdate","input":{"taskId":"1","status":"completed"}}]}}`)
	if !ru.TodosUpdated || len(ru.Todos) != 1 || ru.Todos[0].Status != "completed" {
		t.Fatalf("unexpected TaskUpdate result: %+v", ru)
	}

	// AskUserQuestion
	ra := p.ParseLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_ask","name":"AskUserQuestion","input":{"questions":[{"question":"Which mode?","options":[{"label":"Plan only","description":"Read-only analysis"},{"label":"Apply edits","description":"Write files"}]}]}}]}}`)
	if len(ra.Actions) != 2 || ra.Actions[0].Label != "Plan only" || ra.Actions[0].Kind != "reply" {
		t.Fatalf("unexpected AskUserQuestion actions: %+v", ra.Actions)
	}
}

func TestExtractChoiceActions(t *testing.T) {
	sample := `需要你操作（任选其一）：

1. **允许执行命令（Bash）**：授予命令执行权限后继续构建。
   - 会自动运行 go test
   - 会检查输出日志
2. **仅修改代码不运行命令**：保留当前编辑权限。
   - 不执行任何 shell 命令
3. **切到原始终端手动运行**：在 ConPTY 终端里自行调试。`

	actions := ExtractChoiceActions(sample)
	if len(actions) != 3 {
		t.Fatalf("expected 3 choice actions, got %d: %+v", len(actions), actions)
	}
	if actions[0].Kind != "set_permission_and_reply" || actions[0].PermissionMode != "bypassPermissions" {
		t.Fatalf("expected option 1 to unlock bypassPermissions, got %+v", actions[0])
	}
	if actions[1].Kind != "reply" {
		t.Fatalf("expected option 2 to be reply, got %+v", actions[1])
	}
	if actions[2].Kind != "switch_terminal" {
		t.Fatalf("expected option 3 to be switch_terminal, got %+v", actions[2])
	}
}

func TestStreamParserAllUsageFormatsAndFootprint(t *testing.T) {
	// 1. Claude / DeepSeek assistant message.usage with cache creation & cache read
	p := NewStreamParser("claude-deepseek")
	r1 := p.ParseLine(`{"type":"assistant","message":{"content":[{"type":"text","text":"Hi"}],"usage":{"input_tokens":1500,"cache_read_input_tokens":9000,"cache_creation_input_tokens":1200,"output_tokens":350}}}`)
	if r1.Usage == nil {
		t.Fatalf("expected usage from assistant message.usage")
	}
	wantFP := 1500 + 9000 + 1200 + 350
	if got := r1.Usage.ContextFootprint(); got != wantFP {
		t.Fatalf("ContextFootprint() = %d, want %d", got, wantFP)
	}

	// 2. Claude result event with modelUsage camelCase + contextWindow
	r2 := p.ParseLine(`{"type":"result","modelUsage":{"deepseek-chat":{"inputTokens":2400,"outputTokens":600,"cacheReadInputTokens":11000,"cacheCreationInputTokens":200,"contextWindow":128000}}}`)
	if r2.Usage == nil || r2.Usage.ContextWindow != 128000 || r2.Usage.ContextFootprint() != 14200 {
		t.Fatalf("unexpected modelUsage parse: %+v", r2.Usage)
	}

	// 3. Codex turn.completed with OpenAI-style prompt_tokens / completion_tokens / cached_tokens
	pc := NewStreamParser("codex")
	r3 := pc.ParseLine(`{"type":"turn.completed","usage":{"prompt_tokens":4200,"completion_tokens":800,"prompt_tokens_details":{"cached_tokens":1000}}}`)
	if r3.Usage == nil || r3.Usage.InputTokens != 4200 || r3.Usage.OutputTokens != 800 || r3.Usage.CacheReadTokens != 1000 {
		t.Fatalf("unexpected codex usage parse: %+v", r3.Usage)
	}
	if r3.Usage.ContextFootprint() != 6000 {
		t.Fatalf("unexpected codex footprint: %d", r3.Usage.ContextFootprint())
	}

	// 4. Gemini stream-json usageMetadata (promptTokenCount / candidatesTokenCount)
	pg := NewStreamParser("gemini")
	r4 := pg.ParseLine(`{"type":"result","usageMetadata":{"promptTokenCount":8500,"candidatesTokenCount":1200,"cachedContentTokenCount":300}}`)
	if r4.Usage == nil || r4.Usage.InputTokens != 8500 || r4.Usage.OutputTokens != 1200 || r4.Usage.CacheReadTokens != 300 {
		t.Fatalf("unexpected gemini usage parse: %+v", r4.Usage)
	}

	// 5. Char estimate fallback helper
	if got := EstimateTokensFromChars(300); got != 100 {
		t.Fatalf("EstimateTokensFromChars(300) = %d, want 100", got)
	}
}

func TestRunnerCharFallbackContextTokensAndPersistence(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "cove.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	repo := store.Repo{ID: "r1", Name: "demo", RootPath: tmp, DefaultBranch: "main"}
	_ = st.CreateRepo(ctx, repo)
	wt := store.Worktree{ID: "w1", RepoID: "r1", Name: "wt", Branch: "main", Path: tmp}
	_ = st.CreateWorktree(ctx, wt)
	sess := store.Session{
		ID:         "s_shell",
		WorktreeID: "w1",
		AdapterID:  "shell",
		Title:      "PowerShell",
		Status:     "idle",
		Mode:       "chat",
		LogPath:    filepath.Join(tmp, "s_shell.log"),
	}
	_ = st.CreateSession(ctx, sess)

	var (
		mu         sync.Mutex
		sawUsageEv bool
		doneCh     = make(chan struct{})
	)
	runner := NewRunner(st, func(ev string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		if ev == "session.usage" {
			sawUsageEv = true
		}
		if ev == "chat.done" || ev == "chat.error" {
			select {
			case <-doneCh:
			default:
				close(doneCh)
			}
		}
	})
	defer runner.CloseAll()

	shellAd := config.DefaultAdapters()["shell"]
	_, err = runner.SendTurn(ctx, sess, wt, shellAd, SendOptions{
		Prompt: "Write-Output 'COVE_USAGE_FALLBACK_TEST_OUTPUT_12345'",
	})
	if err != nil {
		t.Fatalf("SendTurn shell: %v", err)
	}

	select {
	case <-doneCh:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for shell turn")
	}

	updatedSess, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if updatedSess.ContextTokens <= 0 {
		t.Fatalf("expected non-zero estimated ContextTokens, got %d", updatedSess.ContextTokens)
	}
	mu.Lock()
	gotUsageEv := sawUsageEv
	mu.Unlock()
	if !gotUsageEv {
		t.Fatalf("expected session.usage WS event to be emitted")
	}

	msgs, err := st.ListMessages(ctx, sess.ID)
	if err != nil || len(msgs) < 2 {
		t.Fatalf("ListMessages: %+v err=%v", msgs, err)
	}
	var u Usage
	if err := json.Unmarshal([]byte(msgs[1].UsageJSON), &u); err != nil {
		t.Fatalf("unmarshal assistant usageJson: %v (%s)", err, msgs[1].UsageJSON)
	}
	if !u.Estimated || u.ContextFootprint() <= 0 {
		t.Fatalf("expected estimated usage on assistant message, got %+v", u)
	}
}

func TestStepInputMarshalingDoesNotEscapeHTML(t *testing.T) {
	p := NewStreamParser("claude")
	line := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu_bash","name":"Bash","input":{"command":"echo hi > out.txt && cat < out.txt","description":"Write & read file"}}]}}`
	r := p.ParseLine(line)
	if r.StepUpsert == nil {
		t.Fatalf("expected Bash step")
	}
	in := r.StepUpsert.Input
	if strings.Contains(in, `\u003e`) || strings.Contains(in, `\u003c`) || strings.Contains(in, `\u0026`) {
		t.Fatalf("step input must not HTML-escape >, <, &: %s", in)
	}
	if !strings.Contains(in, "echo hi > out.txt && cat < out.txt") {
		t.Fatalf("expected raw shell redirect/ampersand in step input, got %s", in)
	}

	stepsBytes, err := MarshalJSONNoEscape([]Step{*r.StepUpsert})
	if err != nil {
		t.Fatalf("MarshalJSONNoEscape: %v", err)
	}
	stepsJSON := string(stepsBytes)
	if strings.Contains(stepsJSON, `\u003e`) || strings.Contains(stepsJSON, `\u003c`) || strings.Contains(stepsJSON, `\u0026`) {
		t.Fatalf("stepsJSON must not HTML-escape >, <, &: %s", stepsJSON)
	}
}

func TestLeadBuildTurnSpecOrchestrationGuardrailsAndEnv(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	repoRoot := filepath.Join(tmp, "my-project")
	workerWtPath := filepath.Join(dataDir, "workspaces", "my-project", "fix-auth")
	_ = os.MkdirAll(repoRoot, 0o755)
	_ = os.MkdirAll(workerWtPath, 0o755)

	st, err := store.Open(filepath.Join(tmp, "cove.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	_ = st.CreateRepo(ctx, store.Repo{
		ID:            "repo_abc",
		Name:          "my-project",
		RootPath:      repoRoot,
		DefaultBranch: "main",
	})

	shellExe, ok := adapter.ResolveCommand(config.DefaultAdapters()["shell"])
	if !ok {
		t.Fatal("powershell not found")
	}

	claudeAd := config.DefaultAdapters()["claude"]
	claudeAd.Command = shellExe

	fakeExeDir := filepath.Join(tmp, "bin")
	fakeExe := filepath.Join(fakeExeDir, "cove.exe")

	cfg := config.DefaultConfig()
	cfg.LeadStrictOrchestration = true

	runner := NewRunner(st, nil)
	runner.SetDataDir(dataDir)
	runner.SetServerRuntime("http://127.0.0.1:45678", "tok_secret_99", fakeExe)
	runner.SetConfigProvider(func() config.Config { return cfg })

	wt := store.Worktree{ID: "wt_lead_1", RepoID: "repo_abc", Name: "主控 Agent", Branch: "main", Path: repoRoot, IsLead: true}
	leadSess := store.Session{
		ID:             "sess_lead_1",
		WorktreeID:     wt.ID,
		AdapterID:      "claude",
		Role:           "lead",
		Model:          "claude-sonnet-4-6",
		PermissionMode: "acceptEdits", // legacy session should upgrade under strict Lead mode
		CLISession:     "cli-resume-42",
		ContextWindow:  200000,
	}

	prep, err := runner.BuildTurnSpec(leadSess, wt, claudeAd, SendOptions{Prompt: "重构登录模块"})
	if err != nil {
		t.Fatalf("BuildTurnSpec: %v", err)
	}

	assertArgPair := func(args []string, flag string) string {
		t.Helper()
		for i := 0; i < len(args)-1; i++ {
			if args[i] == flag {
				return args[i+1]
			}
		}
		t.Fatalf("flag %s not found in args: %v", flag, args)
		return ""
	}

	// Lead must run inside isolated coordinator home (<dataDir>/leads/<repoId>), NOT repoRoot.
	wantLeadHome := filepath.Join(dataDir, "leads", "repo_abc")
	if prep.Spec.Cwd != wantLeadHome {
		t.Fatalf("Lead Spec.Cwd = %q, want %q", prep.Spec.Cwd, wantLeadHome)
	}
	if info, statErr := os.Stat(wantLeadHome); statErr != nil || !info.IsDir() {
		t.Fatalf("expected isolated Lead home dir %q to be created, err=%v", wantLeadHome, statErr)
	}

	// Must pass --append-system-prompt even on --resume turns, with Cove coordinator rules & Chinese enforcement & --autocompact.
	assertArgPair(prep.Spec.Args, "--resume")
	assertArgPair(prep.Spec.Args, "--autocompact")
	sysPrompt := assertArgPair(prep.Spec.Args, "--append-system-prompt")
	if !strings.Contains(sysPrompt, "worker start") || !strings.Contains(sysPrompt, "严禁轮询") || !strings.Contains(sysPrompt, "[worker_done]") || !strings.Contains(sysPrompt, "简体中文") {
		t.Fatalf("unexpected Lead system prompt: %s", sysPrompt)
	}

	// Must physically restrict built-in tools (--tools + --disallowedTools) and allow Bash via bypassPermissions.
	if got := assertArgPair(prep.Spec.Args, "--tools"); got != "Bash,PowerShell,Read,Glob,Grep" {
		t.Fatalf("--tools = %q, want Bash,PowerShell,Read,Glob,Grep", got)
	}
	if got := assertArgPair(prep.Spec.Args, "--disallowedTools"); got != "Edit,Write,NotebookEdit,Agent,Task,Skill,EnterWorktree,Workflow,TeamCreate" {
		t.Fatalf("--disallowedTools = %q, want Edit,Write,NotebookEdit,Agent,Task,Skill,EnterWorktree,Workflow,TeamCreate", got)
	}
	// On resumed Lead sessions, a concise coordinator reminder must be prepended to CLIPrompt
	// (while DisplayPrompt remains untouched) so legacy snapshotted sessions still dispatch sub-workers.
	if prep.DisplayPrompt != "重构登录模块" {
		t.Fatalf("DisplayPrompt = %q, want raw user prompt", prep.DisplayPrompt)
	}
	if !strings.Contains(prep.CLIPrompt, "worker start") || !strings.Contains(prep.CLIPrompt, "重构登录模块") {
		t.Fatalf("expected resumed Lead CLIPrompt to include coordinator reminder + user request, got %q", prep.CLIPrompt)
	}
	// Wakeup [worker_done] prompts must NOT get the user-request reminder prepended.
	wakeupPrep, err := runner.BuildTurnSpec(leadSess, wt, claudeAd, SendOptions{Prompt: "[worker_done]\n子 Worker: fix-auth"})
	if err != nil {
		t.Fatalf("BuildTurnSpec wakeup: %v", err)
	}
	if strings.Contains(wakeupPrep.CLIPrompt, "[Cove 主控提醒]") || strings.Contains(wakeupPrep.CLIPrompt, "[Cove Lead]") {
		t.Fatalf("wakeup prompt should not include resume reminder: %q", wakeupPrep.CLIPrompt)
	}
	if got := assertArgPair(prep.Spec.Args, "--permission-mode"); got != "bypassPermissions" {
		t.Fatalf("--permission-mode = %q, want bypassPermissions", got)
	}
	if !slices.Contains(prep.Spec.Args, "--dangerously-skip-permissions") {
		t.Fatalf("expected --dangerously-skip-permissions in Lead args: %v", prep.Spec.Args)
	}

	// Child env must include COVE_* vars including COVE_REPO_PATH & COVE_REPO_NAME and exe dir on PATH.
	envCheck := map[string]string{
		"COVE_EXE":               fakeExe,
		"COVE_URL":               "http://127.0.0.1:45678",
		"COVE_TOKEN":             "tok_secret_99",
		"COVE_REPO_ID":           "repo_abc",
		"COVE_REPO_PATH":         repoRoot,
		"COVE_REPO_NAME":         "my-project",
		"COVE_PARENT_SESSION_ID": "sess_lead_1",
	}
	for k, want := range envCheck {
		if got := findEnvValueCaseInsensitive(prep.Spec.Env, k); got != want {
			t.Fatalf("env %s = %q, want %q", k, got, want)
		}
	}
	pathVal := findEnvValueCaseInsensitive(prep.Spec.Env, "PATH")
	if !strings.Contains(strings.ToLower(pathVal), strings.ToLower(fakeExeDir)) {
		t.Fatalf("expected %s to be on child PATH, got %q", fakeExeDir, pathVal)
	}

	// Sub-worker session must NOT disable tools and MUST run in worktree.Path.
	workerWt := store.Worktree{ID: "wt_worker_1", RepoID: "repo_abc", Name: "fix-auth", Branch: "cove/fix-auth", Path: workerWtPath}
	workerSess := store.Session{
		ID:              "sess_worker_1",
		WorktreeID:      workerWt.ID,
		AdapterID:       "claude",
		Role:            "worker",
		ParentSessionID: leadSess.ID,
		Model:           "claude-sonnet-4-6",
	}
	workerPrep, err := runner.BuildTurnSpec(workerSess, workerWt, claudeAd, SendOptions{Prompt: "run code review and fix auth"})
	if err != nil {
		t.Fatalf("BuildTurnSpec worker: %v", err)
	}
	if workerPrep.Spec.Cwd != workerWtPath {
		t.Fatalf("Worker Spec.Cwd = %q, want %q", workerPrep.Spec.Cwd, workerWtPath)
	}
	if slices.Contains(workerPrep.Spec.Args, "--tools") {
		t.Fatalf("sub-worker must NOT restrict --tools: %v", workerPrep.Spec.Args)
	}
	if slices.Contains(workerPrep.Spec.Args, "--disallowedTools") {
		t.Fatalf("sub-worker must NOT disable tools: %v", workerPrep.Spec.Args)
	}
	// Worker gets its own lightweight worker guardrail (language + no nested git worktree add), NOT Lead coordinator prompt.
	workerSysPrompt := assertArgPair(workerPrep.Spec.Args, "--append-system-prompt")
	if strings.Contains(workerSysPrompt, "worker start") {
		t.Fatalf("sub-worker must NOT inherit Lead coordinator system prompt: %s", workerSysPrompt)
	}
	if !strings.Contains(workerSysPrompt, "git worktree add") || !strings.Contains(workerSysPrompt, "简体中文") {
		t.Fatalf("expected worker isolation & language prompt, got: %s", workerSysPrompt)
	}
	if got := assertArgPair(workerPrep.Spec.Args, "--permission-mode"); got != "bypassPermissions" {
		t.Fatalf("worker --permission-mode = %q, want bypassPermissions", got)
	}

	// When leadStrictOrchestration is disabled, --disallowedTools should not be passed and Cwd is repoRoot.
	cfg.LeadStrictOrchestration = false
	prepRelaxed, err := runner.BuildTurnSpec(leadSess, wt, claudeAd, SendOptions{Prompt: "quick check"})
	if err != nil {
		t.Fatalf("BuildTurnSpec relaxed: %v", err)
	}
	if prepRelaxed.Spec.Cwd != repoRoot {
		t.Fatalf("relaxed Lead Spec.Cwd = %q, want %q", prepRelaxed.Spec.Cwd, repoRoot)
	}
	if slices.Contains(prepRelaxed.Spec.Args, "--disallowedTools") {
		t.Fatalf("did not expect --disallowedTools when leadStrictOrchestration=false: %v", prepRelaxed.Spec.Args)
	}
	assertArgPair(prepRelaxed.Spec.Args, "--append-system-prompt")
}

func TestSubWorkerCompletionCallbackAndConcurrentLeadTurn(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "cove.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	repo := store.Repo{ID: "repo_1", Name: "demo", RootPath: tmp, DefaultBranch: "main"}
	_ = st.CreateRepo(ctx, repo)
	leadWt := store.Worktree{ID: "wt_lead", RepoID: "repo_1", Name: "主控 Agent", Branch: "main", Path: tmp, IsLead: true}
	workerWt := store.Worktree{ID: "wt_worker", RepoID: "repo_1", Name: "fix-auth", Branch: "cove/fix-auth", Path: filepath.Join(tmp, "wt_worker")}
	_ = st.CreateWorktree(ctx, leadWt)
	_ = st.CreateWorktree(ctx, workerWt)

	leadSess := store.Session{
		ID:         "sess_lead",
		WorktreeID: leadWt.ID,
		AdapterID:  "shell",
		Title:      "主控 Agent",
		Status:     "idle",
		Mode:       "chat",
		Role:       "lead",
		LogPath:    filepath.Join(tmp, "lead.log"),
	}
	workerSess := store.Session{
		ID:              "sess_worker",
		WorktreeID:      workerWt.ID,
		AdapterID:       "shell",
		Title:           "fix-auth",
		Status:          "idle",
		Mode:            "chat",
		Role:            "worker",
		ParentSessionID: leadSess.ID,
		LogPath:         filepath.Join(tmp, "worker.log"),
	}
	_ = st.CreateSession(ctx, leadSess)
	_ = st.CreateSession(ctx, workerSess)

	var (
		mu              sync.Mutex
		workerCompleted map[string]any
		leadDoneCh      = make(chan struct{})
		workerDoneCh    = make(chan struct{})
		workerRunningCh = make(chan struct{})
	)

	runner := NewRunner(st, func(ev string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		switch ev {
		case "session.status":
			if m, ok := payload.(map[string]any); ok && m["sessionId"] == workerSess.ID && m["status"] == "running" {
				select {
				case <-workerRunningCh:
				default:
					close(workerRunningCh)
				}
			}
		case "chat.done":
			if m, ok := payload.(map[string]any); ok && m["sessionId"] == leadSess.ID {
				select {
				case <-leadDoneCh:
				default:
					close(leadDoneCh)
				}
			}
		case "worker.completed":
			if m, ok := payload.(map[string]any); ok && m["sessionId"] == workerSess.ID {
				workerCompleted = m
				select {
				case <-workerDoneCh:
				default:
					close(workerDoneCh)
				}
			}
		}
	})
	defer runner.CloseAll()

	runner.SetDiffStatsProvider(func(_ context.Context, _ string) (int, int, int) {
		return 2, 42, 7
	})

	shellAd := config.DefaultAdapters()["shell"]

	// 1. Start a slower sub-worker turn running in the background.
	// Use tmp as Cwd since workerWt.Path doesn't exist on disk in this unit test.
	workerWtForRun := workerWt
	workerWtForRun.Path = tmp
	if _, err := runner.SendTurn(ctx, workerSess, workerWtForRun, shellAd, SendOptions{
		Prompt: "Start-Sleep -Seconds 2; Write-Output 'SUBWORKER_COMPLETE_MARKER'",
	}); err != nil {
		t.Fatalf("SendTurn worker: %v", err)
	}

	// Wait until child worker is actively running.
	select {
	case <-workerRunningCh:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for sub-worker to start running")
	}

	// 2. Execute a Lead turn concurrently while the child worker is still running.
	if _, err := runner.SendTurn(ctx, leadSess, leadWt, shellAd, SendOptions{
		Prompt: "Write-Output 'LEAD_CONCURRENT_REPLY'",
	}); err != nil {
		t.Fatalf("SendTurn lead while worker running: %v", err)
	}

	// Lead turn must complete while worker is running (non-blocking per-session execution).
	select {
	case <-leadDoneCh:
	case <-time.After(10 * time.Second):
		t.Fatal("Lead turn was blocked while child worker was running")
	}

	// 3. Wait for sub-worker to finish and emit worker.completed.
	select {
	case <-workerDoneCh:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for worker.completed event")
	}

	mu.Lock()
	ev := workerCompleted
	mu.Unlock()
	if ev == nil {
		t.Fatal("expected worker.completed payload")
	}
	if ev["parentSessionId"] != leadSess.ID || ev["branch"] != "cove/fix-auth" || ev["outcome"] != "succeeded" {
		t.Fatalf("unexpected worker.completed payload: %+v", ev)
	}
	if ev["changedFiles"] != 2 || ev["additions"] != 42 || ev["deletions"] != 7 {
		t.Fatalf("unexpected diff stats in worker.completed: %+v", ev)
	}
	if summary, _ := ev["latestSummary"].(string); !strings.Contains(summary, "SUBWORKER_COMPLETE_MARKER") {
		t.Fatalf("expected worker summary to contain marker, got %q", summary)
	}

	// 4. Verify Lead session has both its own concurrent turn AND the structured worker completion card.
	leadMsgs, err := st.ListMessages(ctx, leadSess.ID)
	if err != nil {
		t.Fatalf("ListMessages lead: %v", err)
	}
	var sawLeadReply, sawWorkerReport bool
	for _, m := range leadMsgs {
		if strings.Contains(m.Content, "LEAD_CONCURRENT_REPLY") {
			sawLeadReply = true
		}
		if m.Model == "worker-report" {
			sawWorkerReport = true
			if !strings.Contains(m.Content, "cove/fix-auth") || !strings.Contains(m.Content, "SUBWORKER_COMPLETE_MARKER") {
				t.Fatalf("unexpected worker-report content: %s", m.Content)
			}
			var acts []Action
			if err := json.Unmarshal([]byte(m.ActionsJSON), &acts); err != nil || len(acts) != 2 {
				t.Fatalf("expected 2 actions on worker-report, got err=%v raw=%s", err, m.ActionsJSON)
			}
			if acts[0].Kind != "reply" || acts[1].Kind != "open_worker" || acts[1].WorkerSessionID != workerSess.ID {
				t.Fatalf("unexpected worker-report actions: %+v", acts)
			}
		}
	}
	if !sawLeadReply {
		t.Fatalf("expected concurrent Lead reply in messages: %+v", leadMsgs)
	}
	if !sawWorkerReport {
		t.Fatalf("expected worker-report message on parent Lead session: %+v", leadMsgs)
	}
}

func TestStreamParserToolProgressAndUnknownJSONEventNoLeak(t *testing.T) {
	p := NewStreamParser("claude-deepseek")

	// 1. tool_use creates exactly 1 step.
	startLine := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call_abc123","name":"Skill","input":{"skill":"code-review"}}]}}`
	r0 := p.ParseLine(startLine)
	if r0.StepUpsert == nil || r0.StepUpsert.ID != "call_abc123" || r0.StepUpsert.Name != "Skill" {
		t.Fatalf("expected initial Skill step, got %+v", r0.StepUpsert)
	}
	steps := []Step{*r0.StepUpsert}

	// 2. 8 consecutive -heartbeat-1..-heartbeat-8 tool_progress events must NEVER append new steps;
	//    they update the single existing step's elapsed time & heartbeat metadata in place.
	for i := 1; i <= 8; i++ {
		elapsed := float64(i * 30)
		// Mix both parent_tool_use_id present and null (suffix-strip fallback) to cover all paths.
		var hbLine string
		if i%2 == 1 {
			hbLine = fmt.Sprintf(`{"type":"tool_progress","tool_use_id":"call_abc123-heartbeat-%d","parent_tool_use_id":"call_abc123","tool_name":"Skill","elapsed_time_seconds":%.0f,"heartbeat":true}`, i, elapsed)
		} else {
			hbLine = fmt.Sprintf(`{"type":"tool_progress","tool_use_id":"call_abc123-heartbeat-%d","parent_tool_use_id":null,"tool_name":"Skill","elapsed_time_seconds":%.0f,"heartbeat":true}`, i, elapsed)
		}
		r := p.ParseLine(hbLine)
		if r.TextDelta != "" {
			t.Fatalf("expected empty TextDelta for tool_progress, got %q", r.TextDelta)
		}
		if r.StepUpsert != nil || len(r.StepsUpsert) != 0 {
			t.Fatalf("tool_progress must NEVER emit StepUpsert/StepsUpsert, got %+v / %+v", r.StepUpsert, r.StepsUpsert)
		}
		if r.Progress == nil {
			t.Fatalf("expected parsed Progress struct for tool_progress #%d", i)
		}
		if r.Progress.ToolUseID != "call_abc123" || r.Progress.ToolName != "Skill" || r.Progress.ElapsedSeconds != elapsed || !r.Progress.Heartbeat {
			t.Fatalf("unexpected Progress #%d: %+v", i, r.Progress)
		}
		if ok := ApplyToolProgress(steps, *r.Progress); !ok {
			t.Fatalf("expected ApplyToolProgress #%d to match existing step", i)
		}
		if len(steps) != 1 {
			t.Fatalf("expected exactly 1 step after heartbeat #%d, got %d", i, len(steps))
		}
		if steps[0].ElapsedSeconds != elapsed || !steps[0].Heartbeat {
			t.Fatalf("expected step elapsed=%.0f heartbeat=true, got %+v", elapsed, steps[0])
		}
	}

	// 3. Fallback matching by tool_name when tool_use_id differs completely.
	nameMatch := ToolProgress{ToolUseID: "unrelated_hb_9", ToolName: "Skill", ElapsedSeconds: 270, Heartbeat: true}
	if ok := ApplyToolProgress(steps, nameMatch); !ok || len(steps) != 1 || steps[0].ElapsedSeconds != 270 {
		t.Fatalf("expected tool_name fallback match in place, ok=%v steps=%+v", ok, steps)
	}

	// 4. tool_progress with no matching step in an empty slice must NOT append.
	var emptySteps []Step
	if ok := ApplyToolProgress(emptySteps, ToolProgress{ToolUseID: "call_orphan-heartbeat-1", ToolName: "Skill", ElapsedSeconds: 30, Heartbeat: true}); ok || len(emptySteps) != 0 {
		t.Fatalf("tool_progress must never append to empty steps: ok=%v len=%d", ok, len(emptySteps))
	}

	// 5. Any unrecognized JSON object with a "type" field from Claude/Codex/Gemini must NEVER leak into TextDelta.
	for _, kind := range []string{"claude", "claude-deepseek", "codebuddy", "codex", "gemini"} {
		sp := NewStreamParser(kind)
		unknown := sp.ParseLine(`{"type":"rate_limit_event","retry_after_ms":1000,"heartbeat":true}`)
		if unknown.TextDelta != "" {
			t.Fatalf("kind=%s leaked unknown JSON event into TextDelta: %q", kind, unknown.TextDelta)
		}
	}
}

func TestMockLeadHelper(t *testing.T) {
	if os.Getenv("COVE_MOCK_LEAD_HELPER") != "1" {
		return
	}
	joined := strings.Join(os.Args, " ")
	if strings.Contains(joined, "SLOW_USER_TURN") {
		time.Sleep(1200 * time.Millisecond)
		fmt.Println("LEAD_ACTIVE_TURN_FINISHED")
		os.Exit(0)
	}
	if strings.Contains(joined, "[User Request]\n[worker_done]") {
		fmt.Println("LEAD_AUTO_REPORT_SUMMARY_OK: worker finished cleanly.")
		os.Exit(0)
	}
	fmt.Println("LEAD_DEFAULT_OK")
	os.Exit(0)
}

func TestWorkerDoneAutoWakeupQueuesWhenLeadBusy(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	_ = os.MkdirAll(dataDir, 0o755)

	st, err := store.Open(filepath.Join(tmp, "cove.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	testBin, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.LeadStrictOrchestration = true
	cfg.LeadAutoReport = true
	cfg.Adapters["mock-lead"] = config.AdapterConfig{
		ID:           "mock-lead",
		Name:         "Mock Lead Agent",
		Kind:         "custom",
		Command:      testBin,
		DefaultArgs:  []string{"-test.run=^TestMockLeadHelper$", "--"},
		Models:       []string{"mock-1"},
		DefaultModel: "mock-1",
		Env:          map[string]string{"COVE_MOCK_LEAD_HELPER": "1"},
	}

	workerDir := filepath.Join(tmp, "wt_worker")
	_ = os.MkdirAll(workerDir, 0o755)
	repo := store.Repo{ID: "repo_wake", Name: "wake-demo", RootPath: tmp, DefaultBranch: "main"}
	if err := st.CreateRepo(ctx, repo); err != nil {
		t.Fatalf("CreateRepo: %v", err)
	}
	leadWt := store.Worktree{ID: "wt_lead_wake", RepoID: repo.ID, Name: "主控 Agent", Branch: "main", Path: tmp, IsLead: true}
	workerWt := store.Worktree{ID: "wt_worker_wake", RepoID: repo.ID, Name: "fix-bug", Branch: "cove/fix-bug", Path: workerDir}
	if err := st.CreateWorktree(ctx, leadWt); err != nil {
		t.Fatalf("CreateWorktree lead: %v", err)
	}
	if err := st.CreateWorktree(ctx, workerWt); err != nil {
		t.Fatalf("CreateWorktree worker: %v", err)
	}

	leadSess := store.Session{
		ID:         "sess_lead_wake",
		WorktreeID: leadWt.ID,
		AdapterID:  "mock-lead",
		Title:      "主控 Agent",
		Status:     "idle",
		Mode:       "chat",
		Model:      "mock-1",
		Role:       "lead",
		LogPath:    filepath.Join(tmp, "lead_wake.log"),
	}
	workerSess := store.Session{
		ID:              "sess_worker_wake",
		WorktreeID:      workerWt.ID,
		AdapterID:       "shell",
		Title:           "fix-bug",
		Status:          "idle",
		Mode:            "chat",
		Role:            "worker",
		ParentSessionID: leadSess.ID,
		LogPath:         filepath.Join(tmp, "worker_wake.log"),
	}
	if err := st.CreateSession(ctx, leadSess); err != nil {
		t.Fatalf("CreateSession lead: %v", err)
	}
	if err := st.CreateSession(ctx, workerSess); err != nil {
		t.Fatalf("CreateSession worker: %v", err)
	}

	var (
		mu             sync.Mutex
		leadDoneOrder  []string
		leadRunningCh  = make(chan struct{})
		twoLeadDoneCh  = make(chan struct{})
		workerEventCh  = make(chan struct{})
	)

	runner := NewRunner(st, func(ev string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		m, _ := payload.(map[string]any)
		switch ev {
		case "session.status":
			if m != nil && m["sessionId"] == leadSess.ID && m["status"] == "running" {
				select {
				case <-leadRunningCh:
				default:
					close(leadRunningCh)
				}
			}
		case "worker.completed":
			if m != nil && m["sessionId"] == workerSess.ID {
				select {
				case <-workerEventCh:
				default:
					close(workerEventCh)
				}
			}
		case "chat.done":
			if m != nil && m["sessionId"] == leadSess.ID {
				if msg, ok := m["message"].(store.Message); ok {
					leadDoneOrder = append(leadDoneOrder, msg.Content)
				}
				if len(leadDoneOrder) >= 2 {
					select {
					case <-twoLeadDoneCh:
					default:
						close(twoLeadDoneCh)
					}
				}
			}
		}
	})
	defer runner.CloseAll()
	runner.SetDataDir(dataDir)
	runner.SetConfigProvider(func() config.Config { return cfg })
	runner.SetDiffStatsProvider(func(_ context.Context, _ string) (int, int, int) {
		return 3, 25, 4
	})

	// 1. Start a slow user turn on Lead.
	if _, err := runner.SendTurn(ctx, leadSess, leadWt, cfg.Adapters["mock-lead"], SendOptions{
		Prompt: "SLOW_USER_TURN",
	}); err != nil {
		t.Fatalf("SendTurn slow lead: %v", err)
	}
	select {
	case <-leadRunningCh:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for Lead to enter running state")
	}

	// 2. While Lead is busy, start a fast sub-worker that finishes BEFORE Lead's active turn finishes.
	if _, err := runner.SendTurn(ctx, workerSess, workerWt, cfg.Adapters["shell"], SendOptions{
		Prompt: "Write-Output 'FAST_WORKER_DONE_PAYLOAD'",
	}); err != nil {
		t.Fatalf("SendTurn fast worker: %v", err)
	}

	// worker.completed must fire immediately while Lead is still running or right away.
	select {
	case <-workerEventCh:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for worker.completed event")
	}

	// 3. Wait for both Lead turns (active user turn + queued worker_done wakeup turn) to complete.
	select {
	case <-twoLeadDoneCh:
	case <-time.After(20 * time.Second):
		mu.Lock()
		got := append([]string(nil), leadDoneOrder...)
		mu.Unlock()
		t.Fatalf("timed out waiting for queued Lead wakeup turn; completed Lead turns so far: %+v", got)
	}

	mu.Lock()
	order := append([]string(nil), leadDoneOrder...)
	mu.Unlock()
	if len(order) != 2 {
		t.Fatalf("expected 2 Lead turns, got %d: %+v", len(order), order)
	}
	if !strings.Contains(order[0], "LEAD_ACTIVE_TURN_FINISHED") {
		t.Fatalf("expected active Lead turn to finish uninterrupted first, got %q", order[0])
	}
	if strings.Contains(order[0], "Stopped by user") {
		t.Fatalf("active Lead turn must NEVER be cancelled/interrupted: %q", order[0])
	}
	if !strings.Contains(order[1], "LEAD_AUTO_REPORT_SUMMARY_OK") {
		t.Fatalf("expected second Lead turn to be automatic worker_done summary, got %q", order[1])
	}

	// 4. Verify persisted messages on Lead: the wakeup trigger MUST be role="system" (NOT "user").
	leadMsgs, err := st.ListMessages(ctx, leadSess.ID)
	if err != nil {
		t.Fatalf("ListMessages lead: %v", err)
	}
	var sysCount, userCount int
	for _, m := range leadMsgs {
		if m.Role == "user" {
			userCount++
			if strings.Contains(m.Content, "[worker_done]") {
				t.Fatalf("worker_done trigger must NOT be stored as a user bubble: %+v", m)
			}
		}
		if m.Role == "system" && m.Model == "worker-done" {
			sysCount++
			if !strings.Contains(m.Content, "fix-bug") || !strings.Contains(m.Content, "cove/fix-bug") {
				t.Fatalf("unexpected system worker-done content: %q", m.Content)
			}
			var acts []Action
			if err := json.Unmarshal([]byte(m.ActionsJSON), &acts); err != nil || len(acts) != 1 || acts[0].Kind != "open_worker" {
				t.Fatalf("expected open_worker action on system message, got %s", m.ActionsJSON)
			}
		}
	}
	if userCount != 1 {
		t.Fatalf("expected exactly 1 real user message, got %d (msgs=%+v)", userCount, leadMsgs)
	}
	if sysCount != 1 {
		t.Fatalf("expected exactly 1 system worker-done pill message, got %d (msgs=%+v)", sysCount, leadMsgs)
	}
}

func TestRunnerToolProgressHeartbeatDedup(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "cove.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	// Mock claude stream-json emitter: 1 tool_use + 8 heartbeats + tool_result + text + result.
	scriptPath := filepath.Join(tmp, "mock-claude-hb.ps1")
	scriptBody := `Write-Output '{"type":"system","subtype":"init","session_id":"cli-hb-1"}'
Write-Output '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call_hb99","name":"Skill","input":{"skill":"code-review"}}]}}'
for ($i = 1; $i -le 8; $i++) {
    $sec = $i * 30
    Write-Output ('{"type":"tool_progress","tool_use_id":"call_hb99-heartbeat-' + $i + '","parent_tool_use_id":"call_hb99","tool_name":"Skill","elapsed_time_seconds":' + $sec + ',"heartbeat":true}')
}
Write-Output '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call_hb99","content":"review complete","is_error":false}]}}'
Write-Output '{"type":"assistant","message":{"content":[{"type":"text","text":"Code review finished cleanly."}]}}'
Write-Output '{"type":"result","session_id":"cli-hb-1"}'
`
	if err := os.WriteFile(scriptPath, []byte(scriptBody), 0o644); err != nil {
		t.Fatalf("write mock script: %v", err)
	}

	shellExe, ok := adapter.ResolveCommand(config.DefaultAdapters()["shell"])
	if !ok {
		t.Fatal("powershell not found")
	}

	hbCmd := filepath.Join(tmp, "mock-claude-hb.cmd")
	hbCmdBody := fmt.Sprintf("@echo off\r\n\"%s\" -NoLogo -NoProfile -ExecutionPolicy Bypass -File \"%s\"\r\n", shellExe, scriptPath)
	if err := os.WriteFile(hbCmd, []byte(hbCmdBody), 0o755); err != nil {
		t.Fatalf("write mock-claude-hb.cmd: %v", err)
	}

	ad := config.AdapterConfig{
		ID:          "claude-mock",
		Name:        "Claude Mock",
		Kind:        "claude",
		Command:     hbCmd,
		DefaultArgs: []string{},
		Env:         map[string]string{},
	}

	repo := store.Repo{ID: "repo_hb", Name: "hb-demo", RootPath: tmp, DefaultBranch: "main"}
	_ = st.CreateRepo(ctx, repo)
	wt := store.Worktree{ID: "wt_hb", RepoID: repo.ID, Name: "hb", Branch: "main", Path: tmp}
	_ = st.CreateWorktree(ctx, wt)
	sess := store.Session{
		ID:         "sess_hb",
		WorktreeID: wt.ID,
		AdapterID:  ad.ID,
		Title:      "HB Test",
		Status:     "idle",
		Mode:       "chat",
		LogPath:    filepath.Join(tmp, "hb.log"),
	}
	_ = st.CreateSession(ctx, sess)

	var (
		mu            sync.Mutex
		maxStepCount  int
		progressCount int
		doneCh        = make(chan struct{})
	)
	runner := NewRunner(st, func(ev string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		switch ev {
		case "chat.step":
			if m, ok := payload.(map[string]any); ok {
				if sl, ok := m["steps"].([]Step); ok && len(sl) > maxStepCount {
					maxStepCount = len(sl)
				}
			}
		case "chat.progress":
			progressCount++
		case "chat.done", "chat.error":
			select {
			case <-doneCh:
			default:
				close(doneCh)
			}
		}
	})
	defer runner.CloseAll()

	if _, err := runner.SendTurn(ctx, sess, wt, ad, SendOptions{Prompt: "run review"}); err != nil {
		t.Fatalf("SendTurn: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for heartbeat test turn")
	}

	mu.Lock()
	gotMaxSteps := maxStepCount
	gotProgress := progressCount
	mu.Unlock()

	if gotMaxSteps != 1 {
		t.Fatalf("expected max step count to stay 1 across 8 heartbeats, got %d", gotMaxSteps)
	}
	if gotProgress != 8 {
		t.Fatalf("expected 8 chat.progress events, got %d", gotProgress)
	}

	msgs, err := st.ListMessages(ctx, sess.ID)
	if err != nil || len(msgs) < 2 {
		t.Fatalf("ListMessages: %+v err=%v", msgs, err)
	}
	var persistedSteps []Step
	if err := json.Unmarshal([]byte(msgs[1].StepsJSON), &persistedSteps); err != nil {
		t.Fatalf("unmarshal stepsJson: %v (%s)", err, msgs[1].StepsJSON)
	}
	if len(persistedSteps) != 1 {
		t.Fatalf("expected exactly 1 persisted step, got %d: %+v", len(persistedSteps), persistedSteps)
	}
	if persistedSteps[0].ID != "call_hb99" || persistedSteps[0].Status != "done" || persistedSteps[0].ElapsedSeconds != 240 {
		t.Fatalf("unexpected persisted step: %+v", persistedSteps[0])
	}
}

func TestCodeBuddyStreamJSONParsing(t *testing.T) {
	p := NewStreamParser("codebuddy")

	// init extracts session_id
	r1 := p.ParseLine(`{"type":"system","subtype":"init","session_id":"01a25fb3-070f-74ab-96b2-3dcf2affee65","tools":["Bash","Read"]}`)
	if r1.CLISessionID != "01a25fb3-070f-74ab-96b2-3dcf2affee65" || r1.TextDelta != "" {
		t.Fatalf("unexpected init parse: %+v", r1)
	}

	// usage_update must be suppressed without leaking raw JSON
	r2 := p.ParseLine(`{"type":"system","subtype":"usage_update","session_id":"01a25fb3-070f-74ab-96b2-3dcf2affee65"}`)
	if r2.TextDelta != "" || r2.StepUpsert != nil {
		t.Fatalf("expected usage_update suppressed, got %+v", r2)
	}

	// CodeBuddy user tool_result with array-shaped text content blocks should extract clean text
	r3 := p.ParseLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_cb_1","content":[{"type":"text","text":"Started worker sess_123 (fix-bug)"}],"is_error":false}]}}`)
	if r3.StepUpsert == nil || r3.StepUpsert.ID != "call_cb_1" || r3.StepUpsert.Output != "Started worker sess_123 (fix-bug)" {
		t.Fatalf("unexpected CodeBuddy tool_result parse: %+v", r3.StepUpsert)
	}

	// Result extracts final text and context window from modelUsage
	r4 := p.ParseLine(`{"type":"result","subtype":"success","is_error":false,"result":"Done!","session_id":"01a25fb3-070f-74ab-96b2-3dcf2affee65","modelUsage":{"hy4flash-free":{"inputTokens":26302,"outputTokens":27,"contextWindow":960000}}}`)
	if r4.ReplaceText != "Done!" || r4.Usage == nil || r4.Usage.ContextWindow != 960000 {
		t.Fatalf("unexpected CodeBuddy result parse: %+v", r4)
	}
}

func TestDetectQuestionPrompt(t *testing.T) {
	positives := []string{
		"准备修改认证逻辑，请确认是否继续？",
		"有两套方案，你更倾向哪种方案？",
		"Should I proceed with dropping the legacy column?",
		"Which approach do you prefer?\n\n1. Option A\n2. Option B",
		"需要先备份数据库，请告诉我你的决定。",
	}
	for _, s := range positives {
		if !DetectQuestionPrompt(s) {
			t.Errorf("expected DetectQuestionPrompt(%q) = true", s)
		}
	}

	negatives := []string{
		"",
		"已完成全部修改，测试全部通过。",
		"Fixed the bug in `internal/api/server.go` and ran `go test ./...`.",
		"Here is the URL: https://example.com/api?foo=bar&baz=1",
		"```go\n// Is this ready?\nfunc ok() bool { return true }\n```\nAll done.",
	}
	for _, s := range negatives {
		if DetectQuestionPrompt(s) {
			t.Errorf("expected DetectQuestionPrompt(%q) = false", s)
		}
	}
}

func TestOpenCode2StreamJSONParsing(t *testing.T) {
	p := NewStreamParser("opencode")

	// 1. step_start extracts camelCase sessionID without leaking text
	r0 := p.ParseLine(`{"type":"step_start","timestamp":1767036060000,"sessionID":"ses_oc_42","part":{"type":"step-start"}}`)
	if r0.CLISessionID != "ses_oc_42" || r0.TextDelta != "" {
		t.Fatalf("unexpected step_start parse: %+v", r0)
	}

	// 2. tool_use creates clean Step
	r1 := p.ParseLine(`{"type":"tool_use","timestamp":1767036061199,"sessionID":"ses_oc_42","part":{"callID":"call_1","tool":"bash","state":{"status":"completed","input":{"command":"go test ./..."},"output":"ok\n"}}}`)
	if r1.StepUpsert == nil || r1.StepUpsert.ID != "call_1" || r1.StepUpsert.Kind != "command" || r1.StepUpsert.Status != "done" {
		t.Fatalf("unexpected OpenCode tool_use parse: %+v", r1.StepUpsert)
	}

	// 3. text event extracts part.text
	r2 := p.ParseLine(`{"type":"text","timestamp":1767036062000,"sessionID":"ses_oc_42","part":{"type":"text","text":"All tests passed."}}`)
	if r2.TextDelta != "All tests passed." {
		t.Fatalf("unexpected OpenCode text parse: %+v", r2)
	}

	// 4. step_finish extracts token usage including cache read/write
	r3 := p.ParseLine(`{"type":"step_finish","timestamp":1767036065000,"sessionID":"ses_oc_42","part":{"type":"step-finish","reason":"stop","tokens":{"input":12000,"output":340,"reasoning":60,"cache":{"read":4000,"write":200}}}}`)
	if r3.Usage == nil || r3.Usage.InputTokens != 12000 || r3.Usage.OutputTokens != 400 || r3.Usage.CacheReadTokens != 4000 || r3.Usage.CacheCreationTokens != 200 {
		t.Fatalf("unexpected OpenCode step_finish usage: %+v", r3.Usage)
	}
}

func TestClaudeStreamEventPartialStreaming(t *testing.T) {
	p := NewStreamParser("claude")

	// 1. message_start resets per-message block state
	r0 := p.ParseLine(`{"type":"stream_event","session_id":"s_1","event":{"type":"message_start","message":{"id":"msg_1"}}}`)
	if r0.CLISessionID != "s_1" {
		t.Fatalf("expected session_id s_1, got %+v", r0)
	}

	// 2. thinking_delta streams smoothly into a single thinking step (no duplicate step when full assistant message arrives)
	_ = p.ParseLine(`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}}`)
	rt1 := p.ParseLine(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"分析问题"}}}`)
	rt2 := p.ParseLine(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"并制定方案"}}}`)
	_ = p.ParseLine(`{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`)
	if rt1.StepUpsert == nil || rt2.StepUpsert == nil || rt1.StepUpsert.ID != rt2.StepUpsert.ID {
		t.Fatalf("expected thinking deltas to reuse same step id: %+v vs %+v", rt1.StepUpsert, rt2.StepUpsert)
	}
	if rt2.StepUpsert.Output != "分析问题并制定方案" {
		t.Fatalf("expected accumulated thinking output, got %q", rt2.StepUpsert.Output)
	}

	// 3. text_delta streams incrementally
	_ = p.ParseLine(`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}}`)
	rd1 := p.ParseLine(`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"你好，"}}}`)
	rd2 := p.ParseLine(`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"已完成分析。"}}}`)
	if rd1.TextDelta != "你好，" || rd2.TextDelta != "已完成分析。" {
		t.Fatalf("unexpected text deltas: %q / %q", rd1.TextDelta, rd2.TextDelta)
	}

	// 4. Subsequent full assistant snapshot must NOT duplicate already-streamed text or thinking
	rFull := p.ParseLine(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"分析问题并制定方案"},{"type":"text","text":"你好，已完成分析。"}]}}`)
	if rFull.TextDelta != "" {
		t.Fatalf("expected no duplicate text delta after stream_event, got %q", rFull.TextDelta)
	}
	if len(rFull.StepsUpsert) != 0 || rFull.StepUpsert != nil {
		t.Fatalf("expected no duplicate thinking step after stream_event, got step=%+v steps=%+v", rFull.StepUpsert, rFull.StepsUpsert)
	}
}

func TestExtractChoiceActionsNonBlockingInlineAndMultiline(t *testing.T) {
	// 1. Exact inline circled-digit next-step prompt from user screenshot.
	screenshotReply := "合并完成：master 已快进至 d8dbddd，主仓库工作区干净；ScreeningController 详情路由与 App.vue 详情弹窗均已在主工作区。下一步可选：① 筛查/复核记录导出 CSV；② 黑名单批量导入 CSV；③ 进入质量阶段做独立评审与端到端冒烟。"
	acts := ExtractChoiceActions(screenshotReply)
	if len(acts) != 3 {
		t.Fatalf("expected 3 non-blocking inline choice actions, got %d: %+v", len(acts), acts)
	}
	wantLabels := []string{
		"1. 筛查/复核记录导出 CSV",
		"2. 黑名单批量导入 CSV",
		"3. 进入质量阶段做独立评审与端到端冒烟",
	}
	for i, want := range wantLabels {
		if acts[i].Label != want {
			t.Errorf("action[%d].Label = %q, want %q", i, acts[i].Label, want)
		}
		if !acts[i].NonBlocking {
			t.Errorf("action[%d] expected NonBlocking=true, got false", i)
		}
		if acts[i].Kind != "reply" || !strings.HasPrefix(acts[i].ReplyText, "继续执行：") {
			t.Errorf("action[%d] unexpected reply metadata: %+v", i, acts[i])
		}
	}

	// 2. Bolded cue + multi-line numbered next steps should also be NonBlocking=true.
	boldMulti := "修复已完成，测试全绿。\n\n**下一步建议：**\n1. 补齐边界单测\n2. 打包 Windows 便携版"
	acts2 := ExtractChoiceActions(boldMulti)
	if len(acts2) != 2 || !acts2[0].NonBlocking || !acts2[1].NonBlocking {
		t.Fatalf("expected 2 non-blocking multi-line actions, got %+v", acts2)
	}

	// 3. Inline parenthesized digits (1) (2).
	parenInline := "接下来可以：(1) 优化首页加载速度；(2) 增加导出 Excel 功能。"
	acts3 := ExtractChoiceActions(parenInline)
	if len(acts3) != 2 || !acts3[0].NonBlocking || !acts3[1].NonBlocking {
		t.Fatalf("expected 2 inline parenthesized non-blocking actions, got %+v", acts3)
	}

	// 4. Blocking decision cue must remain NonBlocking=false.
	blocking := "需要你操作（任选其一）：\n1. 保留现有数据库结构\n2. 重建迁移脚本"
	acts4 := ExtractChoiceActions(blocking)
	if len(acts4) != 2 || acts4[0].NonBlocking || acts4[1].NonBlocking {
		t.Fatalf("expected 2 blocking actions (NonBlocking=false), got %+v", acts4)
	}
}

func TestBuildPriorConversationDigest(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "digest.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	_ = st.CreateRepo(ctx, store.Repo{ID: "r1", Name: "demo", RootPath: t.TempDir(), DefaultBranch: "main"})
	_ = st.CreateWorktree(ctx, store.Worktree{ID: "w1", RepoID: "r1", Name: "main", Branch: "main", Path: t.TempDir()})
	_ = st.CreateSession(ctx, store.Session{ID: "s1", WorktreeID: "w1", AdapterID: "claude", Title: "chat", Status: "idle", Mode: "chat"})

	if got := buildPriorConversationDigest(st, "s1", "zh-CN"); got != "" {
		t.Fatalf("expected empty digest for empty session, got %q", got)
	}

	_ = st.CreateMessage(ctx, store.Message{ID: "m1", SessionID: "s1", Role: "user", Content: "先帮我检查登录接口"})
	_ = st.CreateMessage(ctx, store.Message{ID: "m2", SessionID: "s1", Role: "assistant", Content: "已检查完登录接口，发现 token 过期时间偏短。"})
	_ = st.CreateMessage(ctx, store.Message{ID: "m3", SessionID: "s1", Role: "system", Content: "worker done"})

	got := buildPriorConversationDigest(st, "s1", "zh-CN")
	if !strings.Contains(got, "[此前保留的对话上下文摘要]") ||
		!strings.Contains(got, "用户: 先帮我检查登录接口") ||
		!strings.Contains(got, "助手: 已检查完登录接口") {
		t.Fatalf("unexpected prior conversation digest: %q", got)
	}
	if strings.Contains(got, "worker done") {
		t.Fatalf("system messages should not appear in prior conversation digest: %q", got)
	}
}

func TestCodexIncrementalItemUpdatesAndDeltas(t *testing.T) {
	p := NewStreamParser("trae")

	// 1. Progressive item.started -> item.updated -> item.completed emits only incremental diffs without duplication.
	r1 := p.ParseLine(`{"type":"item.started","item":{"id":"msg_1","type":"agent_message","text":"你好"}}`)
	r2 := p.ParseLine(`{"type":"item.updated","item":{"id":"msg_1","type":"agent_message","text":"你好，正在"}}`)
	r3 := p.ParseLine(`{"type":"item.completed","item":{"id":"msg_1","type":"agent_message","text":"你好，正在处理。"}}`)

	if r1.TextDelta != "你好" || r2.TextDelta != "，正在" || r3.TextDelta != "处理。\n" {
		t.Fatalf("unexpected incremental deltas: r1=%q r2=%q r3=%q", r1.TextDelta, r2.TextDelta, r3.TextDelta)
	}

	// 2. Delta event style + completed snapshot must not duplicate text.
	p2 := NewStreamParser("codex")
	d1 := p2.ParseLine(`{"type":"item.agent_message.delta","item_id":"m2","delta":"Hello "}`)
	d2 := p2.ParseLine(`{"type":"item.agent_message.delta","item_id":"m2","delta":"world"}`)
	d3 := p2.ParseLine(`{"type":"item.completed","item":{"id":"m2","type":"agent_message","text":"Hello world"}}`)
	if d1.TextDelta != "Hello " || d2.TextDelta != "world" || d3.TextDelta != "\n" {
		t.Fatalf("unexpected delta-mode parse: d1=%q d2=%q d3=%q", d1.TextDelta, d2.TextDelta, d3.TextDelta)
	}

	// 3. Reasoning updates stream running -> done.
	rt1 := p2.ParseLine(`{"type":"item.updated","item":{"id":"r1","type":"reasoning","text":"checking files"}}`)
	rt2 := p2.ParseLine(`{"type":"item.completed","item":{"id":"r1","type":"reasoning","text":"checking files done"}}`)
	if rt1.StepUpsert == nil || rt1.StepUpsert.Status != "running" || rt2.StepUpsert == nil || rt2.StepUpsert.Status != "done" {
		t.Fatalf("unexpected reasoning progression: rt1=%+v rt2=%+v", rt1.StepUpsert, rt2.StepUpsert)
	}
}

func TestBuildRepoMapAndPromptCodeHints(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(root, "src", "controller"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "web", "src", "views"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "node_modules", "foo"), 0o755)

	_ = os.WriteFile(filepath.Join(root, "web", "package.json"), []byte(`{"name":"demo-web"}`), 0o644)
	_ = os.WriteFile(filepath.Join(root, "node_modules", "foo", "index.js"), []byte("黑名单批量导入 CSV"), 0o644)
	_ = os.WriteFile(
		filepath.Join(root, "src", "controller", "ScreeningController.java"),
		[]byte("package demo;\npublic class ScreeningController {\n  @GetMapping(\"/api/screening/export\")\n  public void exportCsv() { // 筛查复核记录导出 CSV\n  }\n}\n"),
		0o644,
	)
	_ = os.WriteFile(
		filepath.Join(root, "web", "src", "views", "BlacklistModal.vue"),
		[]byte("<template>\n  <div>黑名单批量导入 CSV 弹窗</div>\n</template>\n<script setup>\nexport function importBlacklistCsv() {}\n</script>\n"),
		0o644,
	)

	// 1. Repo Map includes tech stack & directories, excludes node_modules from directory entries.
	repoMap := BuildRepoMap(root, "zh-CN")
	if !strings.Contains(repoMap, "Go (go.mod)") ||
		!strings.Contains(repoMap, "src/controller/") ||
		!strings.Contains(repoMap, "web/src/") ||
		strings.Contains(repoMap, "- node_modules") {
		t.Fatalf("unexpected Repo Map:\n%s", repoMap)
	}

	// 2. Chinese UI prompt finds BlacklistModal.vue immediately without touching node_modules.
	hintsZH := FindPromptCodeHints(root, "帮我优化黑名单批量导入 CSV 弹窗", "zh-CN", nil)
	if !strings.Contains(hintsZH, "web/src/views/BlacklistModal.vue") || strings.Contains(hintsZH, "node_modules") {
		t.Fatalf("expected BlacklistModal.vue in Chinese hints, got:\n%s", hintsZH)
	}

	// 3. Symbol/class prompt finds ScreeningController.java with line info.
	hintsSym := FindPromptCodeHints(root, "检查 ScreeningController 的 exportCsv 逻辑", "zh-CN", nil)
	if !strings.Contains(hintsSym, "src/controller/ScreeningController.java") {
		t.Fatalf("expected ScreeningController.java in symbol hints, got:\n%s", hintsSym)
	}

	// 4. Explicitly attached files are skipped, and trivial chitchat returns empty hints.
	hintsSkipped := FindPromptCodeHints(root, "检查 ScreeningController", "zh-CN", []string{"src/controller/ScreeningController.java"})
	if strings.Contains(hintsSkipped, "ScreeningController.java") {
		t.Fatalf("expected skipped path to be omitted, got:\n%s", hintsSkipped)
	}
	if empty := FindPromptCodeHints(root, "继续", "zh-CN", nil); empty != "" {
		t.Fatalf("expected empty hints for chitchat, got %q", empty)
	}
}

func TestMockACPServerHelper(t *testing.T) {
	if os.Getenv("COVE_MOCK_ACP_HELPER") != "1" {
		return
	}
	if os.Getenv("COVE_MOCK_ACP_FAIL") == "1" {
		fmt.Fprintln(os.Stderr, "unrecognized subcommand 'acp'")
		os.Exit(2)
	}
	pid := os.Getpid()
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	writeOut := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Println(string(b))
	}
	turnNum := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var env jsonRPCEnvelope
		if err := json.Unmarshal([]byte(line), &env); err != nil {
			continue
		}
		switch env.Method {
		case "initialize":
			writeOut(map[string]any{
				"jsonrpc": "2.0",
				"id":      env.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentCapabilities": map[string]any{
						"loadSession":         true,
						"sessionCapabilities": map[string]any{"resume": map[string]any{}},
					},
				},
			})
		case "session/new":
			writeOut(map[string]any{
				"jsonrpc": "2.0",
				"id":      env.ID,
				"result":  map[string]any{"sessionId": "acp_sess_warm_1"},
			})
		case "session/prompt":
			turnNum++
			var params struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(env.Params, &params)
			promptText := ""
			if len(params.Prompt) > 0 {
				promptText = params.Prompt[0].Text
			}
			hasSys := strings.Contains(promptText, "[System Instructions]")

			// Stream thought, tool call, plan, and token-by-token text chunks.
			writeOut(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": params.SessionID,
					"update": map[string]any{
						"sessionUpdate": "agent_thought_chunk",
						"content":       map[string]any{"type": "text", "text": "thinking..."},
					},
				},
			})
			writeOut(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": params.SessionID,
					"update": map[string]any{
						"sessionUpdate": "tool_call",
						"toolCallId":    fmt.Sprintf("tc_%d", turnNum),
						"title":         "Read main.go",
						"kind":          "read",
						"status":        "completed",
					},
				},
			})
			writeOut(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": params.SessionID,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": fmt.Sprintf("PID=%d TURN=%d SYS=%v ", pid, turnNum, hasSys)},
					},
				},
			})
			writeOut(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": params.SessionID,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "STREAM_OK"},
					},
				},
			})
			writeOut(map[string]any{
				"jsonrpc": "2.0",
				"id":      env.ID,
				"result":  map[string]any{"stopReason": "end_turn"},
			})
		}
	}
	os.Exit(0)
}

func TestACPClientResidentPoolMultiTurnAndFallback(t *testing.T) {
	testBin, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	pool := newACPPool()
	defer pool.CloseAll()

	spec := adapter.CommandSpec{
		Executable: testBin,
		Args:       []string{"-test.run=^TestMockACPServerHelper$"},
		Env:        append(os.Environ(), "COVE_MOCK_ACP_HELPER=1"),
		Cwd:        t.TempDir(),
		Kind:       "trae",
	}

	// Turn 1: starts resident ACP server, streams chunks & steps, attaches system prompt.
	var turn1Text strings.Builder
	var turn1Steps []Step
	out1 := pool.RunTurn(context.Background(), "sess_acp_1", spec, "", "bypassPermissions", "SYS_GUIDE", "first turn", acpTurnCallbacks{
		OnTextDelta:  func(d string) { turn1Text.WriteString(d) },
		OnStepUpsert: func(st Step) { turn1Steps = append(turn1Steps, st) },
	})
	if !out1.UsedACP || out1.Fallback || out1.Err != nil || out1.CLISession != "acp_sess_warm_1" {
		t.Fatalf("unexpected Turn 1 ACP outcome: %+v", out1)
	}
	if !strings.Contains(turn1Text.String(), "TURN=1 SYS=true STREAM_OK") {
		t.Fatalf("unexpected Turn 1 streamed text: %q", turn1Text.String())
	}
	if len(turn1Steps) < 2 {
		t.Fatalf("expected thought + tool steps on Turn 1, got %+v", turn1Steps)
	}

	// Turn 2 on same session: MUST reuse the exact same resident PID & ACP session, and NOT re-send system prompt!
	var turn2Text strings.Builder
	out2 := pool.RunTurn(context.Background(), "sess_acp_1", spec, out1.CLISession, "bypassPermissions", "SYS_GUIDE", "second turn", acpTurnCallbacks{
		OnTextDelta: func(d string) { turn2Text.WriteString(d) },
	})
	if !out2.UsedACP || out2.Fallback || out2.Err != nil {
		t.Fatalf("unexpected Turn 2 ACP outcome: %+v", out2)
	}
	if !strings.Contains(turn2Text.String(), "TURN=2 SYS=false STREAM_OK") {
		t.Fatalf("expected warm resident reuse (TURN=2 SYS=false), got %q", turn2Text.String())
	}
	// Verify identical PID between Turn 1 and Turn 2!
	pid1 := strings.Fields(turn1Text.String())[0]
	pid2 := strings.Fields(turn2Text.String())[0]
	if pid1 != pid2 {
		t.Fatalf("expected warm resident ACP process to keep same PID across turns, got %s vs %s", pid1, pid2)
	}

	// Incompatible CLI fallback: returns Fallback=true cleanly without erroring out the user.
	badSpec := adapter.CommandSpec{
		Executable: testBin,
		Args:       []string{"-test.run=^TestMockACPServerHelper$"},
		Env:        append(os.Environ(), "COVE_MOCK_ACP_HELPER=1", "COVE_MOCK_ACP_FAIL=1"),
		Cwd:        t.TempDir(),
		Kind:       "trae",
	}
	pool2 := newACPPool()
	defer pool2.CloseAll()
	outBad := pool2.RunTurn(context.Background(), "sess_acp_bad", badSpec, "", "bypassPermissions", "", "hi", acpTurnCallbacks{})
	if !outBad.Fallback || outBad.UsedACP {
		t.Fatalf("expected clean fallback on incompatible binary, got %+v", outBad)
	}
}

func TestSlashCommandsParsingAndReadOnlyGuard(t *testing.T) {
	// 1. Parse /goal, /plan, /grill-me cleanly in ZH & EN.
	scGoal, ok := ParseSlashCommand("/goal 完成黑名单导入并跑通单测", "zh-CN")
	if !ok || scGoal.Name != "goal" || scGoal.ReadOnly || scGoal.Body != "完成黑名单导入并跑通单测" || !strings.Contains(scGoal.Directive, "/goal") {
		t.Fatalf("unexpected /goal parse: ok=%v %+v", ok, scGoal)
	}

	scPlan, ok := ParseSlashCommand("  /PLAN  refactor auth middleware", "en")
	if !ok || scPlan.Name != "plan" || !scPlan.ReadOnly || scPlan.Body != "refactor auth middleware" || !strings.Contains(scPlan.Directive, "STRICT READ-ONLY") {
		t.Fatalf("unexpected /plan parse: ok=%v %+v", ok, scPlan)
	}

	scGrill, ok := ParseSlashCommand("/grill-me 我想新增多租户审批流", "zh-CN")
	if !ok || scGrill.Name != "grill-me" || !scGrill.ReadOnly || scGrill.Body != "我想新增多租户审批流" || !strings.Contains(scGrill.Directive, "反向追问") {
		t.Fatalf("unexpected /grill-me parse: ok=%v %+v", ok, scGrill)
	}

	if _, ok := ParseSlashCommand("/unknown test", "zh-CN"); ok {
		t.Fatalf("expected unknown slash command to return false")
	}

	// 2. BuildTurnSpec preserves displayPrompt verbatim, applies single-turn read-only TurnPermission="plan"
	//    on /plan & /grill-me WITHOUT mutating PreparedTurn.Permission (the saved session permission).
	runner := NewRunner(nil, nil)
	shellExe, ok := adapter.ResolveCommand(config.DefaultAdapters()["shell"])
	if !ok {
		t.Skip("powershell not found")
	}
	ad := config.DefaultAdapters()["claude"]
	ad.Command = shellExe

	wt := store.Worktree{ID: "wt_1", RepoID: "r_1", Name: "main", Branch: "main", Path: t.TempDir()}
	sess := store.Session{ID: "s_1", WorktreeID: "wt_1", AdapterID: "claude", Role: "worker", PermissionMode: "bypassPermissions"}

	prepPlan, err := runner.BuildTurnSpec(sess, wt, ad, SendOptions{Prompt: "/plan 优化登录接口"})
	if err != nil {
		t.Fatalf("BuildTurnSpec(/plan): %v", err)
	}
	if prepPlan.DisplayPrompt != "/plan 优化登录接口" {
		t.Fatalf("expected verbatim DisplayPrompt, got %q", prepPlan.DisplayPrompt)
	}
	if prepPlan.Permission != "bypassPermissions" || prepPlan.TurnPermission != "plan" {
		t.Fatalf("expected session Permission=bypassPermissions and single-turn TurnPermission=plan, got perm=%q turnPerm=%q", prepPlan.Permission, prepPlan.TurnPermission)
	}
	if !strings.Contains(prepPlan.CLIPrompt, "/plan") || !strings.Contains(prepPlan.CLIPrompt, "优化登录接口") {
		t.Fatalf("expected expanded /plan directive in CLIPrompt, got %q", prepPlan.CLIPrompt)
	}
	if slices.Contains(prepPlan.Spec.Args, "--dangerously-skip-permissions") {
		t.Fatalf("expected /plan turn NOT to pass --dangerously-skip-permissions, got %v", prepPlan.Spec.Args)
	}

	prepGoal, err := runner.BuildTurnSpec(sess, wt, ad, SendOptions{Prompt: "/goal 修复测试"})
	if err != nil {
		t.Fatalf("BuildTurnSpec(/goal): %v", err)
	}
	if prepGoal.TurnPermission != "bypassPermissions" || !strings.Contains(prepGoal.CLIPrompt, "/goal") {
		t.Fatalf("unexpected /goal prepared turn: turnPerm=%q cliprompt=%q", prepGoal.TurnPermission, prepGoal.CLIPrompt)
	}
}
