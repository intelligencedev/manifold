package geminilive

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
	defaultEndpoint     = "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	defaultModel        = "gemini-2.5-flash-native-audio-preview-12-2025"
	defaultVoice        = "Puck"
	defaultInputRate    = 16000
	defaultOutputRate   = 24000
	defaultChunkMs      = 250
	defaultInitTimeout  = 30 * time.Second
	defaultDialTimeout  = 10 * time.Second
	defaultCloseTimeout = 3 * time.Second
	defaultProbeTimeout = 8 * time.Second
	maxReadMessageBytes = 16 << 20
)

// Adapter implements realtime.Adapter for Google Gemini Live (BidiGenerateContent).
type Adapter struct {
	httpClient *http.Client
	dialer     *websocket.Dialer
}

// New creates a Gemini Live WebSocket adapter.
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

// Descriptor publishes Gemini Live capabilities and defaults.
func (a *Adapter) Descriptor() realtime.AdapterDescriptor {
	return realtime.AdapterDescriptor{
		ID:                   realtime.AdapterGeminiLive,
		DisplayName:          "Google Gemini Live",
		Description:          "Gemini BidiGenerateContent WebSocket API for native audio, vision, and tool calling.",
		DefaultEndpoint:      defaultEndpoint,
		DefaultModel:         defaultModel,
		DefaultVoice:         defaultVoice,
		DefaultSystemPrompt:  realtime.DefaultSystemPrompt,
		DefaultInputRate:     defaultInputRate,
		DefaultOutputRate:    defaultOutputRate,
		DefaultChunkMs:       defaultChunkMs,
		DefaultInitTimeoutS:  int(defaultInitTimeout / time.Second),
		DefaultInputEncoding: realtime.EncodingPCM16,
		DefaultOutEncoding:   realtime.EncodingPCM16,
		Capabilities: realtime.Capabilities{
			FullDuplex:          true,
			HalfDuplex:          true,
			AudioIn:             true,
			AudioOut:            true,
			VideoIn:             true,
			TextIn:              true,
			ToolCalling:         true,
			ExplicitInterrupt:   false,
			RequiresSilenceSync: false,
			SupportsBudgets:     false,
			RequiresCredential:  true,
			SupportsModelField:  true,
			SupportsVoiceField:  true,
			InputEncodings:      []string{realtime.EncodingPCM16},
			OutputEncodings:     []string{realtime.EncodingPCM16},
		},
	}
}

// Validate checks endpoint and mode settings.
func (a *Adapter) Validate(cfg realtime.SessionConfig) error {
	if _, err := realtime.ValidateEndpointURL(cfg.Endpoint, true); err != nil {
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

// Probe checks the Gemini REST model metadata endpoint using x-goog-api-key so
// no billed live session is opened during settings tests.
func (a *Adapter) Probe(ctx context.Context, cfg realtime.SessionConfig) (realtime.ProbeResult, error) {
	started := time.Now()
	u, err := realtime.ValidateEndpointURL(cfg.Endpoint, true)
	if err != nil {
		return realtime.ProbeResult{OK: false, Error: err.Error()}, err
	}
	if strings.TrimSpace(cfg.APIKey) == "" && !realtime.IsLocalOrPrivateHost(u.Hostname()) {
		msg := "API key secret is required for Gemini Live"
		return realtime.ProbeResult{OK: false, Error: msg}, errors.New(msg)
	}

	model := normalizeModelName(cfg.Model)
	scheme := "https"
	if u.Scheme == "ws" {
		scheme = "http"
	}
	probeURL := (&url.URL{
		Scheme: scheme,
		Host:   u.Host,
		Path:   "/v1beta/" + model,
	}).String()

	reqCtx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		return realtime.ProbeResult{OK: false, Error: err.Error()}, err
	}
	if cfg.APIKey != "" {
		req.Header.Set("x-goog-api-key", cfg.APIKey)
	}

	resp, err := a.httpClient.Do(req)
	latency := time.Since(started).Milliseconds()
	if err != nil {
		return realtime.ProbeResult{OK: false, LatencyMs: latency, Error: err.Error()}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return realtime.ProbeResult{
			OK:        true,
			Engine:    "gemini-live",
			LatencyMs: latency,
			Detail:    fmt.Sprintf("Verified Gemini model %s", model),
		}, nil
	}
	msg := fmt.Sprintf("Gemini model check returned HTTP %d", resp.StatusCode)
	return realtime.ProbeResult{OK: false, LatencyMs: latency, Error: msg}, errors.New(msg)
}

func normalizeModelName(model string) string {
	m := strings.TrimSpace(model)
	if m == "" {
		m = defaultModel
	}
	if !strings.HasPrefix(m, "models/") {
		m = "models/" + m
	}
	return m
}

// Open dials Gemini Live with x-goog-api-key header, sends setup, and waits for
// setupComplete before returning the live Session.
func (a *Adapter) Open(ctx context.Context, cfg realtime.SessionConfig) (realtime.Session, error) {
	if err := a.Validate(cfg); err != nil {
		return nil, err
	}
	headers := http.Header{}
	if cfg.APIKey != "" {
		headers.Set("x-goog-api-key", cfg.APIKey)
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, defaultDialTimeout)
	defer dialCancel()
	conn, _, err := a.dialer.DialContext(dialCtx, strings.TrimSpace(cfg.Endpoint), headers)
	if err != nil {
		return nil, fmt.Errorf("connect gemini live websocket: %w", err)
	}
	conn.SetReadLimit(maxReadMessageBytes)

	setup := buildSetupMessage(cfg)
	if err := conn.WriteJSON(setup); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("send gemini setup: %w", err)
	}

	initTimeout := cfg.InitTimeout
	if initTimeout <= 0 {
		initTimeout = defaultInitTimeout
	}
	if err := waitSetupComplete(ctx, conn, initTimeout); err != nil {
		_ = conn.Close()
		return nil, err
	}

	inRate := cfg.InputSampleRate
	if inRate <= 0 {
		inRate = defaultInputRate
	}
	outRate := cfg.OutputSampleRate
	if outRate <= 0 {
		outRate = defaultOutputRate
	}
	s := &session{
		conn:         conn,
		inputRate:    inRate,
		defaultOutHz: outRate,
		events:       make(chan realtime.Event, 128),
		done:         make(chan struct{}),
	}
	s.wg.Add(1)
	go s.readLoop()
	return s, nil
}

func waitSetupComplete(ctx context.Context, conn *websocket.Conn, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := conn.SetReadDeadline(deadline); err != nil {
		return err
	}
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.SetReadDeadline(time.Now())
	})
	defer stopCancel()

	var msg struct {
		SetupComplete json.RawMessage `json:"setupComplete"`
		Error         *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := conn.ReadJSON(&msg); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("wait for setupComplete: %w", err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	if msg.Error != nil && strings.TrimSpace(msg.Error.Message) != "" {
		return errors.New(msg.Error.Message)
	}
	if len(msg.SetupComplete) == 0 {
		return errors.New("gemini live server did not return setupComplete")
	}
	return nil
}

func buildSetupMessage(cfg realtime.SessionConfig) map[string]any {
	prompt := strings.TrimSpace(cfg.SystemPrompt)
	if prompt == "" {
		prompt = realtime.DefaultSystemPrompt
	}
	modalities := []string{"TEXT"}
	if cfg.GenerateAudio || cfg.UseTTS {
		modalities = []string{"AUDIO"}
	}
	genCfg := map[string]any{
		"responseModalities": modalities,
	}
	if voice := strings.TrimSpace(cfg.Voice); voice != "" && (cfg.GenerateAudio || cfg.UseTTS) {
		genCfg["speechConfig"] = map[string]any{
			"voiceConfig": map[string]any{
				"prebuiltVoiceConfig": map[string]any{
					"voiceName": voice,
				},
			},
		}
	}
	setup := map[string]any{
		"model":            normalizeModelName(cfg.Model),
		"generationConfig": genCfg,
		"systemInstruction": map[string]any{
			"parts": []map[string]any{
				{"text": prompt},
			},
		},
		"outputAudioTranscription": map[string]any{},
		"inputAudioTranscription":  map[string]any{},
	}
	if cfg.FCDuplex && len(cfg.Tools) > 0 {
		decls := make([]map[string]any, 0, len(cfg.Tools))
		for _, t := range cfg.Tools {
			decls = append(decls, map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"parameters":  t.Parameters,
			})
		}
		setup["tools"] = []map[string]any{
			{"functionDeclarations": decls},
		}
	}
	for k, v := range cfg.ExtraParams {
		if _, exists := setup[k]; !exists {
			setup[k] = v
		}
	}
	return map[string]any{"setup": setup}
}

type session struct {
	conn         *websocket.Conn
	inputRate    int
	defaultOutHz int
	writeMu      sync.Mutex
	events       chan realtime.Event
	done         chan struct{}
	closed       atomic.Bool
	closeOnce    sync.Once
	wg           sync.WaitGroup
}

func (s *session) writeJSON(msg any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	defer func() { _ = s.conn.SetWriteDeadline(time.Time{}) }()
	return s.conn.WriteJSON(msg)
}

func (s *session) Send(_ context.Context, chunk realtime.InputChunk) error {
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	chunks := make([]map[string]any, 0, 2)
	if chunk.AudioB64 != "" {
		rate := chunk.SampleRate
		if rate <= 0 {
			rate = s.inputRate
		}
		chunks = append(chunks, map[string]any{
			"mimeType": fmt.Sprintf("audio/pcm;rate=%d", rate),
			"data":     chunk.AudioB64,
		})
	}
	if chunk.ImageB64 != "" {
		mime := chunk.ImageMIME
		if mime == "" {
			mime = "image/jpeg"
		}
		chunks = append(chunks, map[string]any{
			"mimeType": mime,
			"data":     chunk.ImageB64,
		})
	}
	if len(chunks) > 0 {
		if err := s.writeJSON(map[string]any{
			"realtimeInput": map[string]any{
				"mediaChunks": chunks,
			},
		}); err != nil {
			return err
		}
	}
	if strings.TrimSpace(chunk.Text) != "" {
		return s.writeJSON(map[string]any{
			"clientContent": map[string]any{
				"turns": []map[string]any{
					{
						"role":  "user",
						"parts": []map[string]any{{"text": chunk.Text}},
					},
				},
				"turnComplete": true,
			},
		})
	}
	return nil
}

func (s *session) SendToolResult(_ context.Context, result realtime.ToolOutput) error {
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	respPayload := map[string]any{"output": result.Output}
	if result.IsError {
		respPayload["error"] = result.Output
	}
	return s.writeJSON(map[string]any{
		"toolResponse": map[string]any{
			"functionResponses": []map[string]any{
				{
					"id":       result.CallID,
					"name":     result.Name,
					"response": respPayload,
				},
			},
		},
	})
}

func (s *session) Interrupt(_ context.Context) error {
	// Gemini Live detects user speech barge-in automatically on realtimeInput.
	return nil
}

func (s *session) Events() <-chan realtime.Event {
	return s.events
}

func (s *session) Close(_ context.Context) error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.done)
		if nc := s.conn.NetConn(); nc != nil {
			_ = nc.SetWriteDeadline(time.Now())
		}

		s.writeMu.Lock()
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

type wireMessage struct {
	ServerContent *struct {
		ModelTurn *struct {
			Parts []struct {
				Text       string `json:"text"`
				Thought    bool   `json:"thought"`
				InlineData *struct {
					MimeType string `json:"mimeType"`
					Data     string `json:"data"`
				} `json:"inlineData"`
			} `json:"parts"`
		} `json:"modelTurn"`
		OutputTranscription *struct {
			Text string `json:"text"`
		} `json:"outputTranscription"`
		InputTranscription *struct {
			Text string `json:"text"`
		} `json:"inputTranscription"`
		Interrupted  bool `json:"interrupted"`
		TurnComplete bool `json:"turnComplete"`
	} `json:"serverContent"`
	ToolCall *struct {
		FunctionCalls []struct {
			ID   string          `json:"id"`
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"functionCalls"`
	} `json:"toolCall"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (s *session) readLoop() {
	defer func() {
		s.closed.Store(true)
		close(s.events)
		s.wg.Done()
	}()

	for {
		var msg wireMessage
		if err := s.conn.ReadJSON(&msg); err != nil {
			if s.closed.Load() {
				return
			}
			s.push(realtime.Event{
				Type:   realtime.EventSessionClosed,
				Reason: fmt.Sprintf("connection closed: %v", err),
			})
			return
		}

		if msg.Error != nil && strings.TrimSpace(msg.Error.Message) != "" {
			s.push(realtime.Event{
				Type:   realtime.EventError,
				Reason: msg.Error.Message,
			})
			continue
		}

		if sc := msg.ServerContent; sc != nil {
			if sc.Interrupted {
				s.push(realtime.Event{
					Type:  realtime.EventTurnState,
					State: realtime.TurnInterrupted,
				})
			}
			if sc.InputTranscription != nil && sc.InputTranscription.Text != "" {
				s.push(realtime.Event{
					Type: realtime.EventTextDelta,
					Role: "user",
					Kind: "transcript",
					Text: sc.InputTranscription.Text,
				})
			}
			if sc.OutputTranscription != nil && sc.OutputTranscription.Text != "" {
				s.push(realtime.Event{
					Type: realtime.EventTextDelta,
					Role: "assistant",
					Kind: "spoken",
					Text: sc.OutputTranscription.Text,
				})
			}
			if sc.ModelTurn != nil {
				for _, part := range sc.ModelTurn.Parts {
					if part.InlineData != nil && strings.HasPrefix(part.InlineData.MimeType, "audio/pcm") && part.InlineData.Data != "" {
						s.push(realtime.Event{
							Type:       realtime.EventAudioDelta,
							AudioB64:   part.InlineData.Data,
							Encoding:   realtime.EncodingPCM16,
							SampleRate: s.defaultOutHz,
						})
					}
					if part.Text != "" {
						kind := "spoken"
						if part.Thought {
							kind = "thought"
						}
						s.push(realtime.Event{
							Type: realtime.EventTextDelta,
							Role: "assistant",
							Kind: kind,
							Text: part.Text,
						})
					}
				}
			}
			if sc.TurnComplete {
				s.push(realtime.Event{
					Type:  realtime.EventTurnState,
					State: realtime.TurnListening,
				})
			}
		}

		if tc := msg.ToolCall; tc != nil {
			for _, call := range tc.FunctionCalls {
				if call.Name == "" {
					continue
				}
				s.push(realtime.Event{
					Type:     realtime.EventToolCall,
					CallID:   call.ID,
					ToolName: call.Name,
					ToolArgs: string(call.Args),
				})
			}
		}
	}
}

func (s *session) push(ev realtime.Event) {
	select {
	case s.events <- ev:
	case <-s.done:
	}
}
