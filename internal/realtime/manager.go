package realtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

const (
	defaultInputQueueSize = 3
	defaultEventQueueSize = 256
	defaultCloseTimeout   = 5 * time.Second
)

// ToolExecutor executes a model-initiated tool call within Manifold's policy
// and returns the output to send back to the upstream realtime model.
type ToolExecutor func(ctx context.Context, sessionID, chatSessionID string, call Event) ToolOutput

// TranscriptHook receives final spoken/transcribed text when a turn or session
// completes so the host can persist conversation history.
type TranscriptHook func(chatSessionID, role, text string)

// ManagedSessionInfo is returned to callers when a native realtime session starts.
type ManagedSessionInfo struct {
	SessionID         string       `json:"sessionId"`
	ChatSessionID     string       `json:"chatSessionId,omitempty"`
	ProfileID         string       `json:"profileId,omitempty"`
	Adapter           string       `json:"adapter"`
	Capabilities      Capabilities `json:"capabilities"`
	InputAudioFormat  AudioFormat  `json:"inputAudioFormat"`
	OutputAudioFormat AudioFormat  `json:"outputAudioFormat"`
}

// ManagedSession owns one active upstream Session, its bounded drop-oldest input
// queue, event fan-out channel, and graceful shutdown lifecycle.
type ManagedSession struct {
	info      ManagedSessionInfo
	cfg       SessionConfig
	upstream  Session
	ctx       context.Context
	cancel    context.CancelFunc
	closed    atomic.Bool
	closeOnce sync.Once
	wg        sync.WaitGroup

	// Bounded drop-oldest input queue.
	inMu     sync.Mutex
	inQueue  []InputChunk
	inSignal chan struct{}
	inClosed bool
	dropped  atomic.Uint64
	sent     atomic.Uint64

	// Single-subscriber event stream to the SSE handler.
	events chan Event
	seq    atomic.Uint64

	// Optional callbacks supplied by Manager.
	execTool   ToolExecutor
	onText     TranscriptHook
	onShutdown func(sessionID string)

	// Assistant text accumulation for transcript persistence.
	textMu        sync.Mutex
	assistantText string
	userText      string
}

// Manager enforces a single active native realtime session per Manifold instance.
type Manager struct {
	registry   *Registry
	execTool   ToolExecutor
	onText     TranscriptHook
	queueLimit int

	mu     sync.Mutex
	active *ManagedSession
}

// ManagerOption customizes Manager behavior.
type ManagerOption func(*Manager)

// WithToolExecutor wires Manifold tool execution into realtime sessions.
func WithToolExecutor(fn ToolExecutor) ManagerOption {
	return func(m *Manager) { m.execTool = fn }
}

// WithTranscriptHook persists spoken/transcribed turns when committed.
func WithTranscriptHook(fn TranscriptHook) ManagerOption {
	return func(m *Manager) { m.onText = fn }
}

// NewManager creates a single-session realtime Manager backed by registry.
func NewManager(registry *Registry, opts ...ManagerOption) *Manager {
	m := &Manager{
		registry:   registry,
		queueLimit: defaultInputQueueSize,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	return m
}

// Registry exposes the underlying adapter registry.
func (m *Manager) Registry() *Registry {
	return m.registry
}

// Probe delegates connectivity validation to the matching registered adapter.
func (m *Manager) Probe(ctx context.Context, cfg SessionConfig) (ProbeResult, error) {
	a, ok := m.registry.Get(cfg.Adapter)
	if !ok {
		return ProbeResult{OK: false, Error: fmt.Sprintf("%v: %s", ErrUnknownAdapter, cfg.Adapter)}, ErrUnknownAdapter
	}
	return a.Probe(ctx, cfg)
}

// Start opens a new native realtime session. If another session is already
// active, ErrSessionAlreadyActive is returned so only one GPU/duplex session
// runs at a time.
func (m *Manager) Start(ctx context.Context, chatSessionID, profileID string, cfg SessionConfig, persistTranscript bool) (*ManagedSession, error) {
	a, ok := m.registry.Get(cfg.Adapter)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownAdapter, cfg.Adapter)
	}
	if err := a.Validate(cfg); err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.active != nil && !m.active.closed.Load() {
		m.mu.Unlock()
		return nil, ErrSessionAlreadyActive
	}
	desc := a.Descriptor()
	inRate := cfg.InputSampleRate
	if inRate <= 0 {
		inRate = desc.DefaultInputRate
	}
	outRate := cfg.OutputSampleRate
	if outRate <= 0 {
		outRate = desc.DefaultOutputRate
	}
	chunkMs := cfg.ChunkMs
	if chunkMs <= 0 {
		chunkMs = desc.DefaultChunkMs
	}
	sessionID := "rt-" + uuid.NewString()
	sessCtx, cancel := context.WithCancel(context.Background())

	var hook TranscriptHook
	if persistTranscript {
		hook = m.onText
	}
	ms := &ManagedSession{
		info: ManagedSessionInfo{
			SessionID:     sessionID,
			ChatSessionID: chatSessionID,
			ProfileID:     profileID,
			Adapter:       desc.ID,
			Capabilities:  desc.Capabilities,
			InputAudioFormat: AudioFormat{
				Encoding:   desc.DefaultInputEncoding,
				SampleRate: inRate,
				Channels:   1,
				ChunkMs:    chunkMs,
			},
			OutputAudioFormat: AudioFormat{
				Encoding:   desc.DefaultOutEncoding,
				SampleRate: outRate,
				Channels:   1,
			},
		},
		cfg:        cfg,
		ctx:        sessCtx,
		cancel:     cancel,
		inSignal:   make(chan struct{}, 1),
		events:     make(chan Event, defaultEventQueueSize),
		execTool:   m.execTool,
		onText:     hook,
		onShutdown: m.clearActive,
	}
	m.active = ms
	m.mu.Unlock()

	// Open upstream asynchronously if caller wants immediate SSE progress, or
	// dial synchronously? Opening inside a goroutine immediately emits
	// connecting -> loading_model -> ready over SSE so 120s cold loads never
	// hit HTTP POST request timeouts.
	ms.emit(Event{Type: EventSessionState, State: StateConnecting})
	ms.wg.Add(1)
	go ms.run(a, m.queueLimit)

	// If caller context is already cancelled, tear down immediately.
	if err := ctx.Err(); err != nil {
		_ = ms.Close(context.Background())
		return nil, err
	}
	return ms, nil
}

// Get returns the active session if its ID matches sessionID.
func (m *Manager) Get(sessionID string) (*ManagedSession, error) {
	m.mu.Lock()
	active := m.active
	m.mu.Unlock()
	if active == nil || active.info.SessionID != sessionID {
		return nil, ErrSessionNotFound
	}
	return active, nil
}

// Active returns the currently active session, if any.
func (m *Manager) Active() *ManagedSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil && m.active.closed.Load() {
		return nil
	}
	return m.active
}

// Close closes the session matching sessionID.
func (m *Manager) Close(ctx context.Context, sessionID string) error {
	ms, err := m.Get(sessionID)
	if err != nil {
		return err
	}
	return ms.Close(ctx)
}

// CloseAll terminates any active session (called on app shutdown).
func (m *Manager) CloseAll(ctx context.Context) error {
	m.mu.Lock()
	active := m.active
	m.mu.Unlock()
	if active == nil {
		return nil
	}
	return active.Close(ctx)
}

func (m *Manager) clearActive(sessionID string) {
	m.mu.Lock()
	if m.active != nil && m.active.info.SessionID == sessionID {
		m.active = nil
	}
	m.mu.Unlock()
}

// Info returns immutable session metadata.
func (s *ManagedSession) Info() ManagedSessionInfo {
	return s.info
}

// Events returns the normalized SSE event channel.
func (s *ManagedSession) Events() <-chan Event {
	return s.events
}

// Stats returns chunks sent and chunks dropped due to backpressure.
func (s *ManagedSession) Stats() (sent, dropped uint64) {
	return s.sent.Load(), s.dropped.Load()
}

// Enqueue pushes an input chunk into the bounded drop-oldest queue.
func (s *ManagedSession) Enqueue(chunk InputChunk, maxQueue int) error {
	if s.closed.Load() {
		return ErrSessionClosed
	}
	if maxQueue <= 0 {
		maxQueue = defaultInputQueueSize
	}
	s.inMu.Lock()
	if s.inClosed {
		s.inMu.Unlock()
		return ErrSessionClosed
	}
	for len(s.inQueue) >= maxQueue {
		s.inQueue = s.inQueue[1:]
		s.dropped.Add(1)
	}
	s.inQueue = append(s.inQueue, chunk)
	s.inMu.Unlock()

	select {
	case s.inSignal <- struct{}{}:
	default:
	}
	return nil
}

// Interrupt forwards a barge-in cancellation signal to the upstream session.
func (s *ManagedSession) Interrupt(ctx context.Context) error {
	if s.closed.Load() {
		return ErrSessionClosed
	}
	s.inMu.Lock()
	up := s.upstream
	s.inMu.Unlock()
	if up == nil {
		return nil
	}
	err := up.Interrupt(ctx)
	s.flushAssistantText()
	s.emit(Event{Type: EventTurnState, State: TurnInterrupted})
	return err
}

// Close shuts down the session cleanly and waits for its workers to finish.
func (s *ManagedSession) Close(ctx context.Context) error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		s.inMu.Lock()
		s.inClosed = true
		s.inQueue = nil
		up := s.upstream
		s.inMu.Unlock()

		s.cancel()
		if up != nil {
			closeCtx := ctx
			if closeCtx == nil || closeCtx.Err() != nil {
				var cancel context.CancelFunc
				closeCtx, cancel = context.WithTimeout(context.Background(), defaultCloseTimeout)
				defer cancel()
			}
			_ = up.Close(closeCtx)
		}
	})
	s.wg.Wait()
	return nil
}

func (s *ManagedSession) run(adapter Adapter, maxQueue int) {
	defer func() {
		s.flushUserText()
		s.flushAssistantText()
		s.closed.Store(true)
		s.inMu.Lock()
		s.inClosed = true
		s.inQueue = nil
		s.inMu.Unlock()
		if s.onShutdown != nil {
			s.onShutdown(s.info.SessionID)
		}
		close(s.events)
		s.wg.Done()
	}()

	s.emit(Event{Type: EventSessionState, State: StateLoadingModel})
	upstream, err := adapter.Open(s.ctx, s.cfg)
	if err != nil {
		if !errors.Is(err, context.Canceled) && !s.closed.Load() {
			s.emit(Event{Type: EventError, Reason: err.Error()})
			s.emit(Event{Type: EventSessionClosed, Reason: err.Error()})
		} else {
			s.emit(Event{Type: EventSessionClosed, Reason: "Session closed"})
		}
		return
	}

	s.inMu.Lock()
	if s.inClosed {
		s.inMu.Unlock()
		closeCtx, cancel := context.WithTimeout(context.Background(), defaultCloseTimeout)
		_ = upstream.Close(closeCtx)
		cancel()
		s.emit(Event{Type: EventSessionClosed, Reason: "Session closed"})
		return
	}
	s.upstream = upstream
	s.inMu.Unlock()

	s.emit(Event{Type: EventSessionState, State: StateReady})

	var ioWG sync.WaitGroup
	ioWG.Add(1)
	go func() {
		defer ioWG.Done()
		s.writeLoop(upstream, maxQueue)
	}()

	closedEmitted := false
	for ev := range upstream.Events() {
		s.handleUpstreamEvent(upstream, ev)
		if ev.Type == EventSessionClosed {
			closedEmitted = true
		}
	}

	s.cancel()
	ioWG.Wait()

	closeCtx, cancel := context.WithTimeout(context.Background(), defaultCloseTimeout)
	_ = upstream.Close(closeCtx)
	cancel()

	if !closedEmitted {
		s.emit(Event{Type: EventSessionClosed, Reason: "Session ended"})
	}
}

func (s *ManagedSession) writeLoop(upstream Session, _ int) {
	for {
		chunk, ok := s.popInput()
		if !ok {
			select {
			case <-s.ctx.Done():
				return
			case <-s.inSignal:
				continue
			}
		}
		if err := upstream.Send(s.ctx, chunk); err != nil {
			if s.ctx.Err() != nil || s.closed.Load() {
				return
			}
			s.emit(Event{Type: EventError, Reason: err.Error()})
			s.cancel()
			go func() {
				closeCtx, cancel := context.WithTimeout(context.Background(), defaultCloseTimeout)
				defer cancel()
				_ = upstream.Close(closeCtx)
			}()
			return
		}
		s.sent.Add(1)
	}
}

func (s *ManagedSession) popInput() (InputChunk, bool) {
	s.inMu.Lock()
	defer s.inMu.Unlock()
	if len(s.inQueue) == 0 {
		return InputChunk{}, false
	}
	chunk := s.inQueue[0]
	s.inQueue = s.inQueue[1:]
	return chunk, true
}

func (s *ManagedSession) handleUpstreamEvent(upstream Session, ev Event) {
	switch ev.Type {
	case EventTextDelta:
		if ev.Role == "user" {
			s.textMu.Lock()
			s.userText += ev.Text
			s.textMu.Unlock()
		} else if ev.Kind == "" || ev.Kind == "spoken" {
			s.flushUserText()
			s.textMu.Lock()
			s.assistantText += ev.Text
			s.textMu.Unlock()
		}
		s.emit(ev)
	case EventTurnState:
		if ev.State == TurnListening || ev.State == TurnInterrupted {
			s.flushUserText()
			s.flushAssistantText()
		}
		s.emit(ev)
	case EventToolCall:
		s.emit(ev)
		if s.execTool != nil && s.cfg.FCDuplex {
			go s.dispatchToolCall(upstream, ev)
		}
	default:
		s.emit(ev)
	}
}

func (s *ManagedSession) dispatchToolCall(upstream Session, call Event) {
	res := s.execTool(s.ctx, s.info.SessionID, s.info.ChatSessionID, call)
	s.emit(Event{
		Type:       EventToolResult,
		CallID:     res.CallID,
		ToolName:   res.Name,
		ToolOutput: res.Output,
		IsError:    res.IsError,
	})
	if err := upstream.SendToolResult(s.ctx, res); err != nil && s.ctx.Err() == nil {
		s.emit(Event{Type: EventError, Reason: fmt.Sprintf("send tool result: %v", err)})
	}
}

func (s *ManagedSession) flushAssistantText() {
	s.textMu.Lock()
	text := s.assistantText
	s.assistantText = ""
	s.textMu.Unlock()
	if s.onText != nil && text != "" && s.info.ChatSessionID != "" {
		s.onText(s.info.ChatSessionID, "assistant", text)
	}
}

func (s *ManagedSession) flushUserText() {
	s.textMu.Lock()
	text := s.userText
	s.userText = ""
	s.textMu.Unlock()
	if s.onText != nil && text != "" && s.info.ChatSessionID != "" {
		s.onText(s.info.ChatSessionID, "user", text)
	}
}

func (s *ManagedSession) emit(ev Event) {
	ev.Seq = s.seq.Add(1)
	select {
	case s.events <- ev:
	default:
		// If the SSE consumer is stalled, drop oldest audio delta before
		// losing control events.
		if ev.Type == EventAudioDelta {
			return
		}
		select {
		case <-s.events:
		default:
		}
		select {
		case s.events <- ev:
		default:
		}
	}
}
