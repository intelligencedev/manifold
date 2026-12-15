package databases

import (
	"encoding/json"
	"errors"
	"fmt"
	"manifold/internal/agent/memory"
	"strings"
	"time"

	"github.com/google/uuid"
)

func normalizeMemorySessionID(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "default"
	}
	return sessionID
}

type storedMemoryEntry struct {
	ProjectID          string
	ID                 uuid.UUID
	Input              string
	Output             string
	Feedback           string
	Summary            string
	RawTrace           string
	Embedding          []byte
	EmbeddingVector    string
	Metadata           []byte
	StructuredFeedback []byte
	MemoryType         string
	StrategyCard       string
	Scope              string
	ExpiresAt          *time.Time
	AccessCount        int
	LastAccessedAt     time.Time
	RelevanceScore     float64
	CreatedAt          time.Time
}

func encodeStoredMemoryEntry(entry *memory.MemoryEntry) (storedMemoryEntry, error) {
	if entry == nil {
		return storedMemoryEntry{}, errors.New("memory entry cannot be nil")
	}

	metadataBytes, err := json.Marshal(entry.Metadata)
	if err != nil {
		return storedMemoryEntry{}, fmt.Errorf("marshal metadata: %w", err)
	}
	embeddingBytes, err := json.Marshal(entry.Embedding)
	if err != nil {
		return storedMemoryEntry{}, fmt.Errorf("marshal embedding: %w", err)
	}

	var structuredFeedbackBytes []byte
	if entry.StructuredFeedback != nil {
		structuredFeedbackBytes, err = json.Marshal(entry.StructuredFeedback)
		if err != nil {
			return storedMemoryEntry{}, fmt.Errorf("marshal structured feedback: %w", err)
		}
	}

	lastAccessedAt := entry.LastAccessedAt
	if lastAccessedAt.IsZero() {
		lastAccessedAt = entry.CreatedAt
	}
	createdAt := entry.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	id := strings.TrimSpace(entry.ID)
	if id == "" {
		id = uuid.NewString()
	}
	parsedID, err := uuid.Parse(id)
	if err != nil {
		return storedMemoryEntry{}, fmt.Errorf("parse memory id: %w", err)
	}

	embeddingVector := ""
	if len(entry.Embedding) > 0 {
		embeddingVector = toVectorLiteral(entry.Embedding)
	}

	scope := string(entry.Scope)
	if strings.TrimSpace(scope) == "" {
		scope = string(memory.MemoryScopeSession)
	}

	// SQLite orders and expires memories by comparing this text, so every row
	// must carry the same zone.
	var expiresAt *time.Time
	if entry.ExpiresAt != nil {
		utc := entry.ExpiresAt.UTC()
		expiresAt = &utc
	}

	return storedMemoryEntry{
		ProjectID:          entry.SourceProject(),
		ID:                 parsedID,
		Input:              entry.Input,
		Output:             entry.Output,
		Feedback:           entry.Feedback,
		Summary:            entry.Summary,
		RawTrace:           entry.RawTrace,
		Embedding:          embeddingBytes,
		EmbeddingVector:    embeddingVector,
		Metadata:           metadataBytes,
		StructuredFeedback: structuredFeedbackBytes,
		MemoryType:         string(entry.MemoryType),
		StrategyCard:       entry.StrategyCard,
		Scope:              scope,
		ExpiresAt:          expiresAt,
		AccessCount:        entry.AccessCount,
		LastAccessedAt:     lastAccessedAt.UTC(),
		RelevanceScore:     entry.RelevanceScore,
		CreatedAt:          createdAt.UTC(),
	}, nil
}

func prepareStoredMemoryEntries(entries []*memory.MemoryEntry) ([]storedMemoryEntry, []uuid.UUID, error) {
	records := make([]storedMemoryEntry, 0, len(entries))
	activeIDs := make([]uuid.UUID, 0, len(entries))
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		record, err := encodeStoredMemoryEntry(entry)
		if err != nil {
			return nil, nil, err
		}
		records = append(records, record)
		activeIDs = append(activeIDs, record.ID)
	}
	return records, activeIDs, nil
}

func decodeStoredMemoryEntry(record storedMemoryEntry) (*memory.MemoryEntry, error) {
	var embedding []float32
	if len(record.Embedding) > 0 {
		if err := json.Unmarshal(record.Embedding, &embedding); err != nil {
			return nil, fmt.Errorf("unmarshal embedding: %w", err)
		}
	}

	metadata := map[string]any{}
	if len(record.Metadata) > 0 {
		if err := json.Unmarshal(record.Metadata, &metadata); err != nil {
			return nil, fmt.Errorf("unmarshal metadata: %w", err)
		}
	}

	var structuredFeedback *memory.StructuredFeedback
	if len(record.StructuredFeedback) > 0 && string(record.StructuredFeedback) != "null" {
		structuredFeedback = &memory.StructuredFeedback{}
		if err := json.Unmarshal(record.StructuredFeedback, structuredFeedback); err != nil {
			return nil, fmt.Errorf("unmarshal structured feedback: %w", err)
		}
	}
	scope := memory.MemoryScope(record.Scope)
	if scope == "" {
		scope = memory.MemoryScopeSession
	}

	return &memory.MemoryEntry{
		ID:                 record.ID.String(),
		Input:              record.Input,
		Output:             record.Output,
		Feedback:           record.Feedback,
		Summary:            record.Summary,
		RawTrace:           record.RawTrace,
		Embedding:          embedding,
		Metadata:           metadata,
		StructuredFeedback: structuredFeedback,
		MemoryType:         memory.MemoryType(record.MemoryType),
		StrategyCard:       record.StrategyCard,
		Scope:              scope,
		ExpiresAt:          record.ExpiresAt,
		AccessCount:        record.AccessCount,
		LastAccessedAt:     record.LastAccessedAt,
		RelevanceScore:     record.RelevanceScore,
		CreatedAt:          record.CreatedAt,
	}, nil
}
