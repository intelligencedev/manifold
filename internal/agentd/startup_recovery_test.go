package agentd

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"testing"

	"manifold/internal/config"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/require"
)

func launchFixture(t *testing.T) config.Config {
	t.Helper()
	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("MANIFOLD_SECRETS_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv(config.EnvConfigPath, filepath.Join(home, "missing.yaml"))
	cfg, err := config.Load()
	require.NoError(t, err)
	cfg.Workdir = home
	cfg.Databases.SQLite.Path = filepath.Join(home, ".manifold", "manifold.db")
	return cfg
}

func TestLateStartupRecovery(t *testing.T) {
	for _, tc := range []struct{ name, setup, repair, want string }{
		{"specialists", "CREATE VIEW specialists AS SELECT 1 AS unrelated", "DROP VIEW specialists", "init specialists store"},
		{"pulse", `CREATE TRIGGER reject_pulse BEFORE INSERT ON chat_sessions WHEN NEW.kind='pulse'
 BEGIN SELECT RAISE(ABORT,'blocked pulse'); END`, "DROP TRIGGER reject_pulse", "start pulse runtime"},
		{"shadow", "CREATE VIEW memory_shadow_jobs AS SELECT 1 AS unrelated", "DROP VIEW memory_shadow_jobs", "start shadow memory classification"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			cfg := launchFixture(t)
			cfg.EvolvingMemory.Enabled = true
			cfg.EvolvingMemory.ShadowWriteClassification = true
			if tc.name == "pulse" {
				mgr, err := databases.NewManager(ctx, cfg.Databases)
				require.NoError(t, err)
				mgr.Close()
			}
			path := cfg.Databases.SQLite.Path
			prepare := func(statement string) {
				t.Helper()
				db, err := sqlite.Open(ctx, sqlite.Config{Path: path})
				require.NoError(t, err)
				_, err = db.ExecContext(ctx, statement)
				require.NoError(t, db.Close())
				require.NoError(t, err)
			}
			prepare(tc.setup)
			for range 2 {
				attempt := cfg
				a, err := newApp(ctx, &attempt, nil, "", nil)
				if a != nil {
					a.close()
				}
				require.ErrorContains(t, err, tc.want)
				require.Nil(t, a)
				require.NoFileExists(t, path+"-wal")
			}
			prepare(tc.repair)
			child, cancel := context.WithCancel(ctx)
			defer cancel()
			a, err := newApp(child, &cfg, nil, "", nil)
			require.NoError(t, err)
			pulse := a.pulseRuntime.done
			shadow := a.shadowWrites.done
			cancel()
			a.close()
			for name, ch := range map[string]<-chan struct{}{"pulse": pulse, "shadow": shadow} {
				select {
				case <-ch:
				default:
					t.Errorf("%s not joined", name)
				}
			}
			require.Error(t, a.mgr.SQLite.PingContext(ctx))
			require.Zero(t, a.mgr.SQLite.Stats().OpenConnections)
			require.NoFileExists(t, path+"-wal")
		})
	}
}
