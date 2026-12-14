package persistence

import (
	"context"
	"encoding/json"
	"time"
)

// LLMRequest captures the exact redacted context sent to an LLM provider for a
// single model call.
type LLMRequest struct {
	ID                  string          `json:"id"`
	SessionID           string          `json:"sessionId"`
	UserID              *int64          `json:"userId,omitempty"`
	RunID               string          `json:"runId,omitempty"`
	MessageID           string          `json:"messageId,omitempty"`
	ParentUserMessageID string          `json:"parentUserMessageId,omitempty"`
	CallID              string          `json:"callId,omitempty"`
	ParentCallID        string          `json:"parentCallId,omitempty"`
	SpecialistID        string          `json:"specialistId,omitempty"`
	Provider            string          `json:"provider,omitempty"`
	Model               string          `json:"model"`
	InputTokens         int             `json:"inputTokens,omitempty"`
	OutputTokens        int             `json:"outputTokens,omitempty"`
	MaxContextTokens    int             `json:"maxContextTokens,omitempty"`
	Payload             json.RawMessage `json:"payload"`
	Redacted            bool            `json:"redacted"`
	CreatedAt           time.Time       `json:"createdAt"`
}

// LLMRequestStore persists inspectable LLM request snapshots for chat sessions.
type LLMRequestStore interface {
	// CountPageRequests counts requests for assistant turns in a contiguous, oldest-first page.
	CountPageRequests(ctx context.Context, userID *int64, sessionID string, page []ChatMessage) (map[string]int, error)
	Init(ctx context.Context) error
	AppendLLMRequest(ctx context.Context, req LLMRequest) error
	ListLLMRequestsForMessage(ctx context.Context, userID *int64, sessionID string, messageID string) ([]LLMRequest, error)
	GetLLMRequest(ctx context.Context, userID *int64, id string) (LLMRequest, error)
	DeleteSessionLLMRequests(ctx context.Context, userID *int64, sessionID string) error
}
