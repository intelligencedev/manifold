package memory

import (
	"context"
	"sync"
	"time"

	"manifold/internal/agent/prompts"
	"manifold/internal/llm"
	"manifold/internal/persistence"
)

const (
	defaultReserveBuffer  = 25000
	maxSummarizeChunkSize = 4096
	compactionSummaryType = "compaction"
)

const compactionContinuationRule = "When continuing from prior context (including compacted context), do not restate prior final answers unless the user asks. Only provide new information, the next steps, or the requested delta."

// dualSummary stores both compaction (OpenAI-specific) and plain text summaries.
// This allows sessions to switch between OpenAI and non-OpenAI models seamlessly.
type dualSummary struct {
	Compaction string `json:"compaction,omitempty"` // OpenAI Responses API compaction (encrypted)
	Plain      string `json:"plain,omitempty"`      // Plain text summary for non-OpenAI models
}

// SummaryResult contains metadata about summarization that occurred during BuildContext.
// Callers can use this to notify users (e.g., via SSE events) when summarization happens.
type SummaryResult struct {
	// Triggered is true if summarization occurred during this BuildContext call.
	Triggered bool
	// Committed reports that the new summary and cursor were saved.
	Committed            bool
	EstimatedTokensAfter int
	// EstimatedTokens is the estimated token count that triggered summarization.
	EstimatedTokens int
	// TokenBudget is the available token budget.
	TokenBudget int
	// ContextWindowTokens is the effective context window used for the summary decision.
	ContextWindowTokens int
	// ReserveBufferTokens is the output/reasoning reserve subtracted from the context window.
	ReserveBufferTokens int
	// MessageCount is the total number of messages before summarization.
	MessageCount int
	// SummarizedCount is the number of messages that were summarized.
	SummarizedCount int
}

// CompactSessionResult is the outcome of a manual /compact request.
// Mode is "native+plain" when Responses-API compaction ran alongside the plain
// text summary path, or "plain" when only the summary model was used.
type CompactSessionResult struct {
	Triggered               bool   `json:"triggered"`
	Mode                    string `json:"mode"`
	CompactionSupported     bool   `json:"compactionSupported"`
	NothingToCompact        bool   `json:"nothingToCompact,omitempty"`
	MessageCount            int    `json:"messageCount"`
	PreviousSummarizedCount int    `json:"previousSummarizedCount"`
	SummarizedCount         int    `json:"summarizedCount"`
	EstimatedTokens         int    `json:"estimatedTokens,omitempty"`
	TokenBudget             int    `json:"tokenBudget,omitempty"`
	ContextWindowTokens     int    `json:"contextWindowTokens,omitempty"`
	ReserveBufferTokens     int    `json:"reserveBufferTokens,omitempty"`
	SummaryPreview          string `json:"summaryPreview,omitempty"`
}

// SummaryPolicy describes the resolved budgeting inputs for a single target
// dispatch. The target context window tracks the active orchestrator/
// specialist/team model, while the plain-text summary context window tracks the
// dedicated summary model used for plain fallback summaries.
type SummaryPolicy struct {
	TargetContextWindowTokens    int
	PlainTextContextWindowTokens int
	OverheadTokens               int
	InputTokenCeiling            int
	PostCompactionPercent        int
}

// Config tunes how chat history should be summarized before being sent to the LLM.
// All summarization is now token-based using a reserve buffer pattern.
type Config struct {
	SummaryInstructions prompts.SummaryInstructions `yaml:"-" json:"-"`
	Enabled             bool                        `yaml:"enabled" json:"enabled"`

	// ReserveBufferTokens reserves tokens for output (including reasoning tokens
	// for reasoning models). OpenAI recommends ~25,000 for reasoning models.
	ReserveBufferTokens          int `yaml:"reserveBufferTokens" json:"reserveBufferTokens"`
	MinKeepLastMessages          int `yaml:"minKeepLastMessages" json:"minKeepLastMessages"`
	MaxKeepLastMessages          int `yaml:"maxKeepLastMessages" json:"maxKeepLastMessages"`
	MaxSummaryChunkTokens        int `yaml:"maxSummaryChunkTokens" json:"maxSummaryChunkTokens"`
	CallTimeoutSeconds           int `yaml:"callTimeoutSeconds" json:"callTimeoutSeconds"`
	PlainTextContextWindowTokens int `yaml:"plainTextContextWindowTokens" json:"plainTextContextWindowTokens"`
	// ContextWindowTokens can be pre-computed by the caller; if 0, ContextSize
	// is used as a fallback.
	ContextWindowTokens int `yaml:"contextWindowTokens" json:"contextWindowTokens"`

	SummaryModel string `yaml:"summaryModel" json:"summaryModel"`
}

// summaryStore supplies history and the legacy write path. Stores that
// implement persistence.ChatSummaryCommitter also fence concurrent updates.
type summaryStore interface {
	GetSession(ctx context.Context, userID *int64, id string) (persistence.ChatSession, error)
	ListMessages(ctx context.Context, userID *int64, sessionID string, limit int) ([]persistence.ChatMessage, error)
	UpdateSummary(ctx context.Context, userID *int64, sessionID, summary string, summarizedCount int) error
}

// Manager coordinates persistence-backed chat memory with rolling summaries so that
// orchestrator runs reuse prior turns without resending the full transcript.
type Manager struct {
	summaryInstructions prompts.SummaryInstructions
	store               summaryStore
	summary             llm.Provider
	summaryModel        string
	summaryTokenizer    llm.Tokenizer

	enabled bool

	// Token-based summarization fields
	reserveBufferTokens          int
	minKeepLastMessages          int
	maxKeepLastMessages          int
	maxSummaryChunkTokens        int
	summaryCallTimeout           time.Duration
	plainTextContextWindowTokens int
	contextWindowTokens          int
	compactionUnavailable        sync.Map
}

// ContextWindowTokens returns the approximate context window size (in tokens)
// used for token budgeting.
func (m *Manager) ContextWindowTokens() int { return m.contextWindowTokens }

// ReserveBufferTokens returns the reserve buffer for output tokens.
func (m *Manager) ReserveBufferTokens() int { return m.reserveBufferTokens }

// MinKeepLastMessages returns the minimum number of tail messages preserved
// in raw form when summarizing.
func (m *Manager) MinKeepLastMessages() int { return m.minKeepLastMessages }

// MaxSummaryChunkTokens returns the maximum token budget used when building
// summary chunks.
func (m *Manager) MaxSummaryChunkTokens() int { return m.maxSummaryChunkTokens }

// PlainTextContextWindowTokens returns the approximate context window used for
// plain-text summary budgeting.
func (m *Manager) PlainTextContextWindowTokens() int { return m.plainTextContextWindowTokens }

// NewManager returns a chat memory manager.
