package databases

import (
	"context"
	"database/sql"
	"fmt"

	"manifold/internal/config"
	"manifold/internal/durable"
	sqlitep "manifold/internal/persistence/sqlite"
	"manifold/internal/signals"
)

// NewManager opens the local database and builds every store on it. The
// returned Manager owns the database until Close; a failure closes it here. A
// profile that keeps data in a retired service gets a *LegacyStorageError and
// nothing is opened or created.
func NewManager(ctx context.Context, cfg config.DBConfig) (Manager, error) {
	return newManager(ctx, cfg, openSQLite)
}

type sqliteOpener func(context.Context, config.SQLiteConfig) (*sql.DB, error)

func newManager(ctx context.Context, cfg config.DBConfig, open sqliteOpener) (Manager, error) {
	finishOpen := signals.StartLaunchPhase(ctx, signals.PhaseLocalDatabase)
	selected, err := resolveBackends(cfg)
	if err != nil {
		finishOpen(signals.ErrStorageUnavailable)
		return Manager{}, err
	}
	var db *sql.DB
	if selected.needsSQLite() {
		if db, err = open(ctx, cfg.SQLite); err != nil {
			finishOpen(signals.ErrStorageUnavailable)
			return Manager{}, err
		}
	}
	finishOpen("")
	finishStores := signals.StartLaunchPhase(ctx, signals.PhaseMigrations)
	m, err := buildStores(ctx, cfg, selected, db)
	if err != nil {
		finishStores(signals.ErrStorageUnavailable)
		Manager{SQLite: db}.Close()
		return Manager{}, err
	}
	finishStores("")
	return m, nil
}

// buildStores borrows db; its caller closes it.
func buildStores(ctx context.Context, cfg config.DBConfig, selected backends, db *sql.DB) (Manager, error) {
	m := Manager{
		SQLite: db,
		Search: buildSearchStore(selected.search, db),
		Graph:  buildGraphStore(selected.graph, db),
	}
	var err error
	if m.Vector, err = buildVectorStore(selected.vector, cfg, db); err != nil {
		return Manager{}, err
	}
	if err := buildChatStores(ctx, &m, selected.chat, db); err != nil {
		return Manager{}, err
	}
	if selected.defaults != backendSQLite {
		buildMemoryStores(&m)
	} else if err := buildSQLiteStores(ctx, &m, cfg, db); err != nil {
		return Manager{}, err
	}
	if err := initDefaultStores(ctx, m); err != nil {
		return Manager{}, err
	}
	return m, nil
}

func buildSearchStore(backend string, db *sql.DB) FullTextSearch {
	switch backend {
	case backendSQLite:
		return NewSQLiteSearch(db)
	case backendNone:
		return noopSearch{}
	default:
		return NewMemorySearch()
	}
}

func buildVectorStore(backend string, cfg config.DBConfig, db *sql.DB) (VectorStore, error) {
	switch backend {
	case backendSQLite:
		return NewSQLiteVector(db, cfg.Vector, cfg.SQLite.Vector)
	case backendNone:
		return noopVector{}, nil
	default:
		return NewMemoryVector(), nil
	}
}

func buildGraphStore(backend string, db *sql.DB) GraphDB {
	switch backend {
	case backendSQLite:
		return NewSQLiteGraph(db)
	case backendNone:
		return noopGraph{}
	default:
		return NewMemoryGraph()
	}
}

// buildChatStores keeps chat in memory when it is disabled: a running
// conversation still needs its messages.
func buildChatStores(ctx context.Context, m *Manager, backend string, db *sql.DB) error {
	if backend == backendSQLite {
		m.Chat = NewSQLiteChatStore(db)
		m.SpecialistActivity = NewSQLiteSpecialistActivityStore(db)
		m.LLMRequests = NewSQLiteLLMRequestStore(db, m.Chat)
	} else {
		m.Chat = newMemoryChatStore()
		m.SpecialistActivity = NewMemorySpecialistActivityStore()
		m.LLMRequests = NewMemoryLLMRequestStore(m.Chat)
	}
	return initStores(ctx, []namedStore{
		{"chat store", m.Chat},
		{"specialist activity store", m.SpecialistActivity},
		{"llm request store", m.LLMRequests},
	})
}

func buildSQLiteStores(ctx context.Context, m *Manager, cfg config.DBConfig, db *sql.DB) error {
	m.EvolvingMemory = NewSQLiteEvolvingMemoryStoreWithDimensions(db, cfg.Vector.Dimensions)
	if store, ok := m.EvolvingMemory.(storeInitializer); ok {
		if err := initStores(ctx, []namedStore{{"evolving memory store", store}}); err != nil {
			return err
		}
	}
	playground, err := NewSQLitePlaygroundStore(ctx, db)
	if err != nil {
		return fmt.Errorf("init playground store: %w", err)
	}
	m.Playground = playground

	codec, err := databaseSecretCodec(nil)
	if err != nil {
		return err
	}
	m.Warpp = NewSQLiteWarppStore(db)
	m.Durable = durable.NewSQLiteStore(db)
	m.Specialists = NewSQLiteSpecialistsStoreWithCodec(db, codec)
	m.SpecialistTeams = NewSQLiteSpecialistTeamsStore(db)
	m.NamedSecrets = NewSQLiteNamedSecretsStoreWithCodec(db, codec)
	m.MCP = NewSQLiteMCPStoreWithCodec(db, codec)
	m.Projects = NewSQLiteProjectsStore(db)
	m.UserPreferences = NewSQLiteUserPreferencesStore(db)
	m.CommandPolicy = NewSQLiteCommandPolicyStore(db)
	m.Pulse = NewSQLitePulseStore(db)
	m.Transit = NewSQLiteTransitStore(db)
	m.Belief = NewSQLiteBeliefStore(db)
	m.Decision = NewSQLiteDecisionStore(db)
	m.Artifact = NewSQLiteArtifactStore(db)
	return nil
}

// buildMemoryStores leaves EvolvingMemory and Playground nil: both exist only
// with a database.
func buildMemoryStores(m *Manager) {
	m.Warpp = NewMemoryWarppStore()
	m.Durable = durable.NewMemoryStore()
	m.Specialists = NewMemorySpecialistsStore()
	m.SpecialistTeams = NewMemorySpecialistTeamsStore()
	m.NamedSecrets = NewMemoryNamedSecretsStore()
	m.MCP = NewMemoryMCPStore()
	m.Projects = NewMemoryProjectsStore()
	m.UserPreferences = NewMemoryUserPreferencesStore()
	m.CommandPolicy = NewMemoryCommandPolicyStore()
	m.Pulse = NewMemoryPulseStore()
	m.Transit = NewMemoryTransitStore()
	m.Belief = NewMemoryBeliefStore()
	m.Decision = NewMemoryDecisionStore()
	m.Artifact = NewMemoryArtifactStore()
}

func initDefaultStores(ctx context.Context, m Manager) error {
	return initStores(ctx, []namedStore{
		{"warpp store", m.Warpp},
		{"durable store", m.Durable},
		{"specialists store", m.Specialists},
		{"specialist teams store", m.SpecialistTeams},
		{"named secrets store", m.NamedSecrets},
		{"mcp store", m.MCP},
		{"projects store", m.Projects},
		{"user preferences store", m.UserPreferences},
		{"command policy store", m.CommandPolicy},
		{"pulse store", m.Pulse},
		{"transit store", m.Transit},
		{"belief store", m.Belief},
		{"decision store", m.Decision},
		{"artifact store", m.Artifact},
	})
}

type storeInitializer interface{ Init(context.Context) error }

type namedStore struct {
	name  string
	store storeInitializer
}

func initStores(ctx context.Context, stores []namedStore) error {
	for _, item := range stores {
		if err := item.store.Init(ctx); err != nil {
			return fmt.Errorf("init %s: %w", item.name, err)
		}
	}
	return nil
}

func openSQLite(ctx context.Context, cfg config.SQLiteConfig) (*sql.DB, error) {
	db, err := sqlitep.Open(ctx, sqlitep.Config{
		Path:          cfg.Path,
		BusyTimeoutMs: cfg.BusyTimeoutMs,
		WAL:           cfg.WAL,
		MaxOpenConns:  cfg.MaxOpenConns,
	})
	if err != nil {
		return nil, fmt.Errorf("connect sqlite: %w", err)
	}
	return db, nil
}

// no-op backends for "none" configuration
type noopSearch struct{}

func (noopSearch) Index(context.Context, string, string, map[string]string) error { return nil }
func (noopSearch) Remove(context.Context, string) error                           { return nil }
func (noopSearch) Search(context.Context, string, int) ([]SearchResult, error)    { return nil, nil }
func (noopSearch) GetByID(context.Context, string) (SearchResult, bool, error) {
	return SearchResult{}, false, nil
}

type noopVector struct{}

func (noopVector) Upsert(context.Context, string, []float32, map[string]string) error { return nil }
func (noopVector) Delete(context.Context, string) error                               { return nil }
func (noopVector) SimilaritySearch(context.Context, []float32, int, map[string]string) ([]VectorResult, error) {
	return nil, nil
}

type noopGraph struct{}

func (noopGraph) UpsertNode(context.Context, string, []string, map[string]any) error { return nil }
func (noopGraph) UpsertEdge(context.Context, string, string, string, map[string]any) error {
	return nil
}
func (noopGraph) Neighbors(context.Context, string, string) ([]string, error) { return nil, nil }
func (noopGraph) GetNode(context.Context, string) (Node, bool)                { return Node{}, false }
func (noopGraph) TypedUpsertEdge(context.Context, string, string, string, string, map[string]any) error {
	return nil
}
func (noopGraph) TypedNeighbors(context.Context, string, string, string) ([]string, error) {
	return nil, nil
}
