package persistence

import (
	"context"
	"time"
)

const (
	ChatSessionKindChat  = "chat"
	ChatSessionKindPulse = "pulse"
	// ChatSessionKindTrial marks the short-lived chat behind trying an agent
	// that is not saved. It never shows in the chat list.
	ChatSessionKindTrial = "trial"
)

// ChatSession represents a persisted conversation with metadata for display.
type ChatSession struct {
	ID                    string    `json:"id"`
	Name                  string    `json:"name"`
	Kind                  string    `json:"kind"`
	UserID                *int64    `json:"userId,omitempty"`
	CreatedAt             time.Time `json:"createdAt"`
	UpdatedAt             time.Time `json:"updatedAt"`
	LastMessagePreview    string    `json:"lastMessagePreview"`
	MessageCount          int       `json:"messageCount"`
	Model                 string    `json:"model"`
	Summary               string    `json:"summary"`
	SummarizedCount       int       `json:"summarizedCount"`
	ProjectID             string    `json:"projectId,omitempty"`
	MemoryEnabled         bool      `json:"memoryEnabled"`
	EvolvingMemoryEnabled bool      `json:"evolvingMemoryEnabled"`
	BeliefMemoryEnabled   bool      `json:"beliefMemoryEnabled"`
	ZeroMemEnabled        bool      `json:"zeroMemEnabled"`
	CommandPolicyAllowAll bool      `json:"commandPolicyAllowAll"`
	ActiveAgent           string    `json:"activeAgent,omitempty"`
	ActiveTeam            string    `json:"activeTeam,omitempty"`
	Pinned                bool      `json:"pinned"`
}

// ProjectEvidence identifies a selected version and its rendered agent excerpt.
type ProjectEvidence struct {
	Excerpt string
	Version string
	Reason  string
}

// ContextResetPrefix identifies system messages that begin a fresh model context.
const ContextResetPrefix = "context-reset-"

// ChatMessage is a single turn within a chat session.
type ChatMessage struct {
	ProjectEvidence []ProjectEvidence `json:"-"`
	ProjectID       string            `json:"projectId,omitempty"`
	ID              string            `json:"id"`
	SessionID       string            `json:"sessionId"`
	Role            string            `json:"role"`
	Content         string            `json:"content"`
	CreatedAt       time.Time         `json:"createdAt"`
	DurationMs      *int64            `json:"durationMs,omitempty"`
	AgentName       string            `json:"agentName,omitempty"`
	LLMRequestCount int               `json:"llmRequestCount,omitempty"`
	// Optional, not persisted: used to hydrate tool calls for the UI.
	Title    string `json:"title,omitempty"`
	ToolArgs string `json:"toolArgs,omitempty"`
	ToolID   string `json:"toolId,omitempty"`
}

type ChatDeleteAfterRequest struct {
	UserID            *int64
	SessionID         string
	MessageID         string
	Inclusive         bool
	RelatedMessageIDs []string
	ResetSummary      bool
}

// ChatStore persists chat sessions and messages.
type ChatStore interface {
	Init(ctx context.Context) error
	EnsureSession(ctx context.Context, userID *int64, id string, name string) (ChatSession, error)
	EnsureSessionKind(ctx context.Context, userID *int64, id string, name string, kind string) (ChatSession, error)
	ListSessions(ctx context.Context, userID *int64) ([]ChatSession, error)
	ListSessionsByKind(ctx context.Context, userID *int64, kind string) ([]ChatSession, error)
	GetSession(ctx context.Context, userID *int64, id string) (ChatSession, error)
	CreateSession(ctx context.Context, userID *int64, name string) (ChatSession, error)
	CreateSessionKind(ctx context.Context, userID *int64, name string, kind string) (ChatSession, error)
	RenameSession(ctx context.Context, userID *int64, id, name string) (ChatSession, error)
	SetSessionProject(ctx context.Context, userID *int64, id, projectID string) (ChatSession, error)
	SetSessionMemorySettings(ctx context.Context, userID *int64, id string, memoryEnabled bool, evolvingMemoryEnabled bool, beliefMemoryEnabled bool, zeroMemEnabled bool) (ChatSession, error)
	SetSessionActiveTarget(ctx context.Context, userID *int64, id string, activeAgent string, activeTeam string) (ChatSession, error)
	SetSessionPinned(ctx context.Context, userID *int64, id string, pinned bool) (ChatSession, error)
	DeleteSession(ctx context.Context, userID *int64, id string) error
	ListMessages(ctx context.Context, userID *int64, sessionID string, limit int) ([]ChatMessage, error)
	DeleteMessage(ctx context.Context, userID *int64, sessionID string, messageID string) error
	DeleteMessagesAfter(ctx context.Context, userID *int64, sessionID string, messageID string, inclusive bool) error
	AppendMessages(ctx context.Context, userID *int64, sessionID string, messages []ChatMessage, preview string, model string) error
	AppendMessagesOnce(ctx context.Context, userID *int64, sessionID string, messages []ChatMessage, preview string, model string) error
	UpdateSummary(ctx context.Context, userID *int64, sessionID string, summary string, summarizedCount int) error
}

// ChatSummaryCommit holds the expected checkpoint and source boundary for a summary write.
type ChatSummaryCommit struct {
	PreviousSummary string
	PreviousCount   int
	LastCoveredID   string
	Summary         string
	Count           int
}

// ChatSummaryCommitter conditionally saves a summary and its covered message count.
type ChatSummaryCommitter interface {
	CommitSummary(context.Context, *int64, string, ChatSummaryCommit) error
}
