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
