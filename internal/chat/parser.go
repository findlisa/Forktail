package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Step represents a collapsible tool invocation, compaction boundary, or execution step inside an assistant message.
type Step struct {
	ID             string  `json:"id"`
	Kind           string  `json:"kind"` // tool | thought | command | info | error | compact
	Name           string  `json:"name"`
	Input          string  `json:"input,omitempty"`
	Output         string  `json:"output,omitempty"`
	Status         string  `json:"status"` // running | done | error
	ElapsedSeconds float64 `json:"elapsedSeconds,omitempty"`
	Heartbeat      bool    `json:"heartbeat,omitempty"`
	TextOffset     *int    `json:"textOffset,omitempty"` // Rune offset within the event, then within the message once stored.
}

// NormalizeStepTextOffsets trims leading/trailing whitespace from rawContent and shifts every
// non-nil Step.TextOffset (measured in Unicode code points / runes) so offsets stay aligned.
func NormalizeStepTextOffsets(rawContent string, steps []Step) (string, []Step) {
	trimmedLeft := strings.TrimLeftFunc(rawContent, unicode.IsSpace)
	leadingRunes := utf8.RuneCountInString(rawContent[:len(rawContent)-len(trimmedLeft)])
	finalContent := strings.TrimRightFunc(trimmedLeft, unicode.IsSpace)
	finalRunes := utf8.RuneCountInString(finalContent)

	if len(steps) == 0 {
		return finalContent, steps
	}
	out := make([]Step, len(steps))
	for i, st := range steps {
		if st.TextOffset != nil {
			v := min(finalRunes, max(0, *st.TextOffset-leadingRunes))
			st.TextOffset = &v
		}
		out[i] = st
	}
	return finalContent, out
}

// Action represents a clickable option or permission-approval card attached to an assistant message.
type Action struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	Description     string `json:"description,omitempty"`
	Style           string `json:"style"` // primary | secondary | ghost
	Kind            string `json:"kind"`  // set_permission_and_reply | reply | open_worker
	PermissionMode  string `json:"permissionMode,omitempty"`
	ReplyText       string `json:"replyText,omitempty"`
	WorkerSessionID string `json:"workerSessionId,omitempty"`
	WorktreeID      string `json:"worktreeId,omitempty"`
	NonBlocking     bool   `json:"nonBlocking,omitempty"`
}

// TodoItem represents one item in the session's collapsible task checklist panel.
type TodoItem struct {
	ID         string `json:"id"`
	Content    string `json:"content"`
	Status     string `json:"status"` // pending | in_progress | completed
	ActiveForm string `json:"activeForm,omitempty"`
}

// Usage captures token consumption and optional context window size for a turn.
type Usage struct {
	InputTokens         int  `json:"inputTokens"`
	OutputTokens        int  `json:"outputTokens"`
	CacheReadTokens     int  `json:"cacheReadTokens,omitempty"`
	CacheCreationTokens int  `json:"cacheCreationTokens,omitempty"`
	ContextWindow       int  `json:"contextWindow,omitempty"`
	Estimated           bool `json:"estimated,omitempty"`
}

// ContextFootprint returns the active context token count for this usage snapshot.
func (u *Usage) ContextFootprint() int {
	if u == nil {
		return 0
	}
	return u.InputTokens + u.CacheReadTokens + u.CacheCreationTokens + u.OutputTokens
}

// EstimateTokensFromChars approximates token count from character count (~chars/3).
func EstimateTokensFromChars(chars int) int {
	if chars <= 0 {
		return 0
	}
	n := (chars + 2) / 3
	if n < 1 {
		return 1
	}
	return n
}

// Attachment represents a portable local image, file, or workspace file reference attached to a user message.
type Attachment struct {
	ID        string `json:"id"`
	Type      string `json:"type,omitempty"` // image | file | file_ref
	SessionID string `json:"sessionId,omitempty"`
	Name      string `json:"name"`
	Filename  string `json:"filename,omitempty"`
	Path      string `json:"path,omitempty"` // relative workspace path when Type == "file_ref"
	MimeType  string `json:"mimeType,omitempty"`
	Size      int64  `json:"size,omitempty"`
	URL       string `json:"url,omitempty"`
	LocalPath string `json:"-"`
}

// ToolProgress captures heartbeat / elapsed progress emitted by streaming CLIs (e.g. Claude tool_progress).
type ToolProgress struct {
	ToolUseID       string  `json:"toolUseId,omitempty"`
	ParentToolUseID string  `json:"parentToolUseId,omitempty"`
	ToolName        string  `json:"toolName,omitempty"`
	ElapsedSeconds  float64 `json:"elapsedSeconds,omitempty"`
	Heartbeat       bool    `json:"heartbeat,omitempty"`
}

var heartbeatSuffixRe = regexp.MustCompile(`-heartbeat-\d+$`)

// NormalizeToolProgressID resolves the canonical step ID for a tool_progress event,
// checking parentToolUseID first and stripping any trailing -heartbeat-\d+ suffix.
func NormalizeToolProgressID(parentToolUseID, toolUseID string) string {
	if p := strings.TrimSpace(parentToolUseID); p != "" {
		return heartbeatSuffixRe.ReplaceAllString(p, "")
	}
	if id := strings.TrimSpace(toolUseID); id != "" {
		return heartbeatSuffixRe.ReplaceAllString(id, "")
	}
	return ""
}

// ApplyToolProgress updates an existing step's elapsed/heartbeat metadata in-place
// without ever appending a new step to the slice.
func ApplyToolProgress(steps []Step, prog ToolProgress) bool {
	targetID := NormalizeToolProgressID(prog.ParentToolUseID, prog.ToolUseID)
	idx := -1
	if targetID != "" {
		for i := range steps {
			if steps[i].ID == targetID {
				idx = i
				break
			}
		}
	}
	if idx < 0 && strings.TrimSpace(prog.ToolName) != "" {
		for i := len(steps) - 1; i >= 0; i-- {
			if steps[i].Status == "running" && strings.EqualFold(steps[i].Name, prog.ToolName) {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		return false
	}
	if prog.ElapsedSeconds > 0 {
		steps[idx].ElapsedSeconds = prog.ElapsedSeconds
	}
	steps[idx].Heartbeat = prog.Heartbeat
	if steps[idx].Name == "" && prog.ToolName != "" {
		steps[idx].Name = prog.ToolName
	}
	return true
}

// ParseResult captures structured state extracted from one stdout line.
type ParseResult struct {
	TextDelta         string
	ReplaceText       string
	CLISessionID      string
	StepUpsert        *Step
	StepsUpsert       []Step
	Progress          *ToolProgress
	UsageNote         string
	Usage             *Usage
	UsageIsCumulative bool
	PermissionDenied  bool
	Actions           []Action
	TodosUpdated      bool
	Todos             []TodoItem
}

// StreamParser incrementally parses CLI JSON-lines or plain text lines into Chat cards.
type StreamParser struct {
	kind                 string
	stepSeq              int
	taskSeq              int
	seenTextStream       bool
	seenThinkingStream   bool
	needsParagraphBreak  bool
	activeThinkingStepID string
	thinkingBuf          strings.Builder
	codexItemText        map[string]string
	codexReasoningText   map[string]string
	codexMessageStarted  bool
	todos                []TodoItem
}

// NewStreamParser creates a line parser for the given adapter kind.
func NewStreamParser(kind string) *StreamParser {
	return NewStreamParserWithTodos(kind, nil)
}

// NewStreamParserWithTodos creates a line parser seeded with the session's existing todos.
func NewStreamParserWithTodos(kind string, initialTodos []TodoItem) *StreamParser {
	p := &StreamParser{
		kind:    kind,
		taskSeq: len(initialTodos),
		todos:   cloneTodos(initialTodos),
	}
	for _, t := range initialTodos {
		if n, err := strconv.Atoi(t.ID); err == nil && n > p.taskSeq {
			p.taskSeq = n
		}
	}
	return p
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
			return ParseResult{StepUpsert: step, StepsUpsert: []Step{*step}}
		}
	}
	return ParseResult{TextDelta: line + "\n"}
}

func (p *StreamParser) addStep(res *ParseResult, st Step) {
	cp := st
	res.StepUpsert = &cp
	res.StepsUpsert = append(res.StepsUpsert, cp)
}

func (p *StreamParser) parseJSONEvent(obj map[string]any) (ParseResult, bool) {
	evType, _ := obj["type"].(string)
	res := ParseResult{}

	if sid, _ := obj["session_id"].(string); sid != "" {
		res.CLISessionID = sid
	}
	if sid, _ := obj["sessionID"].(string); sid != "" && res.CLISessionID == "" {
		res.CLISessionID = sid
	}
	if tid, _ := obj["thread_id"].(string); tid != "" && res.CLISessionID == "" {
		res.CLISessionID = tid
	}

	switch evType {
	case "system", "compact_boundary", "context_compacted", "thread.compacted", "session.compacted", "compaction", "context_compaction":
		if evType == "system" {
			switch strings.ToLower(strings.TrimSpace(firstNonEmptyStr(obj, "subtype", "event"))) {
			case "compact_boundary", "compaction", "context_compacted", "auto_compact", "compact":
			default:
				return res, true
			}
		}
		p.stepSeq++
		p.addStep(&res, Step{
			ID:     fmt.Sprintf("compact-%d", p.stepSeq),
			Kind:   "compact",
			Name:   "上下文已压缩",
			Output: buildCompactionSummary(obj),
			Status: "done",
		})
		return res, true

	case "init", "thread.started", "step_start":
		return res, true

	case "stream_event":
		// Claude Code & CodeBuddy `--include-partial-messages` wrap raw Anthropic SSE events inside `event`.
		if inner, ok := obj["event"].(map[string]any); ok {
			innerRes, handled := p.parseJSONEvent(inner)
			if innerRes.CLISessionID == "" && res.CLISessionID != "" {
				innerRes.CLISessionID = res.CLISessionID
			}
			return innerRes, handled
		}
		return res, true

	case "content_block_start":
		if cb, ok := obj["content_block"].(map[string]any); ok {
			cbt, _ := cb["type"].(string)
			switch cbt {
			case "thinking":
				p.stepSeq++
				p.activeThinkingStepID = fmt.Sprintf("thought-stream-%d", p.stepSeq)
				p.thinkingBuf.Reset()
				p.seenThinkingStream = true
				p.addStep(&res, Step{
					ID:     p.activeThinkingStepID,
					Kind:   "thought",
					Name:   "Thinking",
					Status: "running",
				})
			case "tool_use":
				id, _ := cb["id"].(string)
				if id == "" {
					p.stepSeq++
					id = fmt.Sprintf("tool-%d", p.stepSeq)
				}
				name, _ := cb["name"].(string)
				if name == "" {
					name = "Tool"
				}
				p.addStep(&res, Step{
					ID:     id,
					Kind:   "tool",
					Name:   name,
					Status: "running",
				})
			}
		}
		return res, true

	case "content_block_stop":
		if p.activeThinkingStepID != "" {
			p.addStep(&res, Step{
				ID:     p.activeThinkingStepID,
				Kind:   "thought",
				Name:   "Thinking",
				Output: truncateStr(p.thinkingBuf.String(), 2000),
				Status: "done",
			})
			p.activeThinkingStepID = ""
			p.thinkingBuf.Reset()
		}
		return res, true

	case "text":
		// OpenCode 2 JSONL text event: {"type":"text","sessionID":"ses_...","part":{"type":"text","text":"..."}}
		if part, ok := obj["part"].(map[string]any); ok {
			if txt, _ := part["text"].(string); txt != "" {
				p.seenTextStream = true
				res.TextDelta = txt
				return res, true
			}
		}
		if txt, _ := obj["text"].(string); txt != "" {
			p.seenTextStream = true
			res.TextDelta = txt
			return res, true
		}
		return res, true

	case "reasoning":
		if part, ok := obj["part"].(map[string]any); ok {
			if txt, _ := part["text"].(string); txt != "" {
				p.stepSeq++
				p.addStep(&res, Step{
					ID:     fmt.Sprintf("reason-%d", p.stepSeq),
					Kind:   "thought",
					Name:   "Thinking",
					Output: truncateStr(txt, 1500),
					Status: "done",
				})
			}
		}
		return res, true

	case "step_finish":
		// OpenCode 2 JSONL step_finish event with part.tokens
		if part, ok := obj["part"].(map[string]any); ok {
			if tokensObj, ok := part["tokens"].(map[string]any); ok {
				inT := firstIntFromMap(tokensObj, "input", "input_tokens", "inputTokens")
				outT := firstIntFromMap(tokensObj, "output", "output_tokens", "outputTokens")
				outT += firstIntFromMap(tokensObj, "reasoning")
				var cacheR, cacheW int
				if cacheObj, ok := tokensObj["cache"].(map[string]any); ok {
					cacheR = firstIntFromMap(cacheObj, "read")
					cacheW = firstIntFromMap(cacheObj, "write")
				}
				if inT > 0 || outT > 0 || cacheR > 0 || cacheW > 0 {
					res.Usage = &Usage{
						InputTokens:         inT,
						OutputTokens:        outT,
						CacheReadTokens:     cacheR,
						CacheCreationTokens: cacheW,
					}
					res.UsageNote = fmt.Sprintf("tokens: %d in / %d out", inT+cacheR+cacheW, outT)
				}
			}
		}
		return res, true

	case "tool_progress":
		toolUseID, _ := obj["tool_use_id"].(string)
		if toolUseID == "" {
			toolUseID, _ = obj["toolUseId"].(string)
		}
		parentToolUseID, _ := obj["parent_tool_use_id"].(string)
		if parentToolUseID == "" {
			parentToolUseID, _ = obj["parentToolUseId"].(string)
		}
		toolName, _ := obj["tool_name"].(string)
		if toolName == "" {
			toolName, _ = obj["name"].(string)
		}
		elapsed := floatFromAny(obj["elapsed_time_seconds"])
		if elapsed == 0 {
			elapsed = floatFromAny(obj["elapsedSeconds"])
		}
		heartbeat, _ := obj["heartbeat"].(bool)
		normalizedID := NormalizeToolProgressID(parentToolUseID, toolUseID)
		res.Progress = &ToolProgress{
			ToolUseID:       normalizedID,
			ParentToolUseID: strings.TrimSpace(parentToolUseID),
			ToolName:        toolName,
			ElapsedSeconds:  elapsed,
			Heartbeat:       heartbeat,
		}
		// Never append a new step on tool_progress; Runner updates the existing step in place.
		return res, true

	case "message_start":
		if p.seenTextStream {
			p.needsParagraphBreak = true
		}
		if msg, ok := obj["message"].(map[string]any); ok {
			if usageObj, ok := msg["usage"].(map[string]any); ok {
				if u := extractUsageMap(usageObj); u != nil {
					res.Usage = u
				}
			}
		}
		return res, true

	case "message_delta":
		if usageObj, ok := obj["usage"].(map[string]any); ok {
			if u := extractUsageMap(usageObj); u != nil {
				res.Usage = u
			}
		}
		return res, true

	case "content_block_delta":
		if delta, ok := obj["delta"].(map[string]any); ok {
			dt, _ := delta["type"].(string)
			switch dt {
			case "text_delta":
				if txt, _ := delta["text"].(string); txt != "" {
					p.seenTextStream = true
					if p.needsParagraphBreak {
						p.needsParagraphBreak = false
						if !strings.HasPrefix(txt, "\n") {
							txt = "\n\n" + txt
						}
					}
					res.TextDelta = txt
				}
			case "thinking_delta":
				if th, _ := delta["thinking"].(string); th != "" {
					p.seenThinkingStream = true
					if p.activeThinkingStepID == "" {
						p.stepSeq++
						p.activeThinkingStepID = fmt.Sprintf("thought-stream-%d", p.stepSeq)
						p.thinkingBuf.Reset()
					}
					if p.thinkingBuf.Len() < 4000 {
						p.thinkingBuf.WriteString(th)
					}
					p.addStep(&res, Step{
						ID:     p.activeThinkingStepID,
						Kind:   "thought",
						Name:   "Thinking",
						Output: truncateStr(p.thinkingBuf.String(), 2000),
						Status: "running",
					})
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
		if usageObj, ok := msg["usage"].(map[string]any); ok {
			if u := extractUsageMap(usageObj); u != nil {
				res.Usage = u
			}
		} else if usageObj, ok := obj["usage"].(map[string]any); ok {
			if u := extractUsageMap(usageObj); u != nil {
				res.Usage = u
			}
		}
		content, _ := msg["content"].([]any)
		var textParts []string
		textRunes := 0
		for _, item := range content {
			blk, ok := item.(map[string]any)
			if !ok {
				continue
			}
			offset := textRunes
			bt, _ := blk["type"].(string)
			switch bt {
			case "text":
				if txt, _ := blk["text"].(string); txt != "" && !p.seenTextStream {
					textParts = append(textParts, txt)
					textRunes += utf8.RuneCountInString(txt) + 1 // newline between blocks
				}
			case "thinking":
				if th, _ := blk["thinking"].(string); th != "" && !p.seenThinkingStream {
					p.stepSeq++
					p.addStep(&res, Step{
						TextOffset: &offset,
						ID:         fmt.Sprintf("thought-%d", p.stepSeq),
						Kind:       "thought",
						Name:       "Thinking",
						Output:     truncateStr(th, 2000),
						Status:     "done",
					})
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
				inputAny := blk["input"]
				inputStr := summarizeAny(inputAny, 1000)
				p.addStep(&res, Step{
					TextOffset: &offset,
					ID:         id,
					Kind:       "tool",
					Name:       name,
					Input:      inputStr,
					Status:     "running",
				})
				p.handleToolUseSpecial(name, inputAny, &res)
			}
		}
		if len(textParts) > 0 {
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
				outStr := summarizeAny(blk["content"], 2000)
				p.addStep(&res, Step{
					ID:     id,
					Kind:   "tool",
					Output: outStr,
					Status: status,
				})
				if isErr && isPermissionErrorText(outStr) {
					res.PermissionDenied = true
				}
			}
		}
		return res, true

	case "tool_use":
		// OpenCode 2 JSONL tool_use event: {"type":"tool_use","sessionID":"...","part":{"callID":"...","tool":"bash","state":{"status":"completed","input":{...},"output":"..."}}}
		if part, ok := obj["part"].(map[string]any); ok {
			toolName := firstNonEmptyStr(part, "tool", "name")
			if toolName == "" {
				toolName = "Tool"
			}
			callID := firstNonEmptyStr(part, "callID", "id")
			if callID == "" {
				p.stepSeq++
				callID = fmt.Sprintf("oc-tool-%d", p.stepSeq)
			}
			status := "running"
			var inputStr, outputStr string
			if state, ok := part["state"].(map[string]any); ok {
				switch strings.ToLower(firstNonEmptyStr(state, "status")) {
				case "completed", "done", "success":
					status = "done"
				case "error", "failed":
					status = "error"
				}
				if rawIn, ok := state["input"]; ok {
					inputStr = summarizeAny(rawIn, 800)
					p.handleToolUseSpecial(toolName, rawIn, &res)
				}
				if rawOut, ok := state["output"]; ok {
					outputStr = summarizeAny(rawOut, 1500)
				} else if errMsg := firstNonEmptyStr(state, "error"); errMsg != "" {
					outputStr = truncateStr(errMsg, 1500)
				}
			}
			kind := "tool"
			if strings.EqualFold(toolName, "bash") || strings.EqualFold(toolName, "powershell") {
				kind = "command"
			}
			p.addStep(&res, Step{
				ID:     callID,
				Kind:   kind,
				Name:   toolName,
				Input:  inputStr,
				Output: outputStr,
				Status: status,
			})
			if status == "error" && isPermissionErrorText(outputStr) {
				res.PermissionDenied = true
			}
			return res, true
		}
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
		params := obj["parameters"]
		if params == nil {
			params = obj["input"]
		}
		p.addStep(&res, Step{
			ID:     id,
			Kind:   "tool",
			Name:   name,
			Input:  summarizeAny(params, 1000),
			Status: "running",
		})
		p.handleToolUseSpecial(name, params, &res)
		return res, true

	case "tool_result":
		// Gemini CLI stream-json tool_result
		id, _ := obj["tool_id"].(string)
		status := "done"
		isErr := false
		if st, _ := obj["status"].(string); strings.EqualFold(st, "error") {
			status = "error"
			isErr = true
		}
		outStr := summarizeAny(obj["output"], 2000)
		p.addStep(&res, Step{
			ID:     id,
			Kind:   "tool",
			Output: outStr,
			Status: status,
		})
		if isErr && isPermissionErrorText(outStr) {
			res.PermissionDenied = true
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
		if u := extractAnyUsageFromEvent(obj); u != nil {
			res.Usage = u
		}
		return res, true

	case "item.agent_message.delta", "agent_message_delta", "response.output_text.delta":
		// Codex / TRAE streaming text delta events (preserve whitespace/newlines verbatim!)
		delta := firstRawStr(obj, "delta", "text")
		if delta == "" {
			if item, ok := obj["item"].(map[string]any); ok {
				delta = firstRawStr(item, "delta", "text")
			}
		}
		if delta != "" {
			itemID := firstNonEmptyStr(obj, "item_id", "itemId", "id")
			if itemID != "" {
				if p.codexItemText == nil {
					p.codexItemText = make(map[string]string)
				}
				p.codexItemText[itemID] += delta
			}
			p.seenTextStream = true
			p.codexMessageStarted = true
			res.TextDelta = delta
		}
		return res, true

	case "item.reasoning.delta", "reasoning_delta", "item.reasoning_summary_text.delta":
		delta := firstRawStr(obj, "delta", "text")
		if delta != "" {
			itemID := firstNonEmptyStr(obj, "item_id", "itemId", "id")
			if itemID == "" {
				itemID = "codex-reasoning-stream"
			}
			if p.codexReasoningText == nil {
				p.codexReasoningText = make(map[string]string)
			}
			p.codexReasoningText[itemID] += delta
			p.seenThinkingStream = true
			p.addStep(&res, Step{
				ID:     itemID,
				Kind:   "thought",
				Name:   "Reasoning",
				Output: truncateStr(p.codexReasoningText[itemID], 2000),
				Status: "running",
			})
		}
		return res, true

	case "item.started", "item.completed", "item.updated":
		// Codex / TRAE exec --json events (supports incremental updates without waiting for item.completed)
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
			txt := extractCodexItemText(item)
			if txt != "" {
				if p.codexItemText == nil {
					p.codexItemText = make(map[string]string)
				}
				prev := p.codexItemText[itemID]
				var delta string
				switch {
				case prev == "":
					if p.codexMessageStarted && len(p.codexItemText) > 0 {
						delta = "\n" + txt
					} else {
						delta = txt
					}
					p.codexItemText[itemID] = txt
					p.codexMessageStarted = true
				case strings.HasPrefix(txt, prev):
					delta = txt[len(prev):]
					p.codexItemText[itemID] = txt
				case evType == "item.completed" && len(txt) > len(prev):
					delta = txt[len(prev):]
					p.codexItemText[itemID] = txt
				}
				if delta != "" {
					p.seenTextStream = true
					res.TextDelta = delta
				}
			}
			if evType == "item.completed" && p.codexItemText[itemID] != "" && !strings.HasSuffix(p.codexItemText[itemID], "\n") {
				// Keep multi-message paragraphs separated cleanly without re-emitting content.
				res.TextDelta += "\n"
				p.codexItemText[itemID] += "\n"
			}
		case "command_execution":
			cmdStr, _ := item["command"].(string)
			outStr, _ := item["aggregated_output"].(string)
			st := "running"
			if evType == "item.completed" {
				st = "done"
				status := firstNonEmptyStr(item, "status")
				if code, _ := item["exit_code"].(float64); code != 0 || status == "failed" || status == "error" {
					st = "error"
				}
			}
			p.addStep(&res, Step{
				ID:     itemID,
				Kind:   "command",
				Name:   "Bash",
				Input:  truncateStr(cmdStr, 800),
				Output: truncateStr(outStr, 2000),
				Status: st,
			})
		case "reasoning":
			txt := extractCodexItemText(item)
			if txt != "" {
				if p.codexReasoningText == nil {
					p.codexReasoningText = make(map[string]string)
				}
				p.codexReasoningText[itemID] = txt
				st := "running"
				if evType == "item.completed" {
					st = "done"
				}
				p.addStep(&res, Step{
					ID:     itemID,
					Kind:   "thought",
					Name:   "Reasoning",
					Output: truncateStr(txt, 2000),
					Status: st,
				})
			}
		case "file_change":
			st := "running"
			if evType == "item.completed" {
				st = "done"
			}
			p.addStep(&res, Step{
				ID:     itemID,
				Kind:   "tool",
				Name:   "FileChange",
				Output: summarizeAny(item["changes"], 1500),
				Status: st,
			})
		case "mcp_tool_call", "tool_call", "web_search":
			st := "running"
			if evType == "item.completed" {
				st = "done"
				if errVal := item["error"]; errVal != nil && summarizeAny(errVal, 200) != "" {
					st = "error"
				}
			}
			name := firstNonEmptyStr(item, "tool", "name")
			if name == "" {
				name = itemType
			}
			p.addStep(&res, Step{
				ID:     itemID,
				Kind:   "tool",
				Name:   name,
				Input:  summarizeAny(item["arguments"], 800),
				Output: summarizeAny(item["result"], 1500),
				Status: st,
			})
		case "context_compaction", "compaction":
			st := "running"
			if evType == "item.completed" {
				st = "done"
			}
			p.addStep(&res, Step{
				ID:     itemID,
				Kind:   "compact",
				Name:   "上下文已压缩",
				Output: buildCompactionSummary(item),
				Status: st,
			})
		case "todo_list":
			if items, ok := item["items"].([]any); ok {
				p.replaceTodosFromList(items, &res)
			}
		}
		return res, true

	case "result", "turn.completed":
		if r, _ := obj["result"].(string); r != "" {
			res.ReplaceText = r
		}
		if denials, ok := obj["permission_denials"].([]any); ok && len(denials) > 0 {
			res.PermissionDenied = true
		}
		u := extractAnyUsageFromEvent(obj)
		if u != nil && (u.ContextFootprint() > 0 || u.ContextWindow > 0) {
			res.Usage = u
			res.UsageIsCumulative = true
			if u.ContextFootprint() > 0 {
				res.UsageNote = fmt.Sprintf("tokens: %d in / %d out", u.InputTokens+u.CacheReadTokens+u.CacheCreationTokens, u.OutputTokens)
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
			p.addStep(&res, Step{
				ID:     fmt.Sprintf("err-%d", p.stepSeq),
				Kind:   "error",
				Name:   "Error",
				Output: msg,
				Status: "error",
			})
			if isPermissionErrorText(msg) {
				res.PermissionDenied = true
			}
		}
		return res, true
	}

	// Never leak unrecognized structured stream-json protocol events (any JSON object with a "type" field)
	// into assistant TextDelta for structured streaming CLIs.
	if evType != "" && (p.kind == "claude" || p.kind == "claude-deepseek" || p.kind == "codebuddy" || p.kind == "codex" || p.kind == "gemini" || p.kind == "opencode") {
		return res, true
	}

	return ParseResult{}, false
}

func (p *StreamParser) handleToolUseSpecial(name string, inputAny any, res *ParseResult) {
	input, ok := inputAny.(map[string]any)
	if !ok {
		return
	}
	lowerName := strings.ToLower(strings.TrimSpace(name))
	switch lowerName {
	case "todowrite", "todo_write":
		if list, ok := input["todos"].([]any); ok {
			p.replaceTodosFromList(list, res)
		}
	case "taskcreate", "task_create":
		subject := firstNonEmptyStr(input, "subject", "title", "content")
		if subject != "" {
			p.taskSeq++
			id := firstNonEmptyStr(input, "id", "taskId")
			if id == "" {
				id = strconv.Itoa(p.taskSeq)
			}
			activeForm := firstNonEmptyStr(input, "activeForm", "active_form")
			status := normalizeTodoStatus(firstNonEmptyStr(input, "status"))
			p.todos = append(p.todos, TodoItem{
				ID:         id,
				Content:    subject,
				Status:     status,
				ActiveForm: activeForm,
			})
			res.TodosUpdated = true
			res.Todos = cloneTodos(p.todos)
		}
	case "taskupdate", "task_update":
		taskID := stringFromAny(input["taskId"])
		if taskID == "" {
			taskID = stringFromAny(input["id"])
		}
		if taskID == "" {
			return
		}
		rawStatus := strings.ToLower(strings.TrimSpace(firstNonEmptyStr(input, "status")))
		if rawStatus == "deleted" || rawStatus == "delete" || rawStatus == "removed" {
			filtered := make([]TodoItem, 0, len(p.todos))
			for _, t := range p.todos {
				if t.ID != taskID {
					filtered = append(filtered, t)
				}
			}
			p.todos = filtered
			res.TodosUpdated = true
			res.Todos = cloneTodos(p.todos)
			return
		}
		found := false
		for i := range p.todos {
			if p.todos[i].ID == taskID {
				found = true
				if rawStatus != "" {
					p.todos[i].Status = normalizeTodoStatus(rawStatus)
				}
				if sub := firstNonEmptyStr(input, "subject", "title", "content"); sub != "" {
					p.todos[i].Content = sub
				}
				if af := firstNonEmptyStr(input, "activeForm", "active_form"); af != "" {
					p.todos[i].ActiveForm = af
				}
				break
			}
		}
		if !found {
			if sub := firstNonEmptyStr(input, "subject", "title", "content"); sub != "" {
				p.todos = append(p.todos, TodoItem{
					ID:         taskID,
					Content:    sub,
					Status:     normalizeTodoStatus(rawStatus),
					ActiveForm: firstNonEmptyStr(input, "activeForm", "active_form"),
				})
			}
		}
		res.TodosUpdated = true
		res.Todos = cloneTodos(p.todos)

	case "askuserquestion", "ask_user_question":
		actions := parseAskUserQuestionActions(input)
		if len(actions) > 0 {
			res.Actions = append(res.Actions, actions...)
		}
	}
}

func (p *StreamParser) replaceTodosFromList(list []any, res *ParseResult) {
	next := make([]TodoItem, 0, len(list))
	for i, raw := range list {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		content := firstNonEmptyStr(item, "content", "subject", "text", "title")
		if content == "" {
			continue
		}
		id := stringFromAny(item["id"])
		if id == "" {
			id = strconv.Itoa(i + 1)
		}
		status := normalizeTodoStatus(firstNonEmptyStr(item, "status"))
		if completed, ok := item["completed"].(bool); ok && completed {
			status = "completed"
		}
		next = append(next, TodoItem{
			ID:         id,
			Content:    content,
			Status:     status,
			ActiveForm: firstNonEmptyStr(item, "activeForm", "active_form"),
		})
	}
	p.todos = next
	if len(next) > p.taskSeq {
		p.taskSeq = len(next)
	}
	res.TodosUpdated = true
	res.Todos = cloneTodos(p.todos)
}

func parseAskUserQuestionActions(input map[string]any) []Action {
	var out []Action
	addOpts := func(qIdx int, opts []any) {
		for oIdx, rawOpt := range opts {
			opt, ok := rawOpt.(map[string]any)
			if !ok {
				if s, ok := rawOpt.(string); ok && strings.TrimSpace(s) != "" {
					label := strings.TrimSpace(s)
					style := "secondary"
					if len(out) == 0 {
						style = "primary"
					}
					out = append(out, Action{
						ID:        fmt.Sprintf("ask-%d-%d", qIdx, oIdx),
						Label:     label,
						Style:     style,
						Kind:      "reply",
						ReplyText: label,
					})
				}
				continue
			}
			label := firstNonEmptyStr(opt, "label", "title", "value")
			if label == "" {
				continue
			}
			desc := firstNonEmptyStr(opt, "description")
			style := "secondary"
			if len(out) == 0 {
				style = "primary"
			}
			out = append(out, Action{
				ID:          fmt.Sprintf("ask-%d-%d", qIdx, oIdx),
				Label:       label,
				Description: desc,
				Style:       style,
				Kind:        "reply",
				ReplyText:   label,
			})
		}
	}

	if questions, ok := input["questions"].([]any); ok {
		for qIdx, rawQ := range questions {
			qMap, ok := rawQ.(map[string]any)
			if !ok {
				continue
			}
			if opts, ok := qMap["options"].([]any); ok {
				addOpts(qIdx, opts)
			}
		}
	} else if opts, ok := input["options"].([]any); ok {
		addOpts(0, opts)
	}
	return out
}

// PermissionDenialActions returns the canonical approval & fallback cards when a CLI
// blocks a tool or Bash command due to the active permission mode.
func PermissionDenialActions() []Action {
	return []Action{
		{
			ID:             "allow-bash-continue",
			Label:          "允许执行命令 (Bash) 并继续",
			Style:          "primary",
			Kind:           "set_permission_and_reply",
			PermissionMode: "bypassPermissions",
			ReplyText:      "已将权限模式切换为允许执行命令（含 Bash），请立即继续执行刚才被拦截的操作。",
		},
		{
			ID:             "allow-edits-continue",
			Label:          "仅允许编辑文件并继续",
			Style:          "secondary",
			Kind:           "set_permission_and_reply",
			PermissionMode: "acceptEdits",
			ReplyText:      "已允许编辑文件，请继续（暂不执行危险命令）。",
		},
	}
}

func isPermissionErrorText(s string) bool {
	lower := strings.ToLower(s)
	phrases := []string{
		"permission_denial",
		"permission denied",
		"requested permissions",
		"haven't granted",
		"not allowed in",
		"requires approval",
		"approval required",
		"bypasspermissions",
		"blocked by permission",
		"bash permission",
		"没有权限",
		"权限被拒",
		"权限不足",
		"未授予",
		"需要授权",
		"被拦截",
	}
	for _, p := range phrases {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// DetectPermissionDeniedText inspects final assistant output and stderr to catch cases
// where a CLI stopped due to permission restrictions without emitting permission_denials.
func DetectPermissionDeniedText(content, stderr, currentPermissionMode string) bool {
	if currentPermissionMode == "bypassPermissions" {
		return false
	}
	if isPermissionErrorText(stderr) {
		return true
	}
	lower := strings.ToLower(content)
	if strings.Contains(lower, "haven't granted") ||
		strings.Contains(lower, "requested permissions") ||
		strings.Contains(lower, "permission_denial") ||
		strings.Contains(lower, "requires approval") ||
		strings.Contains(lower, "没有执行命令权限") ||
		strings.Contains(lower, "没有 bash 权限") ||
		strings.Contains(lower, "缺少 bash 权限") ||
		strings.Contains(lower, "权限被拦截") ||
		strings.Contains(lower, "权限被拒绝") ||
		strings.Contains(lower, "无法直接执行命令") {
		return true
	}
	// Heuristic: mentions both permission/授权 AND bash/命令 + blocked/无法/需要
	hasPerm := strings.Contains(lower, "权限") || strings.Contains(lower, "授权") || strings.Contains(lower, "permission")
	hasTool := strings.Contains(lower, "bash") || strings.Contains(lower, "命令") || strings.Contains(lower, "终端") || strings.Contains(lower, "工具")
	hasBlock := strings.Contains(lower, "无法") || strings.Contains(lower, "未能") || strings.Contains(lower, "拒绝") || strings.Contains(lower, "拦截") || strings.Contains(lower, "需要你") || strings.Contains(lower, "denied") || strings.Contains(lower, "blocked")
	return hasPerm && hasTool && hasBlock
}

var (
	choiceCueRe        = regexp.MustCompile(`(?i)(需要你操作|任选其一|请选择|你可以选择|请确认|选择以下|以下方案|以下选项|供你选择|你希望|你想让我|choose one|select one|pick one|please choose|please select|which option|how would you like to proceed|next step.*choose|options\s*[:：])`)
	nextStepCueRe      = regexp.MustCompile(`(?i)(下一步可选|下一步建议|下一步可以|下一步方向|下一步\s*[:：]|接下来可以|接下来可选|接下来建议|可选方向|可选下一步|建议下一步|后续可选|可继续推进|next steps?\s*[:：]|suggested next|you can also)`)
	numberedRe         = regexp.MustCompile(`^(?:(\d+)[.)、]|([①②③④⑤⑥])|[（(](\d+)[）)]|([A-Fa-f])[.)、])\s*(.+)$`)
	inlineCircledRe    = regexp.MustCompile(`[①②③④⑤⑥]`)
	inlineParenNumRe   = regexp.MustCompile(`[（(]([1-6])[）)]`)
	inlineDigitParenRe = regexp.MustCompile(`(?:^|[\s；;，,])([1-6])[.)]\s+`)
	inlineLetterRe     = regexp.MustCompile(`(?:^|[\s；;，,])([A-Fa-f])[.)、]\s+`)
	markdownBold       = regexp.MustCompile(`\*\*([^*]+)\*\*`)
)

func circledDigitValue(s string) int {
	switch s {
	case "①":
		return 1
	case "②":
		return 2
	case "③":
		return 3
	case "④":
		return 4
	case "⑤":
		return 5
	case "⑥":
		return 6
	default:
		return 0
	}
}

type parsedChoiceItem struct {
	num   int
	raw   string
	label string
}

func trimChoiceSegment(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "；;。.,，、 \t")
	return strings.TrimSpace(s)
}

// parseInlineChoiceItems parses single-line inline option lists such as:
// "① 筛查/复核记录导出 CSV；② 黑名单批量导入 CSV；③ 进入质量阶段做独立评审与端到端冒烟。"
func parseInlineChoiceItems(tail string) []parsedChoiceItem {
	tail = strings.TrimSpace(tail)
	if tail == "" {
		return nil
	}

	type marker struct {
		num      int
		start    int
		contentS int
	}

	collect := func(markers []marker) []parsedChoiceItem {
		if len(markers) < 2 || len(markers) > 6 {
			return nil
		}
		if markers[0].num != 1 {
			return nil
		}
		for i := 1; i < len(markers); i++ {
			if markers[i].num != markers[i-1].num+1 {
				return nil
			}
		}
		items := make([]parsedChoiceItem, 0, len(markers))
		for i, mk := range markers {
			end := len(tail)
			if i+1 < len(markers) {
				end = markers[i+1].start
			}
			seg := trimChoiceSegment(tail[mk.contentS:end])
			lbl := cleanChoiceLabel(seg)
			if lbl == "" {
				return nil
			}
			items = append(items, parsedChoiceItem{num: mk.num, raw: seg, label: lbl})
		}
		return items
	}

	// 1. Circled digits ① ② ③ ...
	if locs := inlineCircledRe.FindAllStringIndex(tail, -1); len(locs) >= 2 {
		markers := make([]marker, 0, len(locs))
		for _, loc := range locs {
			n := circledDigitValue(tail[loc[0]:loc[1]])
			if n > 0 {
				markers = append(markers, marker{num: n, start: loc[0], contentS: loc[1]})
			}
		}
		if items := collect(markers); len(items) >= 2 {
			return items
		}
	}

	// 2. Parenthesized digits (1) (2) / （1）（2）
	if locs := inlineParenNumRe.FindAllStringSubmatchIndex(tail, -1); len(locs) >= 2 {
		markers := make([]marker, 0, len(locs))
		for _, loc := range locs {
			n, _ := strconv.Atoi(tail[loc[2]:loc[3]])
			if n > 0 {
				markers = append(markers, marker{num: n, start: loc[0], contentS: loc[1]})
			}
		}
		if items := collect(markers); len(items) >= 2 {
			return items
		}
	}

	// 3. Inline numbered 1) ...; 2) ... or 1. ...；2. ...
	if locs := inlineDigitParenRe.FindAllStringSubmatchIndex(tail, -1); len(locs) >= 2 {
		markers := make([]marker, 0, len(locs))
		for _, loc := range locs {
			n, _ := strconv.Atoi(tail[loc[2]:loc[3]])
			if n > 0 {
				markers = append(markers, marker{num: n, start: loc[0], contentS: loc[1]})
			}
		}
		if items := collect(markers); len(items) >= 2 {
			return items
		}
	}

	// 4. Inline letters A. ...；B. ...
	if locs := inlineLetterRe.FindAllStringSubmatchIndex(tail, -1); len(locs) >= 2 {
		markers := make([]marker, 0, len(locs))
		for _, loc := range locs {
			ch := strings.ToUpper(tail[loc[2]:loc[3]])
			if len(ch) == 1 && ch[0] >= 'A' && ch[0] <= 'F' {
				markers = append(markers, marker{num: int(ch[0]-'A') + 1, start: loc[0], contentS: loc[1]})
			}
		}
		if items := collect(markers); len(items) >= 2 {
			return items
		}
	}

	return nil
}

// ExtractChoiceActions scans an assistant response for either:
// 1. A blocking decision prompt (e.g., "需要你操作（任选其一）：\n1. ...\n2. ...")
// 2. A non-blocking next-step suggestion list (inline "下一步可选：① ...；② ...；③ ..." or multi-line)
// and returns clickable Action buttons.
func ExtractChoiceActions(content string) []Action {
	if strings.TrimSpace(content) == "" {
		return nil
	}

	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	inFence := false
	lastCueLine := -1
	lastCueEnd := 0
	isNonBlocking := false

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if loc := choiceCueRe.FindStringIndex(trimmed); loc != nil {
			lastCueLine = i
			lastCueEnd = loc[1]
			isNonBlocking = false
		} else if loc := nextStepCueRe.FindStringIndex(trimmed); loc != nil {
			lastCueLine = i
			lastCueEnd = loc[1]
			isNonBlocking = true
		}
	}
	if lastCueLine < 0 {
		return nil
	}

	var items []parsedChoiceItem

	// 1. Try inline options on the cue line itself (e.g. "下一步可选：① ...；② ...；③ ...").
	cueLineTrimmed := strings.TrimSpace(lines[lastCueLine])
	if lastCueEnd >= 0 && lastCueEnd < len(cueLineTrimmed) {
		tail := strings.TrimLeft(cueLineTrimmed[lastCueEnd:], "：:* \t")
		// Also include immediately following wrapped continuation line if inline options wrap across 1 line.
		if lastCueLine+1 < len(lines) {
			nextTrim := strings.TrimSpace(lines[lastCueLine+1])
			if nextTrim != "" && !strings.HasPrefix(nextTrim, "```") && !strings.HasPrefix(nextTrim, "#") && numberedRe.FindStringSubmatch(nextTrim) == nil {
				if inlineCircledRe.MatchString(nextTrim) || inlineParenNumRe.MatchString(nextTrim) {
					tail += " " + nextTrim
				}
			}
		}
		items = parseInlineChoiceItems(tail)
	}

	// 2. Fall back to multi-line numbered / circled / lettered options below the cue line.
	if len(items) < 2 {
		items = nil
		inFence = false
		for i := lastCueLine + 1; i < len(lines); i++ {
			rawLine := lines[i]
			trimmed := strings.TrimSpace(rawLine)
			if strings.HasPrefix(trimmed, "```") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			indent := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
			if indent >= 2 {
				continue
			}
			m := numberedRe.FindStringSubmatch(trimmed)
			if m == nil {
				if len(items) >= 2 && (strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "---")) {
					break
				}
				continue
			}
			var num int
			if m[1] != "" {
				num, _ = strconv.Atoi(m[1])
			} else if m[2] != "" {
				num = circledDigitValue(m[2])
			} else if m[3] != "" {
				num, _ = strconv.Atoi(m[3])
			} else if m[4] != "" {
				ch := strings.ToUpper(m[4])
				num = int(ch[0]-'A') + 1
			}
			if num <= 0 {
				continue
			}
			if len(items) == 0 && num != 1 {
				continue
			}
			if len(items) > 0 && num != items[len(items)-1].num+1 {
				break
			}
			text := trimChoiceSegment(m[5])
			label := cleanChoiceLabel(text)
			if label == "" {
				continue
			}
			items = append(items, parsedChoiceItem{num: num, raw: text, label: label})
		}
	}

	if len(items) < 2 || len(items) > 6 {
		return nil
	}

	actions := make([]Action, 0, len(items))
	for idx, it := range items {
		lower := strings.ToLower(it.raw)
		replyText := fmt.Sprintf("我选择第 %d 项：%s", it.num, it.label)
		if isNonBlocking {
			replyText = fmt.Sprintf("继续执行：%s", it.label)
		}
		act := Action{
			ID:          fmt.Sprintf("choice-%d", it.num),
			Label:       fmt.Sprintf("%d. %s", it.num, it.label),
			Style:       "secondary",
			Kind:        "reply",
			ReplyText:   replyText,
			NonBlocking: isNonBlocking,
		}
		if strings.Contains(lower, "原始终端") || (strings.Contains(lower, "终端") && strings.Contains(lower, "手动")) || strings.Contains(lower, "run manually") {
			continue
		} else if (strings.Contains(lower, "允许") || strings.Contains(lower, "授予") || strings.Contains(lower, "放行") || strings.Contains(lower, "allow")) &&
			(strings.Contains(lower, "bash") || strings.Contains(lower, "命令") || strings.Contains(lower, "权限") || strings.Contains(lower, "bypass")) {
			act.Kind = "set_permission_and_reply"
			act.PermissionMode = "bypassPermissions"
			act.Style = "primary"
			act.ReplyText = "已将权限模式切换为允许执行命令（含 Bash），请立即继续执行刚才被拦截的操作。"
			act.NonBlocking = false
		} else if idx == 0 {
			act.Style = "secondary"
		}
		actions = append(actions, act)
	}
	return actions
}

// DetectQuestionPrompt reports whether the final assistant message explicitly asks the user
// to confirm, approve, or decide something (even without numbered choice buttons).
func DetectQuestionPrompt(content string) bool {
	s := strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	if s == "" {
		return false
	}
	// Look at the trailing non-empty non-code lines (up to 6 lines).
	lines := strings.Split(s, "\n")
	var tail []string
	inCode := false
	for i := len(lines) - 1; i >= 0 && len(tail) < 6; i-- {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "```") {
			inCode = !inCode
			continue
		}
		if inCode || t == "" {
			continue
		}
		tail = append(tail, t)
	}
	if len(tail) == 0 {
		return false
	}

	isQuestionLine := func(line string) bool {
		// Ignore URLs with query strings unless the line truly ends with a question mark outside a URL.
		if strings.Contains(line, "http://") || strings.Contains(line, "https://") {
			if idx := strings.LastIndexAny(line, " \t"); idx >= 0 {
				lastToken := line[idx+1:]
				if strings.HasPrefix(lastToken, "http://") || strings.HasPrefix(lastToken, "https://") {
					return false
				}
			} else {
				return false
			}
		}
		return strings.HasSuffix(line, "?") || strings.HasSuffix(line, "？") ||
			strings.HasSuffix(line, "？)") || strings.HasSuffix(line, "?)") ||
			strings.HasSuffix(line, "？**") || strings.HasSuffix(line, "?**")
	}

	lastLineLower := strings.ToLower(tail[0])
	directConfirmCues := []string{
		"请确认", "请告诉我", "请选择", "请拍板", "等待你的确认", "等待你确认", "待你确认",
		"please confirm", "let me know", "awaiting your confirmation", "please choose", "please select",
	}
	for _, cue := range directConfirmCues {
		if strings.Contains(lastLineLower, cue) {
			return true
		}
	}

	hasQuestionLine := false
	for _, line := range tail {
		if isQuestionLine(line) {
			hasQuestionLine = true
			break
		}
	}
	if !hasQuestionLine {
		return false
	}

	joinedLower := strings.ToLower(strings.Join(tail, " "))
	cues := []string{
		"请确认", "请问", "是否", "要不要", "需要我", "你希望", "您希望", "你倾向", "您倾向",
		"选择哪", "用哪", "哪种", "方案", "继续吗", "可以吗", "行吗", "拍板", "告诉我",
		"confirm", "would you like", "should i", "do you want", "do you prefer",
		"which option", "which approach", "please choose", "proceed?", "approve", "let me know",
	}
	for _, cue := range cues {
		if strings.Contains(joinedLower, cue) {
			return true
		}
	}
	return false
}

func cleanChoiceLabel(s string) string {
	// Prefer the bold headline if item starts with **Headline**：detail
	if m := markdownBold.FindStringSubmatch(s); m != nil && strings.HasPrefix(strings.TrimSpace(s), "**") {
		s = strings.TrimSpace(m[1])
	} else {
		s = markdownBold.ReplaceAllString(s, "$1")
		s = strings.ReplaceAll(s, "`", "")
		// Trim trailing explanation after Chinese/ASCII colon if headline is already descriptive
		for _, sep := range []string{"：", ": "} {
			if head, _, ok := strings.Cut(s, sep); ok && len([]rune(strings.TrimSpace(head))) >= 4 {
				s = strings.TrimSpace(head)
				break
			}
		}
	}
	s = strings.TrimRight(strings.TrimSpace(s), "：:，,。.")
	runes := []rune(s)
	if len(runes) > 48 {
		return string(runes[:48]) + "…"
	}
	return s
}

func extractAnyUsageFromEvent(obj map[string]any) *Usage {
	var u *Usage
	merge := func(cand *Usage) {
		if cand == nil {
			return
		}
		if u == nil {
			cp := *cand
			u = &cp
			return
		}
		if cand.ContextWindow > u.ContextWindow {
			u.ContextWindow = cand.ContextWindow
		}
		if cand.ContextFootprint() > u.ContextFootprint() {
			cw := u.ContextWindow
			cp := *cand
			if cw > cp.ContextWindow {
				cp.ContextWindow = cw
			}
			u = &cp
		}
	}

	if usageMap, ok := obj["usage"].(map[string]any); ok {
		merge(extractUsageMap(usageMap))
	}
	if usageMeta, ok := obj["usageMetadata"].(map[string]any); ok {
		merge(extractUsageMap(usageMeta))
	}
	if statsMap, ok := obj["stats"].(map[string]any); ok {
		merge(extractUsageMap(statsMap))
		if modelsMap, ok := statsMap["models"].(map[string]any); ok {
			merge(extractModelUsageMap(modelsMap))
		}
	}
	if modelUsage, ok := obj["modelUsage"].(map[string]any); ok {
		merge(extractModelUsageMap(modelUsage))
	}
	return u
}

func extractModelUsageMap(modelUsage map[string]any) *Usage {
	var agg Usage
	hasAny := false
	for _, v := range modelUsage {
		mu, ok := v.(map[string]any)
		if !ok {
			continue
		}
		// Some CLIs nest tokens under "tokens": {...}
		sub := extractUsageMap(mu)
		if sub == nil {
			if tokObj, ok := mu["tokens"].(map[string]any); ok {
				sub = extractUsageMap(tokObj)
			}
		}
		if sub == nil {
			continue
		}
		hasAny = true
		agg.InputTokens += sub.InputTokens
		agg.OutputTokens += sub.OutputTokens
		agg.CacheReadTokens += sub.CacheReadTokens
		agg.CacheCreationTokens += sub.CacheCreationTokens
		if sub.ContextWindow > agg.ContextWindow {
			agg.ContextWindow = sub.ContextWindow
		}
	}
	if !hasAny {
		return nil
	}
	return &agg
}

func firstIntFromMap(m map[string]any, keys ...string) int {
	for _, k := range keys {
		if v := intFromAny(m[k]); v > 0 {
			return v
		}
	}
	return 0
}

func extractUsageMap(m map[string]any) *Usage {
	if m == nil {
		return nil
	}
	inT := firstIntFromMap(m, "input_tokens", "inputTokens", "prompt_tokens", "promptTokenCount", "prompt_token_count", "input")
	outT := firstIntFromMap(m, "output_tokens", "outputTokens", "completion_tokens", "candidatesTokenCount", "candidates_token_count", "output")
	cacheR := firstIntFromMap(m, "cache_read_input_tokens", "cacheReadInputTokens", "cached_tokens", "cached_input_tokens", "cachedContentTokenCount", "cache_read_tokens", "cached")
	cacheC := firstIntFromMap(m, "cache_creation_input_tokens", "cacheCreationInputTokens", "cache_creation_tokens")
	cw := firstIntFromMap(m, "context_window", "contextWindow", "max_context_tokens")

	// OpenAI / Codex nested prompt_tokens_details.cached_tokens
	if cacheR == 0 {
		if details, ok := m["prompt_tokens_details"].(map[string]any); ok {
			cacheR = firstIntFromMap(details, "cached_tokens", "cachedTokens")
		}
	}
	if cacheR == 0 {
		if details, ok := m["input_tokens_details"].(map[string]any); ok {
			cacheR = firstIntFromMap(details, "cached_tokens", "cachedTokens")
		}
	}

	// Fallback if only total_tokens / totalTokenCount is provided.
	if inT == 0 && outT == 0 && cacheR == 0 && cacheC == 0 {
		total := firstIntFromMap(m, "total_tokens", "totalTokens", "totalTokenCount", "total_token_count")
		if total > 0 {
			inT = total
		}
	}

	if inT == 0 && outT == 0 && cacheR == 0 && cacheC == 0 && cw == 0 {
		return nil
	}
	return &Usage{
		InputTokens:         inT,
		OutputTokens:        outT,
		CacheReadTokens:     cacheR,
		CacheCreationTokens: cacheC,
		ContextWindow:       cw,
	}
}

func intFromAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	default:
		return 0
	}
}

func floatFromAny(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	default:
		return 0
	}
}

func stringFromAny(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	default:
		return ""
	}
}

func firstNonEmptyStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := stringFromAny(m[k]); s != "" {
			return s
		}
	}
	return ""
}

// firstRawStr returns the first non-empty string value without trimming whitespace (for streaming deltas).
func firstRawStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func normalizeTodoStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "completed", "done", "finished":
		return "completed"
	case "in_progress", "in-progress", "running", "active":
		return "in_progress"
	default:
		return "pending"
	}
}

func cloneTodos(in []TodoItem) []TodoItem {
	if len(in) == 0 {
		return nil
	}
	out := make([]TodoItem, len(in))
	copy(out, in)
	return out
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

// MarshalJSONNoEscape marshals v to compact JSON without escaping '<', '>', or '&' as \u003c/\u003e/\u0026.
func MarshalJSONNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func summarizeAny(v any, maxLen int) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return truncateStr(x, maxLen)
	case []any:
		// Extract readable text from Anthropic/CodeBuddy content block arrays like
		// [{"type":"text","text":"..."}].
		var parts []string
		allText := len(x) > 0
		for _, item := range x {
			m, ok := item.(map[string]any)
			if !ok {
				allText = false
				break
			}
			if bt, _ := m["type"].(string); bt == "text" {
				if t, ok := m["text"].(string); ok {
					parts = append(parts, t)
					continue
				}
			}
			allText = false
			break
		}
		if allText && len(parts) > 0 {
			return truncateStr(strings.Join(parts, "\n"), maxLen)
		}
		b, err := MarshalJSONNoEscape(x)
		if err != nil {
			return truncateStr(fmt.Sprint(v), maxLen)
		}
		return truncateStr(string(b), maxLen)
	default:
		b, err := MarshalJSONNoEscape(x)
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

// extractCodexItemText extracts text from Codex/TRAE item objects (direct "text" field or content array).
func extractCodexItemText(item map[string]any) string {
	if txt, ok := item["text"].(string); ok && txt != "" {
		return txt
	}
	if content, ok := item["content"].([]any); ok {
		var parts []string
		for _, c := range content {
			if m, ok := c.(map[string]any); ok {
				if t, ok := m["text"].(string); ok && t != "" {
					parts = append(parts, t)
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "")
		}
	}
	if summary, ok := item["summary"].([]any); ok {
		var parts []string
		for _, s := range summary {
			if m, ok := s.(map[string]any); ok {
				if t, ok := m["text"].(string); ok && t != "" {
					parts = append(parts, t)
				}
			} else if t, ok := s.(string); ok && t != "" {
				parts = append(parts, t)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

// buildCompactionSummary includes token counts only when reported by the CLI.
func buildCompactionSummary(obj map[string]any) string {
	meta, ok := obj["compact_metadata"].(map[string]any)
	if !ok {
		meta = obj
	}
	var parts []string
	pre := firstIntFromMap(meta, "pre_tokens", "preTokens", "before_tokens")
	post := firstIntFromMap(meta, "post_tokens", "postTokens", "after_tokens")
	if pre > 0 && post > 0 {
		parts = append(parts, fmt.Sprintf("%d → %d tokens", pre, post))
	} else if pre > 0 {
		parts = append(parts, fmt.Sprintf("压缩前 %d tokens", pre))
	}
	switch strings.ToLower(firstNonEmptyStr(meta, "trigger", "reason")) {
	case "manual":
		parts = append(parts, "手动触发")
	case "auto":
		parts = append(parts, "自动触发")
	}
	body := firstRawStr(obj, "summary", "message", "text")
	if body == "" {
		body = extractCodexItemText(obj)
	}
	summary := strings.TrimSpace(strings.Join(parts, " · ") + "\n\n" + body)
	if utf8.RuneCountInString(summary) > 2000 {
		return string([]rune(summary)[:2000]) + "…"
	}
	return summary
}
