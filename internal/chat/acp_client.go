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
	"sync/atomic"
	"time"

	"forktail/internal/adapter"
	"forktail/internal/pty"
)

const (
	acpIdleTTL           = 10 * time.Minute
	acpInitTimeout       = 12 * time.Second
	acpSessionNewTimeout = 15 * time.Second
	acpCancelGrace       = 2500 * time.Millisecond
)

// acpTurnCallbacks receives live streaming events from an ACP session/prompt turn.
type acpTurnCallbacks struct {
	OnLogLine          func(line string)
	OnTextDelta        func(delta string)
	OnStepUpsert       func(step Step)
	OnTodosUpdate      func(todos []TodoItem)
	OnUsage            func(u Usage, cumulative bool)
	OnPermissionDenied func()
	OnCLISessionID     func(id string)
}

// acpTurnOutcome describes the result of attempting a turn via resident ACP.
type acpTurnOutcome struct {
	UsedACP    bool   // true if ACP handled the turn (even if stopped/errored mid-stream)
	Fallback   bool   // true if ACP failed before emitting output and caller should fall back to exec
	CLISession string // ACP session ID persisted for future turns
	Err        error
}

// acpPool maintains per-Cove-session warm `traecli acp serve` child processes.
type acpPool struct {
	mu           sync.Mutex
	workers      map[string]*acpWorker
	disabledBins map[string]time.Time
	closed       bool
	stopJanitor  chan struct{}
}

func newACPPool() *acpPool {
	p := &acpPool{
		workers:      make(map[string]*acpWorker),
		disabledBins: make(map[string]time.Time),
		stopJanitor:  make(chan struct{}),
	}
	go p.janitorLoop()
	return p
}

func (p *acpPool) janitorLoop() {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopJanitor:
			return
		case <-ticker.C:
			p.evictIdle()
		}
	}
}

func (p *acpPool) evictIdle() {
	now := time.Now()
	var stale []*acpWorker
	p.mu.Lock()
	for id, w := range p.workers {
		if !w.isAlive() || (!w.isBusy() && now.Sub(w.lastUsed()) > acpIdleTTL) {
			delete(p.workers, id)
			stale = append(stale, w)
		}
	}
	p.mu.Unlock()
	for _, w := range stale {
		w.Close()
	}
}

func (p *acpPool) isDisabled(exe string) bool {
	if strings.TrimSpace(os.Getenv("FORKTAIL_DISABLE_ACP")) == "1" {
		return true
	}
	key := strings.ToLower(filepath.Clean(strings.TrimSpace(exe)))
	p.mu.Lock()
	defer p.mu.Unlock()
	until, ok := p.disabledBins[key]
	if !ok {
		return false
	}
	if time.Now().After(until) {
		delete(p.disabledBins, key)
		return false
	}
	return true
}

func (p *acpPool) markDisabled(exe string, d time.Duration) {
	key := strings.ToLower(filepath.Clean(strings.TrimSpace(exe)))
	if key == "" {
		return
	}
	p.mu.Lock()
	p.disabledBins[key] = time.Now().Add(d)
	p.mu.Unlock()
}

// Evict terminates and removes any resident ACP worker associated with sessionID.
func (p *acpPool) Evict(sessionID string) {
	if p == nil || sessionID == "" {
		return
	}
	p.mu.Lock()
	w := p.workers[sessionID]
	delete(p.workers, sessionID)
	p.mu.Unlock()
	if w != nil {
		w.Close()
	}
}

// EvictAll terminates and removes every resident ACP worker without permanently closing the pool.
func (p *acpPool) EvictAll() {
	if p == nil {
		return
	}
	p.mu.Lock()
	list := make([]*acpWorker, 0, len(p.workers))
	for id, w := range p.workers {
		list = append(list, w)
		delete(p.workers, id)
	}
	p.mu.Unlock()
	for _, w := range list {
		w.Close()
	}
}

// CloseAll terminates every resident ACP worker and stops background eviction.
func (p *acpPool) CloseAll() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.stopJanitor)
	}
	list := make([]*acpWorker, 0, len(p.workers))
	for id, w := range p.workers {
		list = append(list, w)
		delete(p.workers, id)
	}
	p.mu.Unlock()
	for _, w := range list {
		w.Close()
	}
}

func acpWorkerKey(spec adapter.CommandSpec) string {
	return strings.ToLower(filepath.Clean(spec.Executable)) + "|" +
		strings.ToLower(filepath.Clean(spec.Cwd)) + "|" +
		strings.Join(spec.Args, "\x00")
}

func (p *acpPool) acquire(ctx context.Context, sessionID string, spec adapter.CommandSpec) (*acpWorker, error) {
	key := acpWorkerKey(spec)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errors.New("acp pool closed")
	}
	if existing, ok := p.workers[sessionID]; ok {
		if existing.key == key && existing.isAlive() {
			existing.touch()
			p.mu.Unlock()
			return existing, nil
		}
		delete(p.workers, sessionID)
		p.mu.Unlock()
		existing.Close()
	} else {
		p.mu.Unlock()
	}

	w, err := startACPWorker(spec, key)
	if err != nil {
		return nil, err
	}
	initCtx, cancel := context.WithTimeout(ctx, acpInitTimeout)
	err = w.initialize(initCtx)
	cancel()
	if err != nil {
		stderrSnap := w.stderrSummary()
		w.Close()
		if isACPIncompatibleError(err, stderrSnap) {
			p.markDisabled(spec.Executable, 10*time.Minute)
		}
		return nil, fmt.Errorf("acp initialize: %w", err)
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		w.Close()
		return nil, errors.New("acp pool closed")
	}
	if prev := p.workers[sessionID]; prev != nil && prev != w {
		prev.Close()
	}
	p.workers[sessionID] = w
	p.mu.Unlock()
	return w, nil
}

func isACPIncompatibleError(err error, stderr string) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error() + " " + stderr)
	return strings.Contains(s, "unrecognized subcommand") ||
		strings.Contains(s, "unknown command") ||
		strings.Contains(s, "unexpected argument") ||
		strings.Contains(s, "method not found") ||
		strings.Contains(s, "eof")
}

// RunTurn executes one chat turn against a resident ACP process, falling back cleanly if unavailable.
func (p *acpPool) RunTurn(
	ctx context.Context,
	sessionID string,
	spec adapter.CommandSpec,
	wantedCLISession string,
	permMode string,
	sysPrompt string,
	userPrompt string,
	cb acpTurnCallbacks,
) acpTurnOutcome {
	if p == nil || p.isDisabled(spec.Executable) {
		return acpTurnOutcome{Fallback: true}
	}

	w, err := p.acquire(ctx, sessionID, spec)
	if err != nil {
		if ctx.Err() != nil {
			return acpTurnOutcome{UsedACP: true, Err: ctx.Err()}
		}
		return acpTurnOutcome{Fallback: true, Err: err}
	}

	out := w.runPromptTurn(ctx, spec.Cwd, wantedCLISession, permMode, sysPrompt, userPrompt, cb)
	if out.Fallback || !w.isAlive() {
		p.Evict(sessionID)
	}
	return out
}

// --- JSON-RPC 2.0 ACP Worker ---

type jsonRPCEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *jsonRPCError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message)
}

type acpTurnState struct {
	mu               sync.Mutex
	permMode         string
	cb               acpTurnCallbacks
	emittedAny       bool
	thoughtSeq       int
	activeThoughtID  string
	activeThoughtBuf strings.Builder
	toolSteps        map[string]Step
}

func (ts *acpTurnState) markEmitted() {
	ts.mu.Lock()
	ts.emittedAny = true
	ts.mu.Unlock()
}

func (ts *acpTurnState) hasEmitted() bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.emittedAny
}

func (ts *acpTurnState) finishActiveThought() {
	ts.mu.Lock()
	id := ts.activeThoughtID
	txt := ts.activeThoughtBuf.String()
	ts.activeThoughtID = ""
	ts.activeThoughtBuf.Reset()
	ts.mu.Unlock()

	if id != "" && ts.cb.OnStepUpsert != nil {
		ts.cb.OnStepUpsert(Step{
			ID:     id,
			Kind:   "thought",
			Name:   "Thinking",
			Output: truncateStr(txt, 2000),
			Status: "done",
		})
	}
}

type acpWorker struct {
	key string
	cmd *exec.Cmd
	job *pty.JobObject

	stdin     io.WriteCloser
	writeMu   sync.Mutex
	turnMu    sync.Mutex // serializes turns on this worker
	nextReqID atomic.Int64

	pendingMu sync.Mutex
	pending   map[int64]chan jsonRPCEnvelope

	stateMu       sync.Mutex
	activeTurn    *acpTurnState
	acpSessionID  string
	sysPromptSent bool
	canResume     bool
	canLoad       bool
	busy          bool
	lastUsedAt    time.Time
	stderrBuf     strings.Builder

	dead      chan struct{}
	closeOnce sync.Once
}

func startACPWorker(spec adapter.CommandSpec, key string) (*acpWorker, error) {
	cmd := exec.Command(spec.Executable, spec.Args...)
	cmd.Dir = spec.Cwd
	cmd.Env = spec.Env
	configureCmdSysProcAttr(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}

	job, jobErr := pty.NewJobObject()
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		if jobErr == nil && job != nil {
			_ = job.Close()
		}
		return nil, err
	}
	if jobErr == nil && job != nil && cmd.Process != nil {
		_ = job.AssignPID(cmd.Process.Pid)
	}

	w := &acpWorker{
		key:        key,
		cmd:        cmd,
		job:        job,
		stdin:      stdin,
		pending:    make(map[int64]chan jsonRPCEnvelope),
		lastUsedAt: time.Now(),
		dead:       make(chan struct{}),
	}

	go w.readLoop(stdout)
	go w.stderrLoop(stderr)
	go func() {
		_ = cmd.Wait()
		w.markDead()
	}()

	return w, nil
}

func (w *acpWorker) markDead() {
	w.closeOnce.Do(func() {
		close(w.dead)
		w.pendingMu.Lock()
		for id, ch := range w.pending {
			close(ch)
			delete(w.pending, id)
		}
		w.pendingMu.Unlock()
	})
}

func (w *acpWorker) isAlive() bool {
	select {
	case <-w.dead:
		return false
	default:
		return true
	}
}

func (w *acpWorker) isBusy() bool {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	return w.busy
}

func (w *acpWorker) lastUsed() time.Time {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	return w.lastUsedAt
}

func (w *acpWorker) touch() {
	w.stateMu.Lock()
	w.lastUsedAt = time.Now()
	w.stateMu.Unlock()
}

func (w *acpWorker) stderrSummary() string {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	return strings.TrimSpace(w.stderrBuf.String())
}

func (w *acpWorker) Close() {
	w.writeMu.Lock()
	if w.stdin != nil {
		_ = w.stdin.Close()
	}
	w.writeMu.Unlock()
	if w.job != nil {
		_ = w.job.Close()
	}
	if w.cmd != nil && w.cmd.Process != nil {
		_ = w.cmd.Process.Kill()
	}
	w.markDead()
}

func (w *acpWorker) stderrLoop(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			chunk := string(buf[:n])
			w.stateMu.Lock()
			if w.stderrBuf.Len() < 4096 {
				w.stderrBuf.WriteString(chunk)
			}
			w.stateMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (w *acpWorker) readLoop(r io.Reader) {
	defer w.markDead()
	reader := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				w.handleLine(trimmed)
			}
		}
		if err != nil {
			return
		}
	}
}

func (w *acpWorker) handleLine(line string) {
	w.stateMu.Lock()
	ts := w.activeTurn
	w.stateMu.Unlock()
	if ts != nil && ts.cb.OnLogLine != nil {
		ts.cb.OnLogLine(line + "\n")
	}

	var env jsonRPCEnvelope
	if err := json.Unmarshal([]byte(line), &env); err != nil {
		return
	}

	// 1. Response to an outbound request (has ID, no Method).
	if len(env.ID) > 0 && env.Method == "" {
		var numID int64
		if err := json.Unmarshal(env.ID, &numID); err == nil {
			w.pendingMu.Lock()
			ch, ok := w.pending[numID]
			if ok {
				delete(w.pending, numID)
			}
			w.pendingMu.Unlock()
			if ok {
				select {
				case ch <- env:
				default:
				}
			}
		}
		return
	}

	// 2. Inbound request from agent (has both ID and Method), e.g. session/request_permission.
	if len(env.ID) > 0 && env.Method != "" {
		go w.handleAgentRequest(env, ts)
		return
	}

	// 3. Inbound notification (Method, no ID), e.g. session/update.
	if env.Method != "" && ts != nil {
		w.handleAgentNotification(env, ts)
	}
}

func (w *acpWorker) sendJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	if !w.isAlive() {
		return errors.New("acp worker closed")
	}
	_, err = w.stdin.Write(b)
	return err
}

func (w *acpWorker) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := w.nextReqID.Add(1)
	ch := make(chan jsonRPCEnvelope, 1)

	w.pendingMu.Lock()
	if !w.isAlive() {
		w.pendingMu.Unlock()
		return nil, errors.New("acp worker not alive")
	}
	w.pending[id] = ch
	w.pendingMu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	if err := w.sendJSON(req); err != nil {
		w.pendingMu.Lock()
		delete(w.pending, id)
		w.pendingMu.Unlock()
		return nil, err
	}

	select {
	case env, ok := <-ch:
		if !ok {
			return nil, io.EOF
		}
		if env.Error != nil {
			return nil, env.Error
		}
		return env.Result, nil
	case <-w.dead:
		return nil, io.EOF
	case <-ctx.Done():
		w.pendingMu.Lock()
		delete(w.pending, id)
		w.pendingMu.Unlock()
		return nil, ctx.Err()
	}
}

func (w *acpWorker) notify(method string, params any) error {
	return w.sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
}

func (w *acpWorker) reply(rawID json.RawMessage, result any, rpcErr *jsonRPCError) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID,
	}
	if rpcErr != nil {
		resp["error"] = rpcErr
	} else {
		resp["result"] = result
	}
	_ = w.sendJSON(resp)
}

func (w *acpWorker) initialize(ctx context.Context) error {
	raw, err := w.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    "forktail",
			"version": "0.9.0",
		},
	})
	if err != nil {
		return err
	}
	var parsed struct {
		AgentCapabilities struct {
			LoadSession         bool `json:"loadSession"`
			SessionCapabilities struct {
				Resume any `json:"resume"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	if err := json.Unmarshal(raw, &parsed); err == nil {
		w.stateMu.Lock()
		w.canLoad = parsed.AgentCapabilities.LoadSession
		w.canResume = parsed.AgentCapabilities.SessionCapabilities.Resume != nil
		w.stateMu.Unlock()
	}
	return nil
}

func (w *acpWorker) ensureSession(ctx context.Context, cwd, wantedCLISession string) (sessionID string, isNew bool, err error) {
	w.stateMu.Lock()
	curID := w.acpSessionID
	canResume := w.canResume
	canLoad := w.canLoad
	w.stateMu.Unlock()

	if curID != "" && (wantedCLISession == "" || wantedCLISession == curID) {
		return curID, false, nil
	}

	sCtx, cancel := context.WithTimeout(ctx, acpSessionNewTimeout)
	defer cancel()

	// Try resuming an existing session ID when supported by the ACP agent.
	if wantedCLISession != "" && (canResume || canLoad) {
		methods := []string{}
		if canResume {
			methods = append(methods, "session/resume")
		}
		if canLoad {
			methods = append(methods, "session/load")
		}
		for _, m := range methods {
			raw, rErr := w.call(sCtx, m, map[string]any{
				"sessionId":  wantedCLISession,
				"cwd":        cwd,
				"mcpServers": []any{},
			})
			if rErr == nil {
				sid := extractACPSessionID(raw)
				if sid == "" {
					sid = wantedCLISession
				}
				w.stateMu.Lock()
				w.acpSessionID = sid
				w.sysPromptSent = true
				w.stateMu.Unlock()
				return sid, false, nil
			}
		}
	}

	// Create a brand new ACP session.
	raw, err := w.call(sCtx, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	})
	if err != nil {
		return "", false, err
	}
	sid := extractACPSessionID(raw)
	if sid == "" {
		return "", false, errors.New("acp session/new returned empty sessionId")
	}
	w.stateMu.Lock()
	w.acpSessionID = sid
	w.sysPromptSent = false
	w.stateMu.Unlock()
	return sid, true, nil
}

func extractACPSessionID(raw json.RawMessage) string {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	return firstNonEmptyStr(m, "sessionId", "session_id", "id")
}

func (w *acpWorker) runPromptTurn(
	ctx context.Context,
	cwd string,
	wantedCLISession string,
	permMode string,
	sysPrompt string,
	userPrompt string,
	cb acpTurnCallbacks,
) acpTurnOutcome {
	w.turnMu.Lock()
	defer w.turnMu.Unlock()

	w.stateMu.Lock()
	w.busy = true
	w.lastUsedAt = time.Now()
	w.stateMu.Unlock()
	defer func() {
		w.stateMu.Lock()
		w.busy = false
		w.activeTurn = nil
		w.lastUsedAt = time.Now()
		w.stateMu.Unlock()
	}()

	acpSessID, isNew, err := w.ensureSession(ctx, cwd, wantedCLISession)
	if err != nil {
		if ctx.Err() != nil {
			return acpTurnOutcome{UsedACP: true, Err: ctx.Err()}
		}
		return acpTurnOutcome{Fallback: true, Err: err}
	}
	if cb.OnCLISessionID != nil {
		cb.OnCLISessionID(acpSessID)
	}

	// Attach system instructions on the first prompt of a freshly created ACP session.
	turnText := userPrompt
	w.stateMu.Lock()
	needSys := isNew || !w.sysPromptSent
	w.stateMu.Unlock()
	if needSys && strings.TrimSpace(sysPrompt) != "" {
		turnText = "[System Instructions]\n" + strings.TrimSpace(sysPrompt) + "\n\n[User Request]\n" + userPrompt
	}

	ts := &acpTurnState{
		permMode:  permMode,
		cb:        cb,
		toolSteps: make(map[string]Step),
	}
	w.stateMu.Lock()
	w.activeTurn = ts
	w.stateMu.Unlock()

	// Fire session/prompt on an independent goroutine so ctx cancel can issue graceful `session/cancel`.
	type callRes struct {
		raw json.RawMessage
		err error
	}
	resCh := make(chan callRes, 1)
	go func() {
		raw, callErr := w.call(context.Background(), "session/prompt", map[string]any{
			"sessionId": acpSessID,
			"prompt": []map[string]any{
				{"type": "text", "text": turnText},
			},
		})
		resCh <- callRes{raw: raw, err: callErr}
	}()

	var finalRes callRes
	select {
	case finalRes = <-resCh:
	case <-ctx.Done():
		// Gracefully cancel in-flight turn while keeping the warm ACP worker alive if it cooperates!
		_ = w.notify("session/cancel", map[string]any{"sessionId": acpSessID})
		select {
		case finalRes = <-resCh:
		case <-time.After(acpCancelGrace):
			w.Close()
			ts.finishActiveThought()
			return acpTurnOutcome{UsedACP: true, CLISession: acpSessID, Err: ctx.Err()}
		}
		ts.finishActiveThought()
		return acpTurnOutcome{UsedACP: true, CLISession: acpSessID, Err: ctx.Err()}
	}

	ts.finishActiveThought()

	if finalRes.err != nil {
		if !ts.hasEmitted() {
			return acpTurnOutcome{Fallback: true, Err: finalRes.err}
		}
		return acpTurnOutcome{UsedACP: true, CLISession: acpSessID, Err: finalRes.err}
	}

	w.stateMu.Lock()
	w.sysPromptSent = true
	w.stateMu.Unlock()

	// Parse optional usage metadata on the final session/prompt response.
	if len(finalRes.raw) > 0 && cb.OnUsage != nil {
		var obj map[string]any
		if json.Unmarshal(finalRes.raw, &obj) == nil {
			if u := extractAnyUsageFromEvent(obj); u != nil && (u.ContextFootprint() > 0 || u.ContextWindow > 0) {
				cb.OnUsage(*u, true)
			}
		}
	}

	return acpTurnOutcome{
		UsedACP:    true,
		CLISession: acpSessID,
	}
}

func (w *acpWorker) handleAgentNotification(env jsonRPCEnvelope, ts *acpTurnState) {
	if env.Method != "session/update" {
		return
	}
	var params map[string]any
	if err := json.Unmarshal(env.Params, &params); err != nil {
		return
	}
	upd, ok := params["update"].(map[string]any)
	if !ok || upd == nil {
		upd = params
	}
	kind := firstNonEmptyStr(upd, "sessionUpdate", "type", "kind")

	switch kind {
	case "agent_message_chunk":
		txt := extractACPChunkText(upd)
		if txt != "" {
			ts.finishActiveThought()
			ts.markEmitted()
			if ts.cb.OnTextDelta != nil {
				ts.cb.OnTextDelta(txt)
			}
		}

	case "agent_thought_chunk":
		txt := extractACPChunkText(upd)
		if txt != "" {
			ts.markEmitted()
			ts.mu.Lock()
			if ts.activeThoughtID == "" {
				ts.thoughtSeq++
				ts.activeThoughtID = fmt.Sprintf("acp-thought-%d", ts.thoughtSeq)
				ts.activeThoughtBuf.Reset()
			}
			ts.activeThoughtBuf.WriteString(txt)
			id := ts.activeThoughtID
			out := ts.activeThoughtBuf.String()
			ts.mu.Unlock()
			if ts.cb.OnStepUpsert != nil {
				ts.cb.OnStepUpsert(Step{
					ID:     id,
					Kind:   "thought",
					Name:   "Thinking",
					Output: truncateStr(out, 2000),
					Status: "running",
				})
			}
		}

	case "tool_call", "tool_call_update":
		ts.finishActiveThought()
		ts.markEmitted()
		step := parseACPToolCallStep(upd, ts)
		if step != nil && ts.cb.OnStepUpsert != nil {
			ts.cb.OnStepUpsert(*step)
		}

	case "plan":
		if entries, ok := upd["entries"].([]any); ok && ts.cb.OnTodosUpdate != nil {
			todos := make([]TodoItem, 0, len(entries))
			for idx, raw := range entries {
				m, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				content := firstNonEmptyStr(m, "content", "title", "text")
				if content == "" {
					continue
				}
				todos = append(todos, TodoItem{
					ID:      fmt.Sprintf("%d", idx+1),
					Content: content,
					Status:  normalizeTodoStatus(firstNonEmptyStr(m, "status")),
				})
			}
			if len(todos) > 0 {
				ts.cb.OnTodosUpdate(todos)
			}
		}

	default:
		if ts.cb.OnUsage != nil {
			if u := extractAnyUsageFromEvent(upd); u != nil && (u.ContextFootprint() > 0 || u.ContextWindow > 0) {
				ts.cb.OnUsage(*u, false)
			}
		}
	}
}

func (w *acpWorker) handleAgentRequest(env jsonRPCEnvelope, ts *acpTurnState) {
	switch env.Method {
	case "session/request_permission":
		var params struct {
			ToolCall struct {
				Kind  string `json:"kind"`
				Title string `json:"title"`
			} `json:"toolCall"`
			Options []struct {
				OptionID string `json:"optionId"`
				Name     string `json:"name"`
				Kind     string `json:"kind"`
			} `json:"options"`
		}
		_ = json.Unmarshal(env.Params, &params)

		permMode := "bypassPermissions"
		if ts != nil && ts.permMode != "" {
			permMode = ts.permMode
		}
		toolKind := strings.ToLower(strings.TrimSpace(params.ToolCall.Kind))
		allow := false
		switch permMode {
		case "bypassPermissions":
			allow = true
		case "acceptEdits":
			allow = toolKind == "read" || toolKind == "search" || toolKind == "edit" || toolKind == "think"
		case "plan":
			allow = toolKind == "read" || toolKind == "search" || toolKind == "think"
		default:
			allow = toolKind == "read" || toolKind == "search" || toolKind == "think"
		}

		chosenID := ""
		if allow {
			for _, opt := range params.Options {
				k := strings.ToLower(opt.Kind)
				if k == "allow_always" || k == "allow_once" || strings.HasPrefix(k, "allow") {
					chosenID = opt.OptionID
					if k == "allow_always" {
						break
					}
				}
			}
			if chosenID == "" && len(params.Options) > 0 {
				chosenID = params.Options[0].OptionID
			}
		} else {
			if ts != nil && ts.cb.OnPermissionDenied != nil {
				ts.cb.OnPermissionDenied()
			}
			for _, opt := range params.Options {
				k := strings.ToLower(opt.Kind)
				if strings.Contains(k, "reject") || strings.Contains(k, "deny") {
					chosenID = opt.OptionID
					break
				}
			}
		}

		if chosenID != "" {
			w.reply(env.ID, map[string]any{
				"outcome": map[string]any{
					"outcome":  "selected",
					"optionId": chosenID,
				},
			}, nil)
		} else {
			w.reply(env.ID, map[string]any{
				"outcome": map[string]any{
					"outcome": "cancelled",
				},
			}, nil)
		}

	default:
		w.reply(env.ID, nil, &jsonRPCError{Code: -32601, Message: "method not supported by Forktail client"})
	}
}

func extractACPChunkText(upd map[string]any) string {
	if content, ok := upd["content"].(map[string]any); ok {
		if t, ok := content["text"].(string); ok {
			return t
		}
	}
	if t, ok := upd["text"].(string); ok {
		return t
	}
	return ""
}

func parseACPToolCallStep(upd map[string]any, ts *acpTurnState) *Step {
	callID := firstNonEmptyStr(upd, "toolCallId", "id")
	if callID == "" {
		return nil
	}

	ts.mu.Lock()
	cur := ts.toolSteps[callID]
	ts.mu.Unlock()

	cur.ID = callID
	if cur.Kind == "" {
		cur.Kind = "tool"
	}
	if toolKind := strings.ToLower(firstNonEmptyStr(upd, "kind")); toolKind != "" {
		switch toolKind {
		case "execute":
			cur.Kind = "command"
			if cur.Name == "" {
				cur.Name = "Bash"
			}
		case "read":
			cur.Kind = "tool"
			if cur.Name == "" {
				cur.Name = "Read"
			}
		case "edit", "delete", "move":
			cur.Kind = "tool"
			if cur.Name == "" {
				cur.Name = "Edit"
			}
		case "search":
			cur.Kind = "tool"
			if cur.Name == "" {
				cur.Name = "Search"
			}
		case "think":
			cur.Kind = "thought"
			if cur.Name == "" {
				cur.Name = "Thinking"
			}
		}
	}
	if title := firstNonEmptyStr(upd, "title"); title != "" {
		if cur.Name == "" {
			cur.Name = title
		} else if cur.Input == "" {
			cur.Input = truncateStr(title, 800)
		}
	}
	if cur.Name == "" {
		cur.Name = "Tool"
	}

	if rawIn, ok := upd["rawInput"]; ok && rawIn != nil {
		if s := summarizeAny(rawIn, 900); s != "" && s != "{}" {
			cur.Input = s
		}
	} else if locs, ok := upd["locations"].([]any); ok && len(locs) > 0 && cur.Input == "" {
		var paths []string
		for _, loc := range locs {
			if lm, ok := loc.(map[string]any); ok {
				if p := firstNonEmptyStr(lm, "path"); p != "" {
					paths = append(paths, p)
				}
			}
		}
		if len(paths) > 0 {
			cur.Input = strings.Join(paths, ", ")
		}
	}

	if rawOut, ok := upd["rawOutput"]; ok && rawOut != nil {
		if s := summarizeAny(rawOut, 1800); s != "" && s != "{}" {
			cur.Output = s
		}
	} else if contentArr, ok := upd["content"].([]any); ok && len(contentArr) > 0 {
		var parts []string
		for _, item := range contentArr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if inner, ok := m["content"].(map[string]any); ok {
				if t, ok := inner["text"].(string); ok && t != "" {
					parts = append(parts, t)
				}
			} else if t, ok := m["text"].(string); ok && t != "" {
				parts = append(parts, t)
			} else if p := firstNonEmptyStr(m, "path"); p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) > 0 {
			cur.Output = truncateStr(strings.Join(parts, "\n"), 1800)
		}
	}

	switch strings.ToLower(firstNonEmptyStr(upd, "status")) {
	case "completed", "done", "succeeded":
		cur.Status = "done"
	case "failed", "error", "cancelled":
		cur.Status = "error"
	case "pending", "in_progress", "running":
		cur.Status = "running"
	default:
		if cur.Status == "" {
			cur.Status = "running"
		}
	}

	ts.mu.Lock()
	ts.toolSteps[callID] = cur
	ts.mu.Unlock()
	return &cur
}
