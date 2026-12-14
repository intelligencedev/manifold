package databases

import (
	"context"
	"database/sql"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/artifact"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/decision"
	"manifold/internal/durable"
	"manifold/internal/persistence"
	"manifold/internal/transit"
)

// SearchResult represents a single hit from the full-text search backend.
type SearchResult struct {
	ID      string
	Score   float64
	Snippet string
	// Text may contain the full document text when available.
	Text     string `json:"text,omitempty"`
	Metadata map[string]string
}

// FullTextSearch defines the minimum interface for a pluggable FTS backend.
type FullTextSearch interface {
	Index(ctx context.Context, id string, text string, metadata map[string]string) error
	Remove(ctx context.Context, id string) error
	Search(ctx context.Context, query string, limit int) ([]SearchResult, error)
	// GetByID returns a document by its exact ID if present.
	GetByID(ctx context.Context, id string) (SearchResult, bool, error)
}

// VectorResult represents a single nearest neighbor lookup result.
type VectorResult struct {
	ID       string
	Score    float64 // Higher is closer by default
	Metadata map[string]string
}

// VectorStore defines the minimum interface for a pluggable vector store.
type VectorStore interface {
	Upsert(ctx context.Context, id string, vector []float32, metadata map[string]string) error
	Delete(ctx context.Context, id string) error
	SimilaritySearch(ctx context.Context, vector []float32, k int, filter map[string]string) ([]VectorResult, error)
}

// Node is a minimal in-memory representation of a graph node.
type Node struct {
	ID     string
	Labels []string
	Props  map[string]any
}

// GraphDB defines a portable interface for minimal graph operations.
type GraphDB interface {
	UpsertNode(ctx context.Context, id string, labels []string, props map[string]any) error
	UpsertEdge(ctx context.Context, srcID, rel, dstID string, props map[string]any) error
	Neighbors(ctx context.Context, id string, rel string) ([]string, error)
	GetNode(ctx context.Context, id string) (Node, bool)
}

// Manager holds the stores resolved from configuration. SQLite is nil when no
// store needs a database.
type Manager struct {
	SQLite             *sql.DB
	Search             FullTextSearch
	Vector             VectorStore
	Graph              GraphDB
	Chat               persistence.ChatStore
	SpecialistActivity persistence.SpecialistActivityStore
	LLMRequests        persistence.LLMRequestStore
	Specialists        persistence.SpecialistsStore
	SpecialistTeams    persistence.SpecialistTeamsStore
	NamedSecrets       persistence.NamedSecretsStore
	EvolvingMemory     memory.EvolvingMemoryStore
	Playground         *PlaygroundStore
	Warpp              persistence.WarppWorkflowStore
	Durable            durable.Store
	MCP                persistence.MCPStore
	Projects           persistence.ProjectsStore
	UserPreferences    persistence.UserPreferencesStore
	CommandPolicy      persistence.CommandPolicyStore
	Pulse              persistence.PulseStore
	Transit            transit.Store
	Belief             belief.Store
	Decision           decision.Store
	Artifact           artifact.Store
}

// Close closes the database every store shares. Stores only borrow it, so they
// must be idle by now. Closing twice is harmless.
func (m Manager) Close() {
	if m.SQLite != nil {
		_ = m.SQLite.Close()
		// Canceling a BeginTx context can hand rollback to database/sql.
		// DB.Close prevents new borrows but returns before that goroutine
		// releases its connection. There is no pool-drained notification.
		// Only signal a reusable profile once the last driver close returns.
		for m.SQLite.Stats().OpenConnections != 0 {
			time.Sleep(time.Millisecond)
		}
	}
}
