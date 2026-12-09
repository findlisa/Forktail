package chat

import "testing"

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
