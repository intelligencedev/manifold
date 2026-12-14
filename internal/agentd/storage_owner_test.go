package agentd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"manifold/internal/config"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/require"
)

func TestDesktopRejectsSharedDatabaseBeforeStartup(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(config.EnvConfigPath, filepath.Join(home, "config.yaml"))
	dbpath := filepath.Join(home, ".manifold", "manifold.db")
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: dbpath})
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE TABLE browser_preferences(user_id INTEGER PRIMARY KEY, revision INTEGER NOT NULL, paused INTEGER NOT NULL, text_only INTEGER NOT NULL,no_edits INTEGER NOT NULL);
 INSERT INTO browser_preferences VALUES(0,7,1,1,1),(52,9,0,0,0);`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	before, err := os.ReadFile(dbpath)
	require.NoError(t, err)
	a, _, stop, err := initializeServerApp(t.Context(), ServerOptions{SingleUser: true, LoopbackOnly: true, RandomPort: true})
	if a != nil {
		a.close()
	}
	if stop != nil {
		require.NoError(t, stop(t.Context()))
	}
	require.ErrorContains(t, err, "another account")
	after, err := os.ReadFile(dbpath)
	require.NoError(t, err)
	require.True(t, bytes.Equal(before, after), "the profile must not be migrated")
	require.NoFileExists(t, config.DefaultSecretsKeyPath())
}

func TestDesktopRequiresMigrationBeforeProfileActivation(t *testing.T) {
	for _, tc := range []struct {
		name, settings string
		families       []string
	}{
		{"external conversations", "chat: {backend: postgres, dsn: private-secret}", []string{"conversations"}},
		{"forgotten vector address", "vector: {dsn: private-secret}", []string{"embeddings"}},
		{"legacy default service", "backend: pg, defaultDSN: private-secret", []string{"agents, projects, schedules, settings, trust budgets and constitution versions", "conversations", "search index", "embeddings", "knowledge graph"}},
		{"ambiguous default address", "backend: sqlite, defaultDSN: private-secret", []string{"agents, projects, schedules, settings, trust budgets and constitution versions"}},
		{"mixed", "graph: {backend: pg}, search: {dsn: private-secret}", []string{"search index", "knowledge graph"}},
		{"unrecognized backend", "chat: {backend: private-secret}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Chdir(home)
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			path := filepath.Join(home, "config.yaml")
			t.Setenv(config.EnvConfigPath, path)
			source := []byte("databases: {" + tc.settings + "}\n")
			require.NoError(t, os.WriteFile(path, source, 0600))
			// A damaged local file must not take precedence over the migration explanation.
			db := filepath.Join(home, ".manifold", "manifold.db")
			require.NoError(t, os.MkdirAll(filepath.Dir(db), 0700))
			require.NoError(t, os.WriteFile(db, []byte("unrelated"), 0600))
			a, _, stop, err := initializeServerApp(t.Context(), ServerOptions{SingleUser: true, LoopbackOnly: true, RandomPort: true})
			if a != nil {
				a.close()
			}
			if stop != nil {
				require.NoError(t, stop(t.Context()))
			}
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private-secret")
			if tc.families != nil {
				var legacy *databases.LegacyStorageError
				require.ErrorAs(t, err, &legacy)
				require.Equal(t, tc.families, legacy.Families)
			} else {
				require.ErrorContains(t, err, "unsupported chat backend")
			}
			for file, want := range map[string][]byte{path: source, db: []byte("unrelated")} {
				got, err := os.ReadFile(file)
				require.NoError(t, err)
				require.Equal(t, want, got)
			}
			require.NoFileExists(t, config.DefaultSecretsKeyPath())
			require.NoFileExists(t, db+"-wal")
			require.NoFileExists(t, db+"-shm")
		})
	}
}
