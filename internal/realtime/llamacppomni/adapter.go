package llamacppomni

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"manifold/internal/realtime"
)

const (
	defaultEndpoint     = "ws://127.0.0.1:19095/backend"
	defaultInputRate    = 16000
	defaultOutputRate   = 24000
	defaultChunkMs      = 1000
	defaultInitTimeout  = 120 * time.Second
	defaultDialTimeout  = 8 * time.Second
	defaultCloseTimeout = 3 * time.Second
	defaultProbeTimeout = 5 * time.Second
	maxReadMessageBytes = 16 << 20 // 16 MiB audio/video frame cap
)

// Adapter implements realtime.Adapter for llama.cpp-omni (comni) /backend WebSockets.
type Adapter struct {
	httpClient *http.Client
	dialer     *websocket.Dialer
}

// New creates a llama.cpp-omni realtime adapter.
func New(httpClient *http.Client) *Adapter {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultProbeTimeout}
	}
	return &Adapter{
		httpClient: httpClient,
		dialer: &websocket.Dialer{
			HandshakeTimeout: defaultDialTimeout,
		},
	}
}

// Descriptor describes llama.cpp-omni capabilities and UI defaults.
func (a *Adapter) Descriptor() realtime.AdapterDescriptor {
	return realtime.AdapterDescriptor{
		ID:                   realtime.AdapterLlamaCPPOmni,
		DisplayName:          "llama.cpp-omni (MiniCPM-o / comni)",
		Description:          "Local or LAN full-duplex multimodal WebSocket server exposing /backend.",
		DefaultEndpoint:      defaultEndpoint,
		DefaultSystemPrompt:  realtime.DefaultSystemPrompt,
		DefaultInputRate:     defaultInputRate,
		DefaultOutputRate:    defaultOutputRate,
		DefaultChunkMs:       defaultChunkMs,
		DefaultInitTimeoutS:  int(defaultInitTimeout / time.Second),
		DefaultInputEncoding: realtime.EncodingF32LE,
		DefaultOutEncoding:   realtime.EncodingF32LE,
		Capabilities: realtime.Capabilities{
			FullDuplex:          true,
			HalfDuplex:          true,
			AudioIn:             true,
			AudioOut:            true,
			VideoIn:             true,
			TextIn:              true,
			ToolCalling:         true,
			ExplicitInterrupt:   false,
			RequiresSilenceSync: true,
			SupportsBudgets:     true,
			RequiresCredential:  false,
			SupportsModelField:  false,
			SupportsVoiceField:  false,
			InputEncodings:      []string{realtime.EncodingF32LE},
			OutputEncodings:     []string{realtime.EncodingF32LE},
		},
	}
}

// Validate checks session configuration before opening or saving.
func (a *Adapter) Validate(cfg realtime.SessionConfig) error {
	if _, err := realtime.ValidateEndpointURL(cfg.Endpoint, cfg.APIKey != ""); err != nil {
		return err
	}
	if cfg.DuplexMode != "" && cfg.DuplexMode != realtime.DuplexModeFull && cfg.DuplexMode != realtime.DuplexModeHalf {
		return fmt.Errorf("unsupported duplexMode %q", cfg.DuplexMode)
	}
	if cfg.InputMode != "" && cfg.InputMode != realtime.InputModeAudio && cfg.InputMode != realtime.InputModeAudioVideo {
		return fmt.Errorf("unsupported inputMode %q", cfg.InputMode)
	}
	return nil
}

// Probe checks GET /health derived from the configured WebSocket URL without
// triggering a full model reload.
func (a *Adapter) Probe(ctx context.Context, cfg realtime.SessionConfig) (realtime.ProbeResult, error) {
	started := time.Now()
	u, err := realtime.ValidateEndpointURL(cfg.Endpoint, cfg.APIKey != "")
	if err != nil {
		return realtime.ProbeResult{OK: false, Error: err.Error()}, err
	}
	healthURL := deriveHealthURL(u)
	reqCtx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, healthURL, nil)
	if err != nil {
		return realtime.ProbeResult{OK: false, Error: err.Error()}, err
	}
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	resp, err := a.httpClient.Do(req)
	latency := time.Since(started).Milliseconds()
	if err != nil {
		return realtime.ProbeResult{OK: false, LatencyMs: latency, Error: err.Error()}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var body struct {
			Engine string `json:"engine"`
			Status string `json:"status"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		engine := strings.TrimSpace(body.Engine)
		if engine == "" {
			engine = "llama.cpp-omni"
		}
		detail := fmt.Sprintf("Health check succeeded (%s)", engine)
		if body.Status != "" {
			detail = fmt.Sprintf("Engine %s status: %s", engine, body.Status)
		}
		return realtime.ProbeResult{
			OK:        true,
			Engine:    engine,
			LatencyMs: latency,
			Detail:    detail,
		}, nil
	}

	msg := fmt.Sprintf("health check returned HTTP %d", resp.StatusCode)
	return realtime.ProbeResult{OK: false, LatencyMs: latency, Error: msg}, errors.New(msg)
}

func deriveHealthURL(wsURL *url.URL) string {
	scheme := "http"
	if wsURL.Scheme == "wss" {
		scheme = "https"
	}
	return (&url.URL{
		Scheme: scheme,
		Host:   wsURL.Host,
		Path:   "/health",
	}).String()
}

// Open connects to the /backend WebSocket, sends session.init, and waits for
// session.created before returning a live Session.
func (a *Adapter) Open(ctx context.Context, cfg realtime.SessionConfig) (realtime.Session, error) {
	if err := a.Validate(cfg); err != nil {
		return nil, err
	}
	headers := http.Header{}
	if cfg.APIKey != "" {
		headers.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, defaultDialTimeout)
	defer dialCancel()
	conn, _, err := a.dialer.DialContext(dialCtx, strings.TrimSpace(cfg.Endpoint), headers)
	if err != nil {
		return nil, fmt.Errorf("connect llama.cpp-omni websocket: %w", err)
	}
	conn.SetReadLimit(maxReadMessageBytes)

	initPayload := buildInitMessage(cfg)
	if err := conn.WriteJSON(initPayload); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("send session.init: %w", err)
	}

	initTimeout := cfg.InitTimeout
	if initTimeout <= 0 {
		initTimeout = defaultInitTimeout
	}
	ready, err := readInitResponse(ctx, conn, initTimeout)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if ready.Type != "session.created" {
		_ = conn.Close()
		reason := strings.TrimSpace(ready.Reason)
		if reason == "" {
			reason = fmt.Sprintf("unexpected init response type %q", ready.Type)
		}
		return nil, errors.New(reason)
	}

	outRate := cfg.OutputSampleRate
	if outRate <= 0 {
		outRate = defaultOutputRate
	}
	s := &session{
		conn:         conn,
		defaultOutHz: outRate,
		events:       make(chan realtime.Event, 128),
		done:         make(chan struct{}),
		inputCounter: atomic.Uint64{},
	}
	s.wg.Add(1)
	go s.readLoop()
	return s, nil
}

type initResponse struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

func readInitResponse(ctx context.Context, conn *websocket.Conn, timeout time.Duration) (initResponse, error) {
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := conn.SetReadDeadline(deadline); err != nil {
		return initResponse{}, err
	}
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.SetReadDeadline(time.Now())
	})
	defer stopCancel()

	var resp initResponse
	if err := conn.ReadJSON(&resp); err != nil {
		if ctx.Err() != nil {
			return initResponse{}, ctx.Err()
		}
		return initResponse{}, fmt.Errorf("wait for session.created: %w", err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	return resp, nil
}

func buildInitMessage(cfg realtime.SessionConfig) map[string]any {
	mode := cfg.DuplexMode
	if mode == "" {
		mode = realtime.DuplexModeFull
	}
	inputMode := cfg.InputMode
	if inputMode == "" {
		inputMode = realtime.InputModeAudio
	}
	prompt := strings.TrimSpace(cfg.SystemPrompt)
	if prompt == "" {
		prompt = realtime.DefaultSystemPrompt
	}
	listenBudgets := cfg.NonSpokenBudgetsWhileListening
	if len(listenBudgets) == 0 {
		listenBudgets = []int{8}
	}
	speakBudgets := cfg.NonSpokenBudgetsWhileSpeaking
	if len(speakBudgets) == 0 {
		speakBudgets = []int{8}
	}

	payload := map[string]any{
		"mode":           mode,
		"fc_duplex":      cfg.FCDuplex,
		"input_mode":     inputMode,
		"use_tts":        cfg.UseTTS,
		"generate_audio": cfg.GenerateAudio,
		"system": map[string]any{
			"segments": []map[string]any{
				{
					"kind": "text",
					"text": prompt,
				},
			},
		},
		"config": map[string]any{
			"non_spoken_budgets_while_listening": listenBudgets,
			"non_spoken_budgets_while_speaking":  speakBudgets,
		},
	}
	if cfg.FCDuplex && len(cfg.Tools) > 0 {
		tools := make([]map[string]any, 0, len(cfg.Tools))
		for _, t := range cfg.Tools {
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  t.Parameters,
				},
			})
		}
		payload["tools"] = tools
	}
	for k, v := range cfg.ExtraParams {
		// Preserve core typed keys unless explicitly absent.
		if _, exists := payload[k]; !exists {
			payload[k] = v
		}
	}
	return map[string]any{
		"type":    "session.init",
		"payload": payload,
	}
}

type session struct {
	conn         *websocket.Conn
	defaultOutHz int
	writeMu      sync.Mutex
	events       chan realtime.Event
	done         chan struct{}
	closed       atomic.Bool
	closeOnce    sync.Once
	wg           sync.WaitGroup
	inputCounter atomic.Uint64
}

func (s *session) Send(_ context.Context, chunk realtime.InputChunk) error {
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	inputID := strings.TrimSpace(chunk.InputID)
	if inputID == "" {
		idx := s.inputCounter.Add(1) - 1
		inputID = fmt.Sprintf("mic-%d", idx)
	}
	input := map[string]any{
		"input_id": inputID,
	}
	if chunk.AudioB64 != "" {
		input["audio"] = chunk.AudioB64
	}
	if chunk.ImageB64 != "" {
		input["image"] = chunk.ImageB64
		if chunk.ImageMIME != "" {
			input["image_mime"] = chunk.ImageMIME
		}
	}
	if strings.TrimSpace(chunk.Text) != "" {
		input["text"] = chunk.Text
	}
	msg := map[string]any{
		"type":  "input.append",
		"input": input,
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return s.conn.WriteJSON(msg)
}

func (s *session) SendToolResult(_ context.Context, result realtime.ToolOutput) error {
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	msg := map[string]any{
		"type": "tool.output",
		"tool_output": map[string]any{
			"call_id":  result.CallID,
			"name":     result.Name,
			"output":   result.Output,
			"is_error": result.IsError,
		},
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return s.conn.WriteJSON(msg)
}

func (s *session) Interrupt(_ context.Context) error {
	// llama.cpp-omni handles barge-in natively through continuous full-duplex
	// audio input; no explicit cancel frame is required.
	return nil
}

func (s *session) Events() <-chan realtime.Event {
	return s.events
}

func (s *session) Close(_ context.Context) error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.done)

		s.writeMu.Lock()
		_ = s.conn.SetWriteDeadline(time.Now().Add(defaultCloseTimeout))
		_ = s.conn.WriteJSON(map[string]any{"type": "session.close"})
		_ = s.conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(defaultCloseTimeout),
		)
		_ = s.conn.Close()
		s.writeMu.Unlock()
	})
	s.wg.Wait()
	return nil
}

type wireEvent struct {
	Type       string     `json:"type"`
	Reason     string     `json:"reason"`
	Audio      string     `json:"audio"`
	SampleRate int        `json:"sample_rate"`
	Steps      []wireStep `json:"steps"`
}

type wireStep struct {
	Kind      string          `json:"kind"`
	Text      string          `json:"text"`
	CallID    string          `json:"call_id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (s *session) readLoop() {
	defer func() {
		s.closed.Store(true)
		close(s.events)
		s.wg.Done()
	}()

	for {
		var ev wireEvent
		if err := s.conn.ReadJSON(&ev); err != nil {
			if s.closed.Load() {
				return
			}
			s.push(realtime.Event{
				Type:   realtime.EventSessionClosed,
				Reason: fmt.Sprintf("connection closed: %v", err),
			})
			return
		}

		switch ev.Type {
		case "session.closed":
			reason := strings.TrimSpace(ev.Reason)
			if reason == "" {
				reason = "Server closed the session"
			}
			s.push(realtime.Event{
				Type:   realtime.EventSessionClosed,
				Reason: reason,
			})
			return

		case "response.spoken.delta", "response.spoken.delta.audio":
			if ev.Audio != "" {
				rate := ev.SampleRate
				if rate <= 0 {
					rate = s.defaultOutHz
				}
				s.push(realtime.Event{
					Type:       realtime.EventAudioDelta,
					AudioB64:   ev.Audio,
					Encoding:   realtime.EncodingF32LE,
					SampleRate: rate,
				})
			}
			for _, step := range ev.Steps {
				switch step.Kind {
				case "text":
					if step.Text != "" {
						s.push(realtime.Event{
							Type: realtime.EventTextDelta,
							Role: "assistant",
							Kind: "spoken",
							Text: step.Text,
						})
					}
				case "thought", "non_spoken":
					if step.Text != "" {
						s.push(realtime.Event{
							Type: realtime.EventTextDelta,
							Role: "assistant",
							Kind: "thought",
							Text: step.Text,
						})
					}
				case "tool_call":
					if step.Name != "" {
						s.push(realtime.Event{
							Type:     realtime.EventToolCall,
							CallID:   step.CallID,
							ToolName: step.Name,
							ToolArgs: string(step.Arguments),
						})
					}
				}
			}

		case "error":
			reason := strings.TrimSpace(ev.Reason)
			if reason == "" {
				reason = "upstream server error"
			}
			s.push(realtime.Event{
				Type:   realtime.EventError,
				Reason: reason,
			})
		}
	}
}

func (s *session) push(ev realtime.Event) {
	select {
	case s.events <- ev:
	case <-s.done:
	}
}
