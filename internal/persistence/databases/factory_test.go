package databases

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

func TestResolveBackends(t *testing.T) {
	t.Parallel()
	const dsn = "postgres://user:secret@db.invalid/manifold"
	all := func(name string) backends {
		return backends{defaults: name, search: name, vector: name, graph: name, chat: name}
	}
	everything := []string{"agents, projects, schedules, settings, trust budgets and constitution versions", "conversations", "search index", "embeddings", "knowledge graph"}
	tests := []struct {
		name   string
		cfg    config.DBConfig
		want   backends
		legacy []string
	}{
		{name: "nothing configured", want: all("sqlite")},
		{name: "explicit sqlite ignores an address", cfg: config.DBConfig{Backend: " SQLite ", DefaultDSN: dsn}, want: all("sqlite")},
		{name: "auto without an address", cfg: config.DBConfig{Backend: "auto"}, want: all("sqlite")},
		{name: "memory", cfg: config.DBConfig{Backend: "memory"}, want: all("memory")},
		{name: "disabled", cfg: config.DBConfig{Backend: "disabled"}, want: all("none")},
		{
			name: "a family overrides the default",
			cfg:  config.DBConfig{Backend: "memory", Search: config.SearchConfig{Backend: "none"}, Chat: config.ChatConfig{Backend: "sqlite"}},
			want: backends{defaults: "memory", search: "none", vector: "memory", graph: "memory", chat: "sqlite"},
		},
		{name: "an address alone selects the service", cfg: config.DBConfig{DefaultDSN: dsn}, legacy: everything},
		{name: "explicit postgres", cfg: config.DBConfig{Backend: "postgres"}, legacy: everything},
		{name: "auto with an address", cfg: config.DBConfig{Backend: "auto", DefaultDSN: dsn}, legacy: everything},
		{
			name:   "auto family inherits the address",
			cfg:    config.DBConfig{Backend: "sqlite", DefaultDSN: dsn, Graph: config.GraphConfig{Backend: "auto"}},
			legacy: []string{"knowledge graph"},
		},
		{
			name:   "one family in a service",
			cfg:    config.DBConfig{Vector: config.VectorConfig{Backend: "qdrant", DSN: "http://qdrant.invalid"}},
			legacy: []string{"embeddings"},
		},
		{
			name:   "memory never covered the default stores of an address",
			cfg:    config.DBConfig{Backend: "memory", DefaultDSN: dsn},
			legacy: []string{"agents, projects, schedules, settings, trust budgets and constitution versions"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := resolveBackends(test.cfg)
			assert.Equal(t, err, CheckStorage(test.cfg))
			if test.legacy != nil {
				var legacy *LegacyStorageError
				require.ErrorAs(t, err, &legacy)
				assert.Equal(t, test.legacy, legacy.Families)
				assert.NotContains(t, err.Error(), "secret")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestNewManagerLeavesLegacyProfileAlone(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "new", "manifold.db")

	_, err := NewManager(t.Context(), config.DBConfig{
		Vector: config.VectorConfig{Backend: "pgvector"},
		SQLite: config.SQLiteConfig{Path: path},
	})

	var legacy *LegacyStorageError
	require.ErrorAs(t, err, &legacy)
	assert.NoDirExists(t, filepath.Dir(path), "a replacement database must not appear")
}

func TestNewManagerClosesDatabaseOnFailure(t *testing.T) {
	conflict := func(name string) func(*testing.T, *sql.DB) {
		return func(t *testing.T, db *sql.DB) {
			_, err := db.Exec(`CREATE VIEW ` + name + ` AS SELECT 1 AS unrelated`)
			require.NoError(t, err)
		}
	}
	tests := []struct {
		name    string
		key     string
		cfg     config.DBConfig
		prepare func(*testing.T, *sql.DB)
		want    string
	}{
		{name: "chat", prepare: conflict("chat_sessions"), want: "init chat store"},
		{name: "playground", prepare: conflict("playground_prompts"), want: "init playground store"},
		{name: "credentials", key: "not a key", want: "MANIFOLD_SECRETS_KEY"},
		{name: "last store", prepare: conflict("artifact_records"), want: "init artifact store"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			key := test.key
			if key == "" {
				key = testSecretsKey(t)
			}
			t.Setenv("MANIFOLD_SECRETS_KEY", key)
			test.cfg.SQLite.Path = filepath.Join(t.TempDir(), "manifold.db")
			var opened *sql.DB

			rec := signalstest.New(t, nil)
			launch := signals.NewLaunch(rec, time.Time{})
			m, err := newManager(launch.Context(t.Context()), test.cfg, func(ctx context.Context, cfg config.SQLiteConfig) (*sql.DB, error) {
				db, err := openSQLite(ctx, cfg)
				require.NoError(t, err)
				if test.prepare != nil {
					test.prepare(t, db)
				}
				opened = db
				return db, nil
			})

			require.ErrorContains(t, err, test.want)
			phases := signalstest.Of[signals.LaunchPhaseEnded](rec)
			require.Len(t, phases, 2)
			require.Equal(t, signals.OutcomeSuccess, phases[0].Outcome)
			require.Equal(t, signals.PhaseMigrations, phases[1].Phase)
			require.Equal(t, signals.OutcomeFailed, phases[1].Outcome)
			assert.Equal(t, Manager{}, m)
			require.NotNil(t, opened)
			assert.ErrorContains(t, opened.Ping(), "database is closed")
		})
	}
}

func TestManagerOwnsDatabaseUntilClosed(t *testing.T) {
	t.Setenv("MANIFOLD_SECRETS_KEY", testSecretsKey(t))
	m, err := NewManager(t.Context(), config.DBConfig{SQLite: config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "manifold.db")}})
	require.NoError(t, err)

	m.Playground.Close()
	require.NoError(t, m.SQLite.Ping(), "a store must not close the database it shares")

	m.Close()
	assert.ErrorContains(t, m.SQLite.Ping(), "database is closed")
	assert.NotPanics(t, m.Close)
	assert.NotPanics(t, Manager{}.Close)
}

func TestDesktopStoragePreflight(t *testing.T) {
	t.Parallel()
	require.NoError(t, CheckDesktopStorage(config.DBConfig{}))
	require.NoError(t, CheckDesktopStorage(config.DBConfig{Backend: "sqlite", Chat: config.ChatConfig{DSN: " "}}))
	var legacy *LegacyStorageError
	require.ErrorAs(t, CheckDesktopStorage(config.DBConfig{Backend: "sqlite", Graph: config.GraphConfig{DSN: "private"}, Chat: config.ChatConfig{Backend: "postgresql"}}), &legacy)
	require.Equal(t, []string{"conversations", "knowledge graph"}, legacy.Families)
	require.NotContains(t, legacy.Error(), "private")
}
