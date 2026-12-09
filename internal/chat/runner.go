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

type activeRun struct {
	cancel context.CancelFunc
	job    *pty.JobObject
	done   chan struct{}
}

// Runner executes structured Chat turns for sessions, isolating env vars and binding
// every child process to a Windows Job Object.
type Runner struct {
	store   *store.Store
	publish EventPublisher

	mu     sync.Mutex
	active map[string]*activeRun
}

// NewRunner creates a new Chat turn runner.
func NewRunner(st *store.Store, publish EventPublisher) *Runner {
	return &Runner{
		store:   st,
		publish: publish,
		active:  make(map[string]*activeRun),
	}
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

// SendTurn executes a structured Chat turn with full support for permission mode,
// effort level, and local file/image attachments.
func (r *Runner) SendTurn(
	ctx context.Context,
	sess store.Session,
	wt store.Worktree,
	ad config.AdapterConfig,
	opts SendOptions,
) (TurnResult, error) {
	displayPrompt := strings.TrimSpace(opts.Prompt)
	if displayPrompt == "" && len(opts.Attachments) == 0 {
		return TurnResult{}, errors.New("prompt or attachments cannot both be empty")
	}

	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = strings.TrimSpace(sess.Model)
	}
	if model == "" {
		model = strings.TrimSpace(ad.DefaultModel)
	}

	permMode := strings.TrimSpace(opts.PermissionMode)
	if !store.IsValidPermissionMode(permMode) {
		permMode = sess.PermissionMode
	}
	permMode = adapter.NormalizePermissionMode(permMode)

	effort := strings.TrimSpace(opts.Effort)
	if !store.IsValidEffort(effort) {
		effort = sess.Effort
	}
	effort = adapter.NormalizeEffort(effort)

	// Build prompt passed to CLI (appending local attachment paths cleanly for AI agents).
	cliPrompt := displayPrompt
	if cliPrompt == "" && len(opts.Attachments) > 0 {
		cliPrompt = "请查看以下附件并协助处理。"
	}
	if len(opts.Attachments) > 0 && adapter.EffectiveKind(ad) != "shell" {
		var sb strings.Builder
		sb.WriteString(cliPrompt)
		sb.WriteString("\n\n[Attached images/files — inspect directly at these local paths:\n")
		for idx, att := range opts.Attachments {
			if att.LocalPath != "" {
				sb.WriteString(fmt.Sprintf("- #%d: %s\n", idx+1, att.LocalPath))
			}
		}
		sb.WriteString("]")
		cliPrompt = sb.String()
	}

	spec, err := adapter.BuildChatSpecWithOptions(ad, wt.Path, adapter.ChatOptions{
		Prompt:         cliPrompt,
		Model:          model,
		CLISession:     sess.CLISession,
		PermissionMode: permMode,
		Effort:         effort,
	})
	if err != nil {
		return TurnResult{}, err
	}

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

	go r.executeTurn(runCtx, ar, sess, spec, assistantMsg, model, permMode)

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
		lastUsage        *Usage
		permissionDenied bool
		streamActions    []Action
	)

	upsertStep := func(st Step) {
		mu.Lock()
		defer mu.Unlock()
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
				}
				r.emit("chat.step", map[string]any{
					"sessionId": sess.ID,
					"messageId": assistantMsg.ID,
					"steps":     steps,
				})
				return
			}
		}
		if st.Name == "" {
			st.Name = "Step"
		}
		steps = append(steps, st)
		r.emit("chat.step", map[string]any{
			"sessionId": sess.ID,
			"messageId": assistantMsg.ID,
			"steps":     steps,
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
					if lastUsage == nil {
						uCopy := *parsed.Usage
						lastUsage = &uCopy
					} else {
						if parsed.Usage.InputTokens > 0 {
							lastUsage.InputTokens = parsed.Usage.InputTokens
						}
						if parsed.Usage.OutputTokens > 0 {
							lastUsage.OutputTokens = parsed.Usage.OutputTokens
						}
						if parsed.Usage.CacheReadTokens > 0 {
							lastUsage.CacheReadTokens = parsed.Usage.CacheReadTokens
						}
						if parsed.Usage.CacheCreationTokens > 0 {
							lastUsage.CacheCreationTokens = parsed.Usage.CacheCreationTokens
						}
						if parsed.Usage.ContextWindow > 0 {
							lastUsage.ContextWindow = parsed.Usage.ContextWindow
						}
					}
					mu.Unlock()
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

	stepsBytes, _ := json.Marshal(finalSteps)
	stepsJSON := string(stepsBytes)
	if stepsJSON == "" || stepsJSON == "null" {
		stepsJSON = "[]"
	}

	actionsBytes, _ := json.Marshal(finalActions)
	actionsJSON := string(actionsBytes)
	if actionsJSON == "" || actionsJSON == "null" {
		actionsJSON = "[]"
	}

	usageJSON := "{}"
	if finalUsage != nil {
		if ub, err := json.Marshal(finalUsage); err == nil && len(ub) > 0 {
			usageJSON = string(ub)
		}
	}

	_ = r.store.UpdateMessageFull(context.Background(), assistantMsg.ID, finalContent, stepsJSON, actionsJSON, usageJSON, model, &durationMs)
	if finalCLISess != "" {
		cs := finalCLISess
		_, _ = r.store.UpdateSessionFields(context.Background(), sess.ID, nil, nil, nil, &cs)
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
}

func (r *Runner) finishWithError(sess store.Session, msg store.Message, model string, startedAt time.Time, errText string, steps []Step) {
	dur := time.Since(startedAt).Milliseconds()
	if steps == nil {
		steps = []Step{}
	}
	stepsBytes, _ := json.Marshal(steps)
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
