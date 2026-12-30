package realtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeAdapter struct {
	desc       AdapterDescriptor
	openFn     func(ctx context.Context, cfg SessionConfig) (Session, error)
	probeFn    func(ctx context.Context, cfg SessionConfig) (ProbeResult, error)
	validateFn func(cfg SessionConfig) error
}

func (f *fakeAdapter) Descriptor() AdapterDescriptor { return f.desc }
func (f *fakeAdapter) Validate(cfg SessionConfig) error {
	if f.validateFn != nil {
		return f.validateFn(cfg)
	}
	return nil
}
func (f *fakeAdapter) Probe(ctx context.Context, cfg SessionConfig) (ProbeResult, error) {
	if f.probeFn != nil {
		return f.probeFn(ctx, cfg)
	}
	return ProbeResult{OK: true, Engine: f.desc.ID}, nil
}
func (f *fakeAdapter) Open(ctx context.Context, cfg SessionConfig) (Session, error) {
	return f.openFn(ctx, cfg)
}

type fakeSession struct {
	events      chan Event
	sentMu      sync.Mutex
	sent        []InputChunk
	toolResults []ToolOutput
	interrupted int
	closed      bool
	sendDelay   time.Duration
	sendErr     error
	blockSend   chan struct{}
}

func newFakeSession() *fakeSession {
	return &fakeSession{events: make(chan Event, 32)}
}

func (s *fakeSession) Send(ctx context.Context, chunk InputChunk) error {
	if s.blockSend != nil {
		select {
		case <-s.blockSend:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if s.sendDelay > 0 {
		time.Sleep(s.sendDelay)
	}
	if s.sendErr != nil {
		return s.sendErr
	}
	s.sentMu.Lock()
	s.sent = append(s.sent, chunk)
	s.sentMu.Unlock()
	return nil
}

func (s *fakeSession) SendToolResult(_ context.Context, res ToolOutput) error {
	s.sentMu.Lock()
	s.toolResults = append(s.toolResults, res)
	s.sentMu.Unlock()
	return nil
}

func (s *fakeSession) Interrupt(_ context.Context) error {
	s.sentMu.Lock()
	s.interrupted++
	s.sentMu.Unlock()
	return nil
}

func (s *fakeSession) Events() <-chan Event { return s.events }

func (s *fakeSession) Close(_ context.Context) error {
	s.sentMu.Lock()
	already := s.closed
	s.closed = true
	s.sentMu.Unlock()
	if !already {
		close(s.events)
	}
	return nil
}

func TestValidateEndpointURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		raw        string
		requireTLS bool
		wantErr    bool
	}{
		{"lan ws allowed", "ws://192.168.1.10:19095/backend", true, false},
		{"loopback ws allowed", "ws://127.0.0.1:19095/backend", true, false},
		{"public wss allowed", "wss://api.openai.com/v1/realtime", true, false},
		{"public ws rejected when tls required", "ws://api.openai.com/v1/realtime", true, true},
		{"public ws allowed when tls not required", "ws://example.com/backend", false, false},
		{"http scheme rejected", "http://127.0.0.1:19095/backend", false, true},
		{"userinfo rejected", "wss://user:pass@api.openai.com/v1/realtime", true, true},
		{"control char rejected", "ws://127.0.0.1:19095/backend\r\n", false, true},
		{"empty rejected", "", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ValidateEndpointURL(tc.raw, tc.requireTLS)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestManagerSingleSessionQueueTranscriptAndToolDispatch(t *testing.T) {
	t.Parallel()

	upstream := newFakeSession()
	upstream.blockSend = make(chan struct{})

	var transcriptMu sync.Mutex
	var transcripts []struct{ chat, role, text string }

	reg := NewRegistry(&fakeAdapter{
		desc: AdapterDescriptor{
			ID:                   AdapterLlamaCPPOmni,
			DisplayName:          "fake",
			DefaultInputRate:     16000,
			DefaultOutputRate:    24000,
			DefaultChunkMs:       1000,
			DefaultInputEncoding: EncodingF32LE,
			DefaultOutEncoding:   EncodingF32LE,
		},
		openFn: func(_ context.Context, _ SessionConfig) (Session, error) {
			return upstream, nil
		},
	})

	toolDone := make(chan struct{}, 1)
	mgr := NewManager(
		reg,
		WithTranscriptHook(func(chatSessionID, role, text string) {
			transcriptMu.Lock()
			transcripts = append(transcripts, struct{ chat, role, text string }{chatSessionID, role, text})
			transcriptMu.Unlock()
		}),
		WithToolExecutor(func(_ context.Context, _, _ string, call Event) ToolOutput {
			defer func() { toolDone <- struct{}{} }()
			return ToolOutput{CallID: call.CallID, Name: call.ToolName, Output: `{"ok":true}`}
		}),
	)

	sess, err := mgr.Start(t.Context(), "chat-1", "prof-1", SessionConfig{
		Adapter:  AdapterLlamaCPPOmni,
		Endpoint: "ws://127.0.0.1:19095/backend",
		FCDuplex: true,
	}, true)
	require.NoError(t, err)

	// Second concurrent session must be rejected.
	_, err = mgr.Start(t.Context(), "chat-2", "prof-1", SessionConfig{
		Adapter:  AdapterLlamaCPPOmni,
		Endpoint: "ws://127.0.0.1:19095/backend",
	}, true)
	require.ErrorIs(t, err, ErrSessionAlreadyActive)

	// Wait until ready event is emitted.
	waitEvent := func(wantType, wantState string) Event {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev, ok := <-sess.Events():
				require.True(t, ok, "events channel closed early")
				if ev.Type == wantType && (wantState == "" || ev.State == wantState) {
					return ev
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s (%s)", wantType, wantState)
			}
		}
	}
	waitEvent(EventSessionState, StateReady)

	// Enqueue 5 chunks while write loop is blocked on first -> bounded drop-oldest (cap 3).
	for i := range 5 {
		require.NoError(t, sess.Enqueue(InputChunk{InputID: string(rune('a' + i)), AudioB64: "AAAA"}, 3))
	}
	close(upstream.blockSend)

	require.Eventually(t, func() bool {
		sent, dropped := sess.Stats()
		return sent+dropped == 5 && dropped >= 1
	}, 2*time.Second, 10*time.Millisecond)

	// Push text delta + tool call from upstream.
	upstream.events <- Event{Type: EventTextDelta, Role: "assistant", Kind: "spoken", Text: "Hello "}
	upstream.events <- Event{Type: EventTextDelta, Role: "assistant", Kind: "spoken", Text: "world!"}
	upstream.events <- Event{Type: EventToolCall, CallID: "c1", ToolName: "get_time", ToolArgs: "{}"}
	<-toolDone

	require.Eventually(t, func() bool {
		upstream.sentMu.Lock()
		defer upstream.sentMu.Unlock()
		return len(upstream.toolResults) == 1 && upstream.toolResults[0].CallID == "c1"
	}, 2*time.Second, 10*time.Millisecond)

	require.NoError(t, mgr.Close(t.Context(), sess.Info().SessionID))
	require.Nil(t, mgr.Active())

	transcriptMu.Lock()
	defer transcriptMu.Unlock()
	require.Len(t, transcripts, 1)
	require.Equal(t, "chat-1", transcripts[0].chat)
	require.Equal(t, "assistant", transcripts[0].role)
	require.Equal(t, "Hello world!", transcripts[0].text)
}

func TestManagerFatalSendErrorClosesSession(t *testing.T) {
	t.Parallel()

	upstream := newFakeSession()
	upstream.sendErr = errors.New("write tcp: i/o timeout")

	reg := NewRegistry(&fakeAdapter{
		desc: AdapterDescriptor{
			ID:                   AdapterLlamaCPPOmni,
			DisplayName:          "fake",
			DefaultInputRate:     16000,
			DefaultOutputRate:    24000,
			DefaultChunkMs:       1000,
			DefaultInputEncoding: EncodingF32LE,
			DefaultOutEncoding:   EncodingF32LE,
		},
		openFn: func(_ context.Context, _ SessionConfig) (Session, error) {
			return upstream, nil
		},
	})

	mgr := NewManager(reg)
	sess, err := mgr.Start(t.Context(), "chat-err", "prof-1", SessionConfig{
		Adapter:  AdapterLlamaCPPOmni,
		Endpoint: "ws://127.0.0.1:19095/backend",
	}, false)
	require.NoError(t, err)

	// Wait until ready.
	for ev := range sess.Events() {
		if ev.Type == EventSessionState && ev.State == StateReady {
			break
		}
	}

	require.NoError(t, sess.Enqueue(InputChunk{InputID: "mic-0", AudioB64: "AAAA"}, 3))

	var gotErr bool
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev, ok := <-sess.Events():
			if !ok {
				goto closed
			}
			if ev.Type == EventError && ev.Reason == "write tcp: i/o timeout" {
				gotErr = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for session to close after fatal send error")
		}
	}
closed:
	require.True(t, gotErr, "expected EventError on fatal upstream write failure")
	require.Eventually(t, func() bool {
		return mgr.Active() == nil
	}, 2*time.Second, 10*time.Millisecond, "active session slot must be released after fatal send error")
}
