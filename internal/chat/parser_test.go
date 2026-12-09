package chat

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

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
