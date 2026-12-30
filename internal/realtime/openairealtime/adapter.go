package openairealtime

import (
	"context"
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
	defaultOpenAIEndpoint     = "wss://api.openai.com/v1/realtime"
	defaultOpenAIModel        = "gpt-realtime"
	defaultOpenRouterEndpoint = "wss://openrouter.ai/api/alpha/realtime"
	defaultOpenRouterModel    = "openai/gpt-realtime"
	defaultVoice              = "alloy"
	defaultSampleRate         = 24000
	defaultChunkMs            = 250
	defaultInitTimeout        = 30 * time.Second
	defaultDialTimeout        = 10 * time.Second
	defaultCloseTimeout       = 3 * time.Second
	defaultProbeTimeout       = 8 * time.Second
	maxReadMessageBytes       = 16 << 20
)

// ProviderFlavor distinguishes OpenAI direct vs OpenRouter Realtime endpoints
// that share the OpenAI Realtime WebSocket event schema.
type ProviderFlavor string

const (
	FlavorOpenAI     ProviderFlavor = "openai"
	FlavorOpenRouter ProviderFlavor = "openrouter"
)

// Adapter implements realtime.Adapter for OpenAI Realtime and OpenRouter Realtime.
type Adapter struct {
	flavor     ProviderFlavor
	httpClient *http.Client
	dialer     *websocket.Dialer
}

// NewOpenAI builds the OpenAI Realtime WebSocket adapter.
func NewOpenAI(httpClient *http.Client) *Adapter {
	return newAdapter(FlavorOpenAI, httpClient)
}

// NewOpenRouter builds the OpenRouter Realtime (Alpha) WebSocket adapter.
func NewOpenRouter(httpClient *http.Client) *Adapter {
	return newAdapter(FlavorOpenRouter, httpClient)
}

func newAdapter(flavor ProviderFlavor, httpClient *http.Client) *Adapter {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultProbeTimeout}
	}
	return &Adapter{
		flavor:     flavor,
		httpClient: httpClient,
		dialer: &websocket.Dialer{
			HandshakeTimeout: defaultDialTimeout,
		},
	}
}

// Descriptor describes capabilities and defaults for the configured flavor.
func (a *Adapter) Descriptor() realtime.AdapterDescriptor {
	caps := realtime.Capabilities{
		FullDuplex:          true,
		HalfDuplex:          true,
		AudioIn:             true,
		AudioOut:            true,
		VideoIn:             true,
		TextIn:              true,
		ToolCalling:         true,
		ExplicitInterrupt:   true,
		RequiresSilenceSync: false,
		SupportsBudgets:     false,
		RequiresCredential:  true,
		SupportsModelField:  true,
		SupportsVoiceField:  true,
		InputEncodings:      []string{realtime.EncodingPCM16},
		OutputEncodings:     []string{realtime.EncodingPCM16},
	}
	if a.flavor == FlavorOpenRouter {
		return realtime.AdapterDescriptor{
			ID:                   realtime.AdapterOpenRouter,
			DisplayName:          "OpenRouter Realtime (Alpha)",
			Description:          "OpenRouter alpha realtime WebSocket using the OpenAI Realtime event schema.",
			DefaultEndpoint:      defaultOpenRouterEndpoint,
			DefaultModel:         defaultOpenRouterModel,
			DefaultVoice:         defaultVoice,
			DefaultSystemPrompt:  realtime.DefaultSystemPrompt,
			DefaultInputRate:     defaultSampleRate,
			DefaultOutputRate:    defaultSampleRate,
			DefaultChunkMs:       defaultChunkMs,
			DefaultInitTimeoutS:  int(defaultInitTimeout / time.Second),
			DefaultInputEncoding: realtime.EncodingPCM16,
			DefaultOutEncoding:   realtime.EncodingPCM16,
			Capabilities:         caps,
		}
	}
	return realtime.AdapterDescriptor{
		ID:                   realtime.AdapterOpenAI,
		DisplayName:          "OpenAI Realtime",
		Description:          "OpenAI Realtime WebSocket API for low-latency speech-to-speech and tools.",
		DefaultEndpoint:      defaultOpenAIEndpoint,
		DefaultModel:         defaultOpenAIModel,
		DefaultVoice:         defaultVoice,
		DefaultSystemPrompt:  realtime.DefaultSystemPrompt,
		DefaultInputRate:     defaultSampleRate,
		DefaultOutputRate:    defaultSampleRate,
		DefaultChunkMs:       defaultChunkMs,
		DefaultInitTimeoutS:  int(defaultInitTimeout / time.Second),
		DefaultInputEncoding: realtime.EncodingPCM16,
		DefaultOutEncoding:   realtime.EncodingPCM16,
		Capabilities:         caps,
	}
}

// Validate verifies endpoint, model, and mode parameters.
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

// Probe validates credentials and checks the provider's lightweight HTTP models
// endpoint without opening a billed realtime WebSocket session.
func (a *Adapter) Probe(ctx context.Context, cfg realtime.SessionConfig) (realtime.ProbeResult, error) {
	started := time.Now()
	u, err := realtime.ValidateEndpointURL(cfg.Endpoint, true)
	if err != nil {
		return realtime.ProbeResult{OK: false, Error: err.Error()}, err
	}
	if strings.TrimSpace(cfg.APIKey) == "" && !realtime.IsLocalOrPrivateHost(u.Hostname()) {
		msg := "API key secret is required for cloud realtime endpoints"
		return realtime.ProbeResult{OK: false, Error: msg}, errors.New(msg)
	}

	probeURL := deriveModelsProbeURL(u, a.flavor)
	reqCtx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		return realtime.ProbeResult{OK: false, Error: err.Error()}, err
	}
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	if a.flavor == FlavorOpenRouter {
		req.Header.Set("X-Title", "Manifold")
	}

	resp, err := a.httpClient.Do(req)
	latency := time.Since(started).Milliseconds()
	if err != nil {
		return realtime.ProbeResult{OK: false, LatencyMs: latency, Error: err.Error()}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		engine := "openai-realtime"
		if a.flavor == FlavorOpenRouter {
			engine = "openrouter-realtime"
		}
		return realtime.ProbeResult{
			OK:        true,
			Engine:    engine,
			LatencyMs: latency,
			Detail:    fmt.Sprintf("Authenticated with %s (no billed realtime session opened)", engine),
		}, nil
	}
	msg := fmt.Sprintf("provider auth check returned HTTP %d", resp.StatusCode)
	return realtime.ProbeResult{OK: false, LatencyMs: latency, Error: msg}, errors.New(msg)
}

func deriveModelsProbeURL(wsURL *url.URL, flavor ProviderFlavor) string {
	scheme := "https"
	if wsURL.Scheme == "ws" {
		scheme = "http"
	}
	path := "/v1/models"
	if flavor == FlavorOpenRouter {
		path = "/api/v1/models"
	}
	return (&url.URL{
		Scheme: scheme,
		Host:   wsURL.Host,
		Path:   path,
	}).String()
}

// Open dials the OpenAI/OpenRouter Realtime WebSocket and sends session.update.
func (a *Adapter) Open(ctx context.Context, cfg realtime.SessionConfig) (realtime.Session, error) {
	if err := a.Validate(cfg); err != nil {
		return nil, err
	}
	dialURL, err := buildDialURL(cfg.Endpoint, cfg.Model, a.flavor)
	if err != nil {
		return nil, err
	}

	headers := http.Header{}
	if cfg.APIKey != "" {
		headers.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	if a.flavor == FlavorOpenRouter {
		headers.Set("X-Title", "Manifold")
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, defaultDialTimeout)
	defer dialCancel()
	conn, _, err := a.dialer.DialContext(dialCtx, dialURL, headers)
	if err != nil {
		return nil, fmt.Errorf("connect %s websocket: %w", a.Descriptor().ID, err)
	}
	conn.SetReadLimit(maxReadMessageBytes)

	update := buildSessionUpdate(cfg)
	if err := conn.WriteJSON(update); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("send session.update: %w", err)
	}

	outRate := cfg.OutputSampleRate
	if outRate <= 0 {
		outRate = defaultSampleRate
	}
	s := &session{
		conn:         conn,
		defaultOutHz: outRate,
		events:       make(chan realtime.Event, 128),
		done:         make(chan struct{}),
	}
	s.wg.Add(1)
	go s.readLoop()
	return s, nil
}

func buildDialURL(endpoint, model string, flavor ProviderFlavor) (string, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return "", err
	}
	q := u.Query()
	if q.Get("model") == "" {
		m := strings.TrimSpace(model)
		if m == "" {
			if flavor == FlavorOpenRouter {
				m = defaultOpenRouterModel
			} else {
				m = defaultOpenAIModel
			}
		}
		q.Set("model", m)
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

func buildSessionUpdate(cfg realtime.SessionConfig) map[string]any {
	prompt := strings.TrimSpace(cfg.SystemPrompt)
	if prompt == "" {
		prompt = realtime.DefaultSystemPrompt
	}
	voice := strings.TrimSpace(cfg.Voice)
	if voice == "" {
		voice = defaultVoice
	}
	modalities := []string{"text"}
	if cfg.GenerateAudio || cfg.UseTTS {
		modalities = []string{"text", "audio"}
	}
	sess := map[string]any{
		"modalities":          modalities,
		"instructions":        prompt,
		"voice":               voice,
		"input_audio_format":  "pcm16",
		"output_audio_format": "pcm16",
	}
	if cfg.DuplexMode == realtime.DuplexModeHalf {
		sess["turn_detection"] = nil
	} else {
		sess["turn_detection"] = map[string]any{
			"type": "server_vad",
		}
	}
	if cfg.FCDuplex && len(cfg.Tools) > 0 {
		tools := make([]map[string]any, 0, len(cfg.Tools))
		for _, t := range cfg.Tools {
			tools = append(tools, map[string]any{
				"type":        "function",
				"name":        t.Name,
				"description": t.Description,
				"parameters":  t.Parameters,
			})
		}
		sess["tools"] = tools
	}
	for k, v := range cfg.ExtraParams {
		if _, exists := sess[k]; !exists {
			sess[k] = v
		}
	}
	return map[string]any{
		"type":    "session.update",
		"session": sess,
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
	if chunk.AudioB64 != "" {
		if err := s.writeJSON(map[string]any{
			"type":  "input_audio_buffer.append",
			"audio": chunk.AudioB64,
		}); err != nil {
			return err
		}
	}
	if chunk.ImageB64 != "" {
		mime := chunk.ImageMIME
		if mime == "" {
			mime = "image/jpeg"
		}
		if err := s.writeJSON(map[string]any{
			"type": "conversation.item.create",
			"item": map[string]any{
				"type": "message",
				"role": "user",
				"content": []map[string]any{
					{
						"type":      "input_image",
						"image_url": "data:" + mime + ";base64," + chunk.ImageB64,
					},
				},
			},
		}); err != nil {
			return err
		}
	}
	if strings.TrimSpace(chunk.Text) != "" {
		if err := s.writeJSON(map[string]any{
			"type": "conversation.item.create",
			"item": map[string]any{
				"type": "message",
				"role": "user",
				"content": []map[string]any{
					{
						"type": "input_text",
						"text": chunk.Text,
					},
				},
			},
		}); err != nil {
			return err
		}
		return s.writeJSON(map[string]any{"type": "response.create"})
	}
	return nil
}

func (s *session) SendToolResult(_ context.Context, result realtime.ToolOutput) error {
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	if err := s.writeJSON(map[string]any{
		"type": "conversation.item.create",
		"item": map[string]any{
			"type":    "function_call_output",
			"call_id": result.CallID,
			"output":  result.Output,
		},
	}); err != nil {
		return err
	}
	return s.writeJSON(map[string]any{"type": "response.create"})
}

func (s *session) Interrupt(_ context.Context) error {
	if s.closed.Load() {
		return realtime.ErrSessionClosed
	}
	return s.writeJSON(map[string]any{"type": "response.cancel"})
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

type wireEvent struct {
	Type       string `json:"type"`
	Delta      string `json:"delta"`
	Transcript string `json:"transcript"`
	CallID     string `json:"call_id"`
	Name       string `json:"name"`
	Arguments  string `json:"arguments"`
	Error      *struct {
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
		case "response.output_audio.delta", "response.audio.delta", "audio.delta":
			if ev.Delta != "" {
				s.push(realtime.Event{
					Type:       realtime.EventAudioDelta,
					AudioB64:   ev.Delta,
					Encoding:   realtime.EncodingPCM16,
					SampleRate: s.defaultOutHz,
				})
			}

		case "response.output_audio_transcript.delta", "response.audio_transcript.delta",
			"response.output_text.delta", "response.text.delta":
			if ev.Delta != "" {
				s.push(realtime.Event{
					Type: realtime.EventTextDelta,
					Role: "assistant",
					Kind: "spoken",
					Text: ev.Delta,
				})
			}

		case "conversation.item.input_audio_transcription.completed":
			if strings.TrimSpace(ev.Transcript) != "" {
				s.push(realtime.Event{
					Type: realtime.EventTextDelta,
					Role: "user",
					Kind: "transcript",
					Text: ev.Transcript,
				})
			}

		case "input_audio_buffer.speech_started":
			s.push(realtime.Event{
				Type:  realtime.EventTurnState,
				State: realtime.TurnInterrupted,
			})

		case "response.done":
			s.push(realtime.Event{
				Type:  realtime.EventTurnState,
				State: realtime.TurnListening,
			})

		case "response.function_call_arguments.done":
			if ev.Name != "" {
				s.push(realtime.Event{
					Type:     realtime.EventToolCall,
					CallID:   ev.CallID,
					ToolName: ev.Name,
					ToolArgs: ev.Arguments,
				})
			}

		case "error":
			msg := "realtime provider error"
			if ev.Error != nil && strings.TrimSpace(ev.Error.Message) != "" {
				msg = ev.Error.Message
			}
			s.push(realtime.Event{
				Type:   realtime.EventError,
				Reason: msg,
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
