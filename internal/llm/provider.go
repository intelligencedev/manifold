package llm

import (
	"context"
	"encoding/json"
)

type ToolCall struct {
	Name string
	Args json.RawMessage
	ID   string
	// ThoughtSignature carries provider-specific context (Gemini 3) that must be
	// echoed back on subsequent turns to keep function calling valid.
	//
	// IMPORTANT: this value is treated as opaque bytes by Gemini. We store it as a
	// base64-encoded string so it can safely round-trip through JSON, DB storage,
	// logging, and summarization without UTF-8 corruption.
	ThoughtSignature string
}

// GeneratedImage represents an image payload returned by the model.
// Data holds the raw bytes (already decoded from base64), and MIMEType
// should be a valid image MIME like image/png or image/jpeg.
type GeneratedImage struct {
	Data     []byte
	MIMEType string
}

// GeneratedVideo represents a video payload returned by the model.
// Data is set when the provider returns inline bytes; URL is set when the
// provider returns a remotely hosted video. MIMEType should be a valid video
// MIME like video/mp4 when known.
type GeneratedVideo struct {
	Data     []byte
	MIMEType string
	URL      string
}

type Message struct {
	// BrowserEvidence is local-only and must be stripped at event boundaries.
	BrowserEvidence bool `json:"-"`
	// CarriesMemory identifies a runtime-injected message locally through budgeting.
	CarriesMemory   bool   `json:"-"`
	StoredMessageID string `json:"-"` // Durable transcript identity, local to the application.
	Role            string // "system" | "user" | "assistant" | "tool"
	Content         string
	ToolID          string
	// ToolCalls are only set on assistant messages
	ToolCalls []ToolCall
	// Images carries inline image payloads from a provider or a tool.
	Images []GeneratedImage
	// Videos captures video payloads returned by the provider.
	Videos []GeneratedVideo
	// Compaction carries responses API compaction state when available.
	Compaction *CompactionItem
	// ThoughtSignature carries provider-specific thought signatures (Gemini 3)
	// for text/thought parts that must be echoed back on subsequent turns.
	// Like ToolCall.ThoughtSignature, stored as base64 to survive JSON round-trips.
	ThoughtSignature string
}

type ToolSchema struct {
	Name        string
	Title       string
	Description string
	Parameters  map[string]any
}

type StreamHandler interface {
	OnDelta(content string)
	OnToolCall(tc ToolCall)
	OnImage(img GeneratedImage)
	OnVideo(video GeneratedVideo)
	// OnThoughtSummary receives model reasoning summaries when available.
	OnThoughtSummary(summary string)
	// OnThoughtSignature receives provider-specific thought signatures that must be
	// preserved across conversation turns (e.g., Anthropic thinking blocks, Gemini thoughts).
	OnThoughtSignature(sig string)
}

type Provider interface {
	Chat(ctx context.Context, msgs []Message, tools []ToolSchema, model string) (Message, error)
	ChatStream(ctx context.Context, msgs []Message, tools []ToolSchema, model string, h StreamHandler) error
}
