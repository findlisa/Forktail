package api

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"forktail/internal/adapter"
	"forktail/internal/chat"
	"forktail/internal/config"
	"forktail/internal/store"
)

func (s *Server) handleSummarizeSessionTitle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Prompt         string `json:"prompt"`
		UpdateWorktree bool   `json:"updateWorktree"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	prompt := strings.TrimSpace(body.Prompt)
	if prompt == "" {
		writeError(w, http.StatusBadRequest, "prompt is required")
		return
	}

	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ad, ok := s.cfgMgr.GetAdapter(sess.AdapterID)
	if !ok || adapter.EffectiveKind(ad) == "shell" {
		writeJSON(w, http.StatusAccepted, map[string]any{"scheduled": false})
		return
	}

	// Run asynchronously so task creation and Turn 1 are never blocked.
	go s.runSessionTitleSummary(sess, ad, prompt, body.UpdateWorktree)

	writeJSON(w, http.StatusAccepted, map[string]any{"scheduled": true})
}

func (s *Server) runSessionTitleSummary(sess store.Session, ad config.AdapterConfig, userPrompt string, updateWorktree bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Cap prompt snippet sent for title generation to keep latency under ~2-4s.
	snippet := userPrompt
	if runes := []rune(snippet); len(runes) > 400 {
		snippet = string(runes[:400]) + "..."
	}

	titlePrompt := "请将下面用户的任务需求提炼成一个极简标题（4到12个中文字，或2到5个英文词）。" +
		"严格要求：不要调用任何工具，不要加引号、书名号、序号或句号，不要任何解释，只输出一行纯标题文本。\n\n用户需求：\n" + snippet

	spec, err := adapter.BuildChatSpecWithOptions(ad, os.TempDir(), adapter.ChatOptions{
		Prompt:         titlePrompt,
		Model:          sess.Model,
		PermissionMode: "plan",
		Effort:         "low",
		DisallowedTools: []string{
			"Bash", "PowerShell", "Read", "Edit", "Write", "NotebookEdit",
			"Glob", "Grep", "Agent", "Task", "Skill", "WebFetch", "WebSearch",
		},
	})
	if err != nil {
		return
	}

	cmd := exec.CommandContext(ctx, spec.Executable, spec.Args...)
	cmd.Dir = spec.Cwd
	cmd.Env = spec.Env
	hideCmdWindow(cmd)

	outBytes, err := cmd.Output()
	if err != nil && len(outBytes) == 0 {
		return
	}

	parser := chat.NewStreamParser(spec.Kind)
	var sb strings.Builder
	sc := bufio.NewScanner(strings.NewReader(string(outBytes)))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		parsed := parser.ParseLine(sc.Text())
		if parsed.ReplaceText != "" {
			sb.Reset()
			sb.WriteString(parsed.ReplaceText)
		} else if parsed.TextDelta != "" {
			sb.WriteString(parsed.TextDelta)
		}
	}

	title := cleanGeneratedTitle(sb.String())
	if title == "" {
		return
	}

	updateCtx, uCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer uCancel()

	if updatedSess, err := s.store.UpdateSession(updateCtx, sess.ID, store.SessionPatch{Title: &title}); err == nil {
		s.events.Publish("session.updated", updatedSess)
	}
	if updateWorktree && sess.WorktreeID != "" {
		if wt, err := s.store.GetWorktree(updateCtx, sess.WorktreeID); err == nil && !wt.IsLead {
			if updatedWt, err := s.store.UpdateWorktreeName(updateCtx, wt.ID, title); err == nil {
				s.events.Publish("worktree.updated", updatedWt)
			}
		}
	}
}

func cleanGeneratedTitle(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	// Pick first meaningful non-empty line.
	var picked string
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "```") {
			continue
		}
		picked = t
		break
	}
	if picked == "" {
		return ""
	}
	// Strip markdown prefixes, quotes, brackets, and trailing punctuation.
	picked = strings.TrimLeft(picked, "#*-•> \t")
	for _, prefix := range []string{"标题：", "标题:", "Title:", "Title："} {
		if strings.HasPrefix(picked, prefix) {
			picked = strings.TrimSpace(strings.TrimPrefix(picked, prefix))
		}
	}
	picked = strings.ReplaceAll(picked, "**", "")
	picked = strings.ReplaceAll(picked, "`", "")
	picked = strings.TrimRight(picked, "。！？.!?:：;；,， ")
	picked = strings.Trim(picked, "\"'“”‘’《》【】「」『』()（） ")
	picked = strings.TrimRight(picked, "。！？.!?:：;；,， ")
	picked = strings.TrimSpace(picked)
	runes := []rune(picked)
	if len(runes) < 2 {
		return ""
	}
	if len(runes) > 22 {
		picked = string(runes[:22])
	}
	return picked
}
