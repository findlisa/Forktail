package chat

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Step represents a collapsible tool invocation or execution step inside an assistant message.
type Step struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // tool | thought | command | info | error
	Name   string `json:"name"`
	Input  string `json:"input,omitempty"`
	Output string `json:"output,omitempty"`
	Status string `json:"status"` // running | done | error
}

// ParseResult captures structured state extracted from one stdout line.
type ParseResult struct {
	TextDelta    string
	ReplaceText  string
	CLISessionID string
	StepUpsert   *Step
	UsageNote    string
}

// StreamParser incrementally parses CLI JSON-lines or plain text lines into Chat cards.
type StreamParser struct {
	kind           string
	stepSeq        int
	seenTextStream bool
}

// NewStreamParser creates a line parser for the given adapter kind.
func NewStreamParser(kind string) *StreamParser {
	return &StreamParser{kind: kind}
}

// ParseLine parses one line of CLI stdout and returns incremental updates.
func (p *StreamParser) ParseLine(line string) ParseResult {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ParseResult{}
	}

	if p.kind == "shell" {
		return ParseResult{TextDelta: line + "\n"}
	}

	// Attempt JSON object parsing for structured streaming CLIs.
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			if res, handled := p.parseJSONEvent(obj); handled {
				return res
			}
		}
	}

	// Fallback: raw line streaming (e.g. trae-cli text output, custom CLIs, non-JSON fallback).
	if p.kind == "trae" {
		if step := parseTraeStepLine(trimmed, &p.stepSeq); step != nil {
			return ParseResult{StepUpsert: step}
		}
	}
	return ParseResult{TextDelta: line + "\n"}
}

func (p *StreamParser) parseJSONEvent(obj map[string]any) (ParseResult, bool) {
	evType, _ := obj["type"].(string)
	res := ParseResult{}

	if sid, _ := obj["session_id"].(string); sid != "" {
		res.CLISessionID = sid
	}
	if tid, _ := obj["thread_id"].(string); tid != "" && res.CLISessionID == "" {
		res.CLISessionID = tid
	}

	switch evType {
	case "system", "init", "thread.started":
		return res, true

	case "content_block_delta":
		if delta, ok := obj["delta"].(map[string]any); ok {
			dt, _ := delta["type"].(string)
			switch dt {
			case "text_delta":
				if txt, _ := delta["text"].(string); txt != "" {
					p.seenTextStream = true
					res.TextDelta = txt
				}
			case "thinking_delta":
				if th, _ := delta["thinking"].(string); th != "" {
					p.stepSeq++
					res.StepUpsert = &Step{
						ID:     "thinking",
						Kind:   "thought",
						Name:   "Thinking",
						Output: truncateStr(th, 1500),
						Status: "done",
					}
				}
			}
		}
		return res, true

	case "assistant":
		msg, _ := obj["message"].(map[string]any)
		if msg == nil {
			if txt, _ := obj["text"].(string); txt != "" {
				res.TextDelta = txt
				return res, true
			}
			return res, true
		}
		content, _ := msg["content"].([]any)
		var textParts []string
		for _, item := range content {
			blk, ok := item.(map[string]any)
			if !ok {
				continue
			}
			bt, _ := blk["type"].(string)
			switch bt {
			case "text":
				if txt, _ := blk["text"].(string); txt != "" {
					textParts = append(textParts, txt)
				}
			case "thinking":
				if th, _ := blk["thinking"].(string); th != "" {
					p.stepSeq++
					res.StepUpsert = &Step{
						ID:     fmt.Sprintf("thought-%d", p.stepSeq),
						Kind:   "thought",
						Name:   "Thinking",
						Output: truncateStr(th, 2000),
						Status: "done",
					}
				}
			case "tool_use":
				id, _ := blk["id"].(string)
				if id == "" {
					p.stepSeq++
					id = fmt.Sprintf("tool-%d", p.stepSeq)
				}
				name, _ := blk["name"].(string)
				if name == "" {
					name = "Tool"
				}
				inputStr := summarizeAny(blk["input"], 1000)
				res.StepUpsert = &Step{
					ID:     id,
					Kind:   "tool",
					Name:   name,
					Input:  inputStr,
					Status: "running",
				}
			}
		}
		if len(textParts) > 0 && !p.seenTextStream {
			res.TextDelta = strings.Join(textParts, "\n") + "\n"
		}
		return res, true

	case "user":
		msg, _ := obj["message"].(map[string]any)
		if msg == nil {
			return res, true
		}
		content, _ := msg["content"].([]any)
		for _, item := range content {
			blk, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if bt, _ := blk["type"].(string); bt == "tool_result" {
				id, _ := blk["tool_use_id"].(string)
				isErr, _ := blk["is_error"].(bool)
				status := "done"
				if isErr {
					status = "error"
				}
				res.StepUpsert = &Step{
					ID:     id,
					Kind:   "tool",
					Output: summarizeAny(blk["content"], 2000),
					Status: status,
				}
			}
		}
		return res, true

	case "tool_use":
		// Gemini CLI stream-json tool_use
		id, _ := obj["tool_id"].(string)
		if id == "" {
			p.stepSeq++
			id = fmt.Sprintf("tool-%d", p.stepSeq)
		}
		name, _ := obj["tool_name"].(string)
		if name == "" {
			name, _ = obj["name"].(string)
		}
		if name == "" {
			name = "Tool"
		}
		res.StepUpsert = &Step{
			ID:     id,
			Kind:   "tool",
			Name:   name,
			Input:  summarizeAny(obj["parameters"], 1000),
			Status: "running",
		}
		return res, true

	case "tool_result":
		// Gemini CLI stream-json tool_result
		id, _ := obj["tool_id"].(string)
		status := "done"
		if st, _ := obj["status"].(string); strings.EqualFold(st, "error") {
			status = "error"
		}
		res.StepUpsert = &Step{
			ID:     id,
			Kind:   "tool",
			Output: summarizeAny(obj["output"], 2000),
			Status: status,
		}
		return res, true

	case "message":
		// Gemini CLI stream-json message event
		role, _ := obj["role"].(string)
		if role == "assistant" || role == "model" {
			if txt, _ := obj["content"].(string); txt != "" {
				res.TextDelta = txt
			}
		}
		return res, true

	case "item.started", "item.completed", "item.updated":
		// Codex exec --json events
		item, _ := obj["item"].(map[string]any)
		if item == nil {
			return res, true
		}
		itemType, _ := item["type"].(string)
		itemID, _ := item["id"].(string)
		if itemID == "" {
			p.stepSeq++
			itemID = fmt.Sprintf("codex-%d", p.stepSeq)
		}
		switch itemType {
		case "agent_message", "message":
			if txt, _ := item["text"].(string); txt != "" && evType == "item.completed" {
				res.TextDelta = txt + "\n"
			}
		case "command_execution":
			cmdStr, _ := item["command"].(string)
			outStr, _ := item["aggregated_output"].(string)
			st := "running"
			if evType == "item.completed" {
				st = "done"
				if code, ok := item["exit_code"].(float64); ok && code != 0 {
					st = "error"
				}
			}
			res.StepUpsert = &Step{
				ID:     itemID,
				Kind:   "command",
				Name:   "Bash",
				Input:  truncateStr(cmdStr, 800),
				Output: truncateStr(outStr, 2000),
				Status: st,
			}
		case "reasoning":
			if txt, _ := item["text"].(string); txt != "" {
				res.StepUpsert = &Step{
					ID:     itemID,
					Kind:   "thought",
					Name:   "Reasoning",
					Output: truncateStr(txt, 1500),
					Status: "done",
				}
			}
		case "file_change":
			res.StepUpsert = &Step{
				ID:     itemID,
				Kind:   "tool",
				Name:   "FileChange",
				Output: summarizeAny(item["changes"], 1500),
				Status: "done",
			}
		}
		return res, true

	case "result", "turn.completed":
		if r, _ := obj["result"].(string); r != "" {
			res.ReplaceText = r
		}
		if usage, ok := obj["usage"].(map[string]any); ok {
			inTok, _ := usage["input_tokens"].(float64)
			outTok, _ := usage["output_tokens"].(float64)
			if inTok > 0 || outTok > 0 {
				res.UsageNote = fmt.Sprintf("tokens: %d in / %d out", int(inTok), int(outTok))
			}
		}
		return res, true

	case "error":
		msg := summarizeAny(obj["error"], 800)
		if msg == "" {
			msg, _ = obj["message"].(string)
		}
		if msg != "" {
			p.stepSeq++
			res.StepUpsert = &Step{
				ID:     fmt.Sprintf("err-%d", p.stepSeq),
				Kind:   "error",
				Name:   "Error",
				Output: msg,
				Status: "error",
			}
		}
		return res, true
	}

	return ParseResult{}, false
}

func parseTraeStepLine(line string, seq *int) *Step {
	prefixes := []struct {
		prefix string
		name   string
		kind   string
	}{
		{"[Tool]", "Tool", "tool"},
		{"[Read]", "Read", "tool"},
		{"[Edit]", "Edit", "tool"},
		{"[Write]", "Write", "tool"},
		{"[Bash]", "Bash", "command"},
		{"[Run]", "Run", "command"},
		{"Tool:", "Tool", "tool"},
	}
	for _, p := range prefixes {
		if strings.HasPrefix(line, p.prefix) {
			*seq++
			return &Step{
				ID:     fmt.Sprintf("trae-%d", *seq),
				Kind:   p.kind,
				Name:   p.name,
				Input:  strings.TrimSpace(strings.TrimPrefix(line, p.prefix)),
				Status: "done",
			}
		}
	}
	return nil
}

func summarizeAny(v any, maxLen int) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return truncateStr(x, maxLen)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return truncateStr(fmt.Sprint(v), maxLen)
		}
		return truncateStr(string(b), maxLen)
	}
}

func truncateStr(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
