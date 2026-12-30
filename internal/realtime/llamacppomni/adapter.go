package llamacppomni

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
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
	defaultWriteTimeout = 60 * time.Second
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
		return nil, errors.New(formatServerReason(ready.Reason, ready.Diagnostic, fmt.Sprintf("unexpected init response type %q", ready.Type)))
	}

	outRate := cfg.OutputSampleRate
	if outRate <= 0 {
		outRate = defaultOutputRate
	}
	closeCtx, closeCancel := context.WithCancel(context.Background())
	s := &session{
		conn:         conn,
		inputMode:    wireInputMode(cfg.InputMode),
		defaultOutHz: outRate,
		writeTimeout: defaultWriteTimeout,
		events:       make(chan realtime.Event, 128),
		done:         make(chan struct{}),
		closeCtx:     closeCtx,
		closeCancel:  closeCancel,
		inputCounter: atomic.Uint64{},
	}
	s.wg.Add(1)
	go s.readLoop()
	return s, nil
}

type wireDiagnostic struct {
	Message string `json:"message"`
}

type initResponse struct {
	Type       string          `json:"type"`
	Reason     string          `json:"reason"`
	Diagnostic *wireDiagnostic `json:"diagnostic"`
}

func formatServerReason(reason string, diag *wireDiagnostic, fallback string) string {
	r := strings.TrimSpace(reason)
	msg := ""
	if diag != nil {
		msg = strings.TrimSpace(diag.Message)
	}
	switch {
	case r != "" && msg != "":
		return r + ": " + msg
	case msg != "":
		return msg
	case r != "":
		return r
	default:
		return fallback
	}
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
	mode := wireMode(cfg.DuplexMode)
	inputMode := wireInputMode(cfg.InputMode)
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

	system := map[string]any{
		"segments": []map[string]any{
			{
				"kind": "text",
				"text": prompt,
			},
		},
	}
	if cfg.FCDuplex && len(cfg.Tools) > 0 {
		tools := make([]map[string]any, 0, len(cfg.Tools))
		for _, t := range cfg.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  params,
				},
			})
		}
		// llama.cpp-omni rejects legacy top-level payload.tools with invalid_init;
		// tool declarations must be nested under payload.system.tools.
		system["tools"] = tools
	}

	payload := map[string]any{
		"mode":           mode,
		"fc_duplex":      cfg.FCDuplex,
		"input_mode":     inputMode,
		"use_tts":        cfg.UseTTS,
		"generate_audio": cfg.GenerateAudio,
		"system":         system,
		"config": map[string]any{
			"non_spoken_budgets_while_listening": listenBudgets,
			"non_spoken_budgets_while_speaking":  speakBudgets,
		},
	}
	for k, v := range cfg.ExtraParams {
		// Never copy legacy top-level "tools" onto payload, and preserve core keys.
		if k == "tools" {
			continue
		}
		if _, exists := payload[k]; !exists {
			payload[k] = v
		}
	}
	return map[string]any{
		"type":    "session.init",
		"payload": payload,
	}
}

func wireMode(mode string) string {
	switch mode {
	case realtime.DuplexModeHalf:
		return "turn_based"
	default:
		return realtime.DuplexModeFull
	}
}

func wireInputMode(inputMode string) string {
	switch inputMode {
	case realtime.InputModeAudioVideo:
		return "omni"
	default:
		return realtime.InputModeAudio
	}
}

type session struct {
	conn         *websocket.Conn
	inputMode    string
	defaultOutHz int
	writeTimeout time.Duration
	writeMu      sync.Mutex
	events       chan realtime.Event
	done         chan struct{}
	closeCtx     context.Context
	closeCancel  context.CancelFunc
	closed       atomic.Bool
	closeOnce    sync.Once
	wg           sync.WaitGroup
	inputCounter atomic.Uint64
}

var (
	blankOmniFrameOnce sync.Once
	blankOmniFrameB64  string
)

// blankOmniFrameJPEG returns a small valid baseline JPEG used when an omni
// session receives an audio chunk without a camera frame (for example while
// the webcam warms up or is temporarily toggled off). llama.cpp-omni strictly
// requires exactly one frame per input.append in input_mode="omni" and aborts
// the session with input_mode_error otherwise.
func blankOmniFrameJPEG() string {
	blankOmniFrameOnce.Do(func() {
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		black := color.RGBA{A: 255}
		for y := range 64 {
			for x := range 64 {
				img.SetRGBA(x, y, black)
			}
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 60}); err == nil {
			blankOmniFrameB64 = base64.StdEncoding.EncodeToString(buf.Bytes())
		}
	})
	return blankOmniFrameB64
}

func (s *session) writeJSON(ctx context.Context, msg any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	timeout := s.writeTimeout
	if timeout <= 0 {
		timeout = defaultWriteTimeout
	}
	deadline := time.Now().Add(timeout)
	if ctx != nil {
		if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
			deadline = ctxDeadline
		}
	}
	_ = s.conn.SetWriteDeadline(deadline)
	defer func() { _ = s.conn.SetWriteDeadline(time.Time{}) }()

	if s.closeCtx != nil {
		stopClose := context.AfterFunc(s.closeCtx, func() {
			if nc := s.conn.NetConn(); nc != nil {
				_ = nc.SetWriteDeadline(time.Now())
			}
		})
		defer stopClose()
	}
	if ctx != nil {
		stopCtx := context.AfterFunc(ctx, func() {
			if nc := s.conn.NetConn(); nc != nil {
				_ = nc.SetWriteDeadline(time.Now())
			}
		})
		defer stopCtx()
	}
	return s.conn.WriteJSON(msg)
}

func (s *session) Send(ctx context.Context, chunk realtime.InputChunk) error {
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
	// llama.cpp-omni's parse_input_append reads video frames from video_frames
	// (array of base64 JPEG strings). In input_mode="omni" it requires exactly
	// 1 frame per input.append; in input_mode="audio" it rejects any frames
	// with input_mode_error.
	if s.inputMode == "omni" {
		frame := strings.TrimSpace(chunk.ImageB64)
		if frame == "" {
			frame = blankOmniFrameJPEG()
		}
		if frame != "" {
			input["video_frames"] = []string{frame}
		}
	}
	if strings.TrimSpace(chunk.Text) != "" {
		input["text"] = chunk.Text
	}
	msg := map[string]any{
		"type":  "input.append",
		"input": input,
	}
	return s.writeJSON(ctx, msg)
}

func (s *session) SendToolResult(ctx context.Context, result realtime.ToolOutput) error {
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	msg := map[string]any{
		"type":         "input.tool_result",
		"tool_call_id": result.CallID,
		"name":         result.Name,
		"content":      result.Output,
	}
	return s.writeJSON(ctx, msg)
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
		if s.closeCancel != nil {
			s.closeCancel()
		}
		// Interrupt any blocked WriteJSON immediately via the concurrency-safe
		// underlying net.Conn so Close cannot stall behind writeMu while waiting
		// for a slow upstream prefill.
		if nc := s.conn.NetConn(); nc != nil {
			_ = nc.SetWriteDeadline(time.Now())
		}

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

type wireToolCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type wireEvent struct {
	Type       string          `json:"type"`
	Reason     string          `json:"reason"`
	Diagnostic *wireDiagnostic `json:"diagnostic"`
	Audio      string          `json:"audio"`
	SampleRate int             `json:"sample_rate"`
	Steps      []wireStep      `json:"steps"`
	ToolCallID string          `json:"tool_call_id"`
	Call       *wireToolCall   `json:"call"`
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
			s.push(realtime.Event{
				Type:   realtime.EventSessionClosed,
				Reason: formatServerReason(ev.Reason, ev.Diagnostic, "Server closed the session"),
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

		case "response.tool_call.done":
			if ev.Call != nil && strings.TrimSpace(ev.Call.Name) != "" {
				args := strings.TrimSpace(string(ev.Call.Arguments))
				if args == "" {
					args = "{}"
				}
				s.push(realtime.Event{
					Type:     realtime.EventToolCall,
					CallID:   ev.ToolCallID,
					ToolName: ev.Call.Name,
					ToolArgs: args,
				})
			}

		case "response.spoken.end":
			if ev.Reason == "turn_eos" {
				s.push(realtime.Event{
					Type:  realtime.EventTurnState,
					State: realtime.TurnListening,
				})
			}

		case "error":
			s.push(realtime.Event{
				Type:   realtime.EventError,
				Reason: formatServerReason(ev.Reason, ev.Diagnostic, "upstream server error"),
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
