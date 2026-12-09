package pty

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// Event represents a PTY stream event pushed to WebSocket subscribers.
type Event struct {
	Type     string // "output" | "exit"
	Data     []byte
	ExitCode int
}

// StatusCallback is invoked when a session's inferred status changes.
type StatusCallback func(sessionID, status string, pid *int, exitCode *int)

// StartOptions configures a new ConPTY session.
type StartOptions struct {
	SessionID  string
	Executable string
	Args       []string
	Cwd        string
	Env        []string
	LogPath    string
	Cols       int
	Rows       int
}

type subscriber struct {
	id uint64
	ch chan Event
}

// Session represents one active ConPTY session in memory.
type Session struct {
	ID      string
	PID     int
	LogPath string

	conpty  *ConPTY
	ring    *RingBuffer
	logFile *os.File

	mu          sync.Mutex
	subs        map[uint64]chan Event
	status      string
	lastOutAt   time.Time
	exited      bool
	exitCode    int
	doneCh      chan struct{}
	onStatus    StatusCallback
	stopMonCh   chan struct{}
	stopMonOnce sync.Once
}

// Manager manages all active ConPTY sessions.
type Manager struct {
	mu       sync.RWMutex
	sessions map[string]*Session
	onStatus StatusCallback
	nextSub  atomic.Uint64
}

// NewManager creates a new PTY session manager.
func NewManager(onStatus StatusCallback) *Manager {
	return &Manager{
		sessions: make(map[string]*Session),
		onStatus: onStatus,
	}
}

// Start spawns a new ConPTY session, begins streaming output into a 256KB ring buffer
// and append-only log file, and starts lightweight status inference.
func (m *Manager) Start(opts StartOptions) (*Session, error) {
	if opts.Cols <= 0 {
		opts.Cols = 120
	}
	if opts.Rows <= 0 {
		opts.Rows = 32
	}

	if opts.LogPath != "" {
		if err := os.MkdirAll(filepath.Dir(opts.LogPath), 0o755); err != nil {
			return nil, fmt.Errorf("create log dir: %w", err)
		}
	}

	var logFile *os.File
	if opts.LogPath != "" {
		f, err := os.OpenFile(opts.LogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, fmt.Errorf("open session log %s: %w", opts.LogPath, err)
		}
		logFile = f
	}

	cp, err := StartConPTY(opts.Executable, opts.Args, opts.Cwd, opts.Env, opts.Cols, opts.Rows)
	if err != nil {
		if logFile != nil {
			_ = logFile.Close()
		}
		return nil, err
	}

	s := &Session{
		ID:        opts.SessionID,
		PID:       cp.PID(),
		LogPath:   opts.LogPath,
		conpty:    cp,
		ring:      NewRingBuffer(DefaultRingBufferSize),
		logFile:   logFile,
		subs:      make(map[uint64]chan Event),
		status:    "running",
		lastOutAt: time.Now(),
		doneCh:    make(chan struct{}),
		onStatus:  m.onStatus,
		stopMonCh: make(chan struct{}),
	}

	m.mu.Lock()
	if prev, exists := m.sessions[opts.SessionID]; exists {
		m.mu.Unlock()
		_ = prev.Stop()
		m.mu.Lock()
	}
	m.sessions[opts.SessionID] = s
	m.mu.Unlock()

	pid := s.PID
	if m.onStatus != nil {
		m.onStatus(s.ID, "running", &pid, nil)
	}

	go s.readLoop()
	go s.monitorStatus()
	go s.waitLoop(m)

	return s, nil
}

func (s *Session) readLoop() {
	buf := make([]byte, 4096)
	for {
		n, err := s.conpty.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])

			_, _ = s.ring.Write(chunk)
			if s.logFile != nil {
				_, _ = s.logFile.Write(chunk)
			}

			var notifyRunning bool
			s.mu.Lock()
			s.lastOutAt = time.Now()
			if !s.exited && s.status != "running" {
				s.status = "running"
				notifyRunning = true
			}
			for _, ch := range s.subs {
				select {
				case ch <- Event{Type: "output", Data: chunk}:
				default:
					// Drop oldest frame if consumer stalled to keep PTY non-blocking.
					select {
					case <-ch:
					default:
					}
					select {
					case ch <- Event{Type: "output", Data: chunk}:
					default:
					}
				}
			}
			s.mu.Unlock()

			if notifyRunning && s.onStatus != nil {
				pid := s.PID
				s.onStatus(s.ID, "running", &pid, nil)
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) monitorStatus() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopMonCh:
			return
		case <-s.doneCh:
			return
		case <-ticker.C:
			s.mu.Lock()
			if s.exited {
				s.mu.Unlock()
				return
			}
			quietFor := time.Since(s.lastOutAt)
			curStatus := s.status
			s.mu.Unlock()

			if quietFor >= 4*time.Second {
				next := InferQuietStatus(s.ring.Tail(2048))
				if next != curStatus {
					s.mu.Lock()
					if !s.exited {
						s.status = next
					}
					s.mu.Unlock()
					if s.onStatus != nil {
						pid := s.PID
						s.onStatus(s.ID, next, &pid, nil)
					}
				}
			}
		}
	}
}

func (s *Session) waitLoop(m *Manager) {
	exitCode, err := s.conpty.Wait()
	if err != nil && exitCode == 0 {
		exitCode = -1
	}

	s.stopMonOnce.Do(func() { close(s.stopMonCh) })
	_ = s.conpty.Close()

	// Brief yield so readLoop finishes draining final bytes if any.
	time.Sleep(40 * time.Millisecond)

	s.mu.Lock()
	s.exited = true
	s.exitCode = exitCode
	s.status = "exited"
	for _, ch := range s.subs {
		select {
		case ch <- Event{Type: "exit", ExitCode: exitCode}:
		default:
		}
		close(ch)
	}
	s.subs = make(map[uint64]chan Event)
	if s.logFile != nil {
		_ = s.logFile.Close()
		s.logFile = nil
	}
	s.mu.Unlock()

	close(s.doneCh)

	if s.onStatus != nil {
		code := exitCode
		s.onStatus(s.ID, "exited", nil, &code)
	}

	// Keep exited session briefly or remove from active map so reconnect can read log fallback.
	m.mu.Lock()
	if cur, ok := m.sessions[s.ID]; ok && cur == s {
		delete(m.sessions, s.ID)
	}
	m.mu.Unlock()
}

// Stop immediately terminates this session's Job Object and ConPTY.
func (s *Session) Stop() error {
	s.stopMonOnce.Do(func() { close(s.stopMonCh) })
	err := s.conpty.Close()
	select {
	case <-s.doneCh:
	case <-time.After(2 * time.Second):
	}
	return err
}

// Done returns a channel that closes when the session process exits.
func (s *Session) Done() <-chan struct{} {
	return s.doneCh
}

// Snapshot returns the current ring buffer contents.
func (s *Session) Snapshot() []byte {
	return s.ring.Bytes()
}

// Get returns an active PTY session by ID.
func (m *Manager) Get(sessionID string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[sessionID]
	return s, ok
}

// Subscribe returns a replay snapshot and a live event channel for a running session.
func (m *Manager) Subscribe(sessionID string) (replay []byte, ch <-chan Event, cancel func(), ok bool) {
	m.mu.RLock()
	s, exists := m.sessions[sessionID]
	m.mu.RUnlock()
	if !exists {
		return nil, nil, nil, false
	}

	subID := m.nextSub.Add(1)
	evCh := make(chan Event, 128)

	s.mu.Lock()
	replay = s.ring.Bytes()
	if s.exited {
		code := s.exitCode
		s.mu.Unlock()
		evCh <- Event{Type: "exit", ExitCode: code}
		close(evCh)
		return replay, evCh, func() {}, true
	}
	s.subs[subID] = evCh
	s.mu.Unlock()

	cancel = func() {
		s.mu.Lock()
		if c, found := s.subs[subID]; found {
			delete(s.subs, subID)
			close(c)
		}
		s.mu.Unlock()
	}
	return replay, evCh, cancel, true
}

// Write sends terminal input to an active session.
func (m *Manager) Write(sessionID string, data []byte) error {
	s, ok := m.Get(sessionID)
	if !ok {
		return fmt.Errorf("session %s is not running", sessionID)
	}
	_, err := s.conpty.Write(data)
	return err
}

// Resize resizes an active session's ConPTY.
func (m *Manager) Resize(sessionID string, cols, rows int) error {
	s, ok := m.Get(sessionID)
	if !ok {
		return nil
	}
	return s.conpty.Resize(cols, rows)
}

// Stop terminates an active PTY session if present.
func (m *Manager) Stop(sessionID string) error {
	m.mu.RLock()
	s, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	return s.Stop()
}

// CloseAll stops every active PTY session cleanly.
func (m *Manager) CloseAll() {
	m.mu.RLock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.RUnlock()

	var wg sync.WaitGroup
	for _, s := range list {
		wg.Add(1)
		go func(sess *Session) {
			defer wg.Done()
			_ = sess.Stop()
		}(s)
	}
	wg.Wait()
}

// ReadLogFallback reads up to the last 256 KB from a persisted session log file.
func ReadLogFallback(logPath string) ([]byte, error) {
	if logPath == "" {
		return nil, nil
	}
	f, err := os.Open(logPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size > DefaultRingBufferSize {
		if _, err := f.Seek(size-DefaultRingBufferSize, io.SeekStart); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(f)
}
