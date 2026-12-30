package realtime

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Supported native realtime adapter IDs.
const (
	AdapterLlamaCPPOmni = "llamacpp_omni"
	AdapterOpenAI       = "openai_realtime"
	AdapterOpenRouter   = "openrouter_realtime"
	AdapterGeminiLive   = "gemini_live"
)

// Audio PCM wire encodings exchanged between the desktop UI and backend adapters.
const (
	EncodingF32LE = "f32le"
	EncodingPCM16 = "pcm16"
)

// Duplex modes supported by realtime sessions.
const (
	DuplexModeFull = "full_duplex"
	DuplexModeHalf = "half_duplex"
)

// Input modes supported by realtime sessions.
const (
	InputModeAudio      = "audio"
	InputModeAudioVideo = "audio_video"
)

// Normalized event types streamed from realtime sessions to the desktop UI.
const (
	EventSessionState  = "session.state"
	EventAudioDelta    = "audio.delta"
	EventTextDelta     = "text.delta"
	EventTurnState     = "turn.state"
	EventToolCall      = "tool.call"
	EventToolResult    = "tool.result"
	EventSessionClosed = "session.closed"
	EventError         = "error"
)

// Normalized session lifecycle states.
const (
	StateConnecting   = "connecting"
	StateLoadingModel = "loading_model"
	StateReady        = "ready"
	StateClosing      = "closing"
	StateClosed       = "closed"
)

// Normalized turn states.
const (
	TurnListening   = "listening"
	TurnSpeaking    = "speaking"
	TurnInterrupted = "interrupted"
)

// Sentinel errors returned by Manager and adapters.
var (
	ErrSessionAlreadyActive = errors.New("a native realtime session is already active")
	ErrSessionNotFound      = errors.New("realtime session not found")
	ErrSessionClosed        = errors.New("realtime session is closed")
	ErrUnknownAdapter       = errors.New("unknown realtime adapter")
)

// Capabilities describes what a realtime adapter supports so the UI and bridge
// can adapt capture, playback, video, and tool execution cleanly.
type Capabilities struct {
	FullDuplex          bool     `json:"fullDuplex"`
	HalfDuplex          bool     `json:"halfDuplex"`
	AudioIn             bool     `json:"audioIn"`
	AudioOut            bool     `json:"audioOut"`
	VideoIn             bool     `json:"videoIn"`
	TextIn              bool     `json:"textIn"`
	ToolCalling         bool     `json:"toolCalling"`
	ExplicitInterrupt   bool     `json:"explicitInterrupt"`
	RequiresSilenceSync bool     `json:"requiresSilenceSync"`
	SupportsBudgets     bool     `json:"supportsBudgets"`
	RequiresCredential  bool     `json:"requiresCredential"`
	SupportsModelField  bool     `json:"supportsModelField"`
	SupportsVoiceField  bool     `json:"supportsVoiceField"`
	InputEncodings      []string `json:"inputEncodings"`
	OutputEncodings     []string `json:"outputEncodings"`
}

// AdapterDescriptor publishes an adapter's metadata and sensible defaults to
// Settings and RealtimeView.
type AdapterDescriptor struct {
	ID                   string       `json:"id"`
	DisplayName          string       `json:"displayName"`
	Description          string       `json:"description"`
	DefaultEndpoint      string       `json:"defaultEndpoint"`
	DefaultModel         string       `json:"defaultModel,omitempty"`
	DefaultVoice         string       `json:"defaultVoice,omitempty"`
	DefaultSystemPrompt  string       `json:"defaultSystemPrompt"`
	DefaultInputRate     int          `json:"defaultInputSampleRate"`
	DefaultOutputRate    int          `json:"defaultOutputSampleRate"`
	DefaultChunkMs       int          `json:"defaultChunkMs"`
	DefaultInitTimeoutS  int          `json:"defaultInitTimeoutSeconds"`
	DefaultInputEncoding string       `json:"defaultInputEncoding"`
	DefaultOutEncoding   string       `json:"defaultOutputEncoding"`
	Capabilities         Capabilities `json:"capabilities"`
}

// AudioFormat describes the audio wire format negotiated for a live session.
type AudioFormat struct {
	Encoding   string `json:"encoding"`
	SampleRate int    `json:"sampleRate"`
	Channels   int    `json:"channels"`
	ChunkMs    int    `json:"chunkMs,omitempty"`
}

// ToolDefinition declares a Manifold tool exposed to a realtime model.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// ToolOutput returns the result of executing a tool call back to the model.
type ToolOutput struct {
	CallID  string `json:"callId"`
	Name    string `json:"name"`
	Output  string `json:"output"`
	IsError bool   `json:"isError,omitempty"`
}

// SessionConfig contains all resolved parameters for opening a single realtime
// provider session. APIKey is resolved by the host and must never be serialized
// back to clients or logs.
type SessionConfig struct {
	Adapter                        string
	Endpoint                       string
	Model                          string
	Voice                          string
	APIKey                         string
	DuplexMode                     string
	InputMode                      string
	UseTTS                         bool
	GenerateAudio                  bool
	FCDuplex                       bool
	SystemPrompt                   string
	InputSampleRate                int
	OutputSampleRate               int
	ChunkMs                        int
	InitTimeout                    time.Duration
	NonSpokenBudgetsWhileListening []int
	NonSpokenBudgetsWhileSpeaking  []int
	ExtraParams                    map[string]any
	Tools                          []ToolDefinition
}

// InputChunk represents one incremental multimodal slice sent by the desktop UI.
type InputChunk struct {
	InputID    string `json:"inputId,omitempty"`
	AudioB64   string `json:"audio,omitempty"`
	ImageB64   string `json:"image,omitempty"`
	ImageMIME  string `json:"imageMime,omitempty"`
	Text       string `json:"text,omitempty"`
	SampleRate int    `json:"sampleRate,omitempty"`
}

// Event is the normalized event envelope streamed from Go to the desktop UI.
type Event struct {
	Type       string `json:"type"`
	Seq        uint64 `json:"seq,omitempty"`
	State      string `json:"state,omitempty"`
	TurnID     string `json:"turnId,omitempty"`
	Role       string `json:"role,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Text       string `json:"text,omitempty"`
	AudioB64   string `json:"audio,omitempty"`
	Encoding   string `json:"encoding,omitempty"`
	SampleRate int    `json:"sampleRate,omitempty"`
	CallID     string `json:"callId,omitempty"`
	ToolName   string `json:"toolName,omitempty"`
	ToolArgs   string `json:"toolArgs,omitempty"`
	ToolOutput string `json:"toolOutput,omitempty"`
	IsError    bool   `json:"isError,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// ProbeResult summarizes a connectivity/health check for a realtime endpoint.
type ProbeResult struct {
	OK        bool   `json:"ok"`
	Engine    string `json:"engine,omitempty"`
	LatencyMs int64  `json:"latencyMs"`
	Detail    string `json:"detail,omitempty"`
	Error     string `json:"error,omitempty"`
}

// DefaultSystemPrompt is the baseline full-duplex spoken instruction prompt.
const DefaultSystemPrompt = "You are a voice assistant. Give short spoken answers in English."

// ValidateEndpointURL validates a ws:// or wss:// realtime endpoint URL.
// When requireTLSOnPublic is true, non-loopback/non-private hosts must use wss://.
func ValidateEndpointURL(raw string, requireTLSOnPublic bool) (*url.URL, error) {
	if strings.ContainsAny(raw, "\x00\r\n") {
		return nil, errors.New("endpoint URL must not contain control characters")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 2048 {
		return nil, errors.New("endpoint URL is required and must not exceed 2048 characters")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid endpoint URL: %w", err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return nil, errors.New("endpoint URL must use ws:// or wss://")
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("endpoint URL must include a host")
	}
	if u.User != nil {
		return nil, errors.New("endpoint URL must not include embedded credentials")
	}
	if u.Fragment != "" {
		return nil, errors.New("endpoint URL must not include a fragment")
	}
	if u.Scheme == "ws" && requireTLSOnPublic && !IsLocalOrPrivateHost(u.Hostname()) {
		return nil, errors.New("remote realtime endpoints with credentials require wss://")
	}
	return u, nil
}

// IsLocalOrPrivateHost reports whether host refers to localhost, a .local mDNS
// name, or a loopback/RFC1918/ULA IP address.
func IsLocalOrPrivateHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		addr = addr.Unmap()
		return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return false
}
