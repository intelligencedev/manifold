package memory

import (
	"manifold/internal/llm"
	"manifold/internal/persistence"
	"time"
)

func NewManager(store persistence.ChatStore, provider llm.Provider, cfg Config) *Manager {
	m := &Manager{
		summaryInstructions:          cfg.SummaryInstructions,
		store:                        store,
		summary:                      provider,
		summaryModel:                 cfg.SummaryModel,
		enabled:                      cfg.Enabled && provider != nil,
		reserveBufferTokens:          cfg.ReserveBufferTokens,
		minKeepLastMessages:          cfg.MinKeepLastMessages,
		maxKeepLastMessages:          cfg.MaxKeepLastMessages,
		maxSummaryChunkTokens:        cfg.MaxSummaryChunkTokens,
		summaryCallTimeout:           time.Duration(cfg.CallTimeoutSeconds) * time.Second,
		plainTextContextWindowTokens: cfg.PlainTextContextWindowTokens,
		contextWindowTokens:          cfg.ContextWindowTokens,
	}
	if tokenizable, ok := provider.(interface {
		Tokenizer(*llm.TokenCache) llm.Tokenizer
	}); ok {
		m.summaryTokenizer = tokenizable.Tokenizer(nil)
	}
	if m.reserveBufferTokens <= 0 {
		m.reserveBufferTokens = defaultReserveBuffer
	}
	if m.minKeepLastMessages <= 0 {
		m.minKeepLastMessages = 4
	}
	if m.maxSummaryChunkTokens <= 0 {
		m.maxSummaryChunkTokens = maxSummarizeChunkSize
	}
	if m.summaryCallTimeout <= 0 {
		m.summaryCallTimeout = 120 * time.Second
	}
	if m.plainTextContextWindowTokens <= 0 && cfg.SummaryModel != "" {
		if size, _ := llm.ContextSize(cfg.SummaryModel); size > 0 {
			m.plainTextContextWindowTokens = size
		}
	}
	return m
}
