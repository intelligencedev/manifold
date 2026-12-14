package agentd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"manifold/internal/config"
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
