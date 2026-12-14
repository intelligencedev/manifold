package sqlite

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/stretchr/testify/require"
)

func TestDSNEncodesLocalFilePath(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"manifold.db", "with space.db", "hash#percent%.db"} {
		path := filepath.Join(t.TempDir(), name)
		got, err := url.Parse(dsn(path, 2500))
		if err != nil {
			t.Fatalf("parse dsn: %v", err)
		}
		if got.Scheme != "file" {
			t.Fatalf("dsn scheme = %q, want file", got.Scheme)
		}
		parsedPath := got.Path
		if got.Opaque != "" {
			// Drive-letter paths parse as opaque file URIs on Windows.
			parsedPath, err = url.PathUnescape(got.Opaque)
			if err != nil {
				t.Fatal(err)
			}
		}
		if parsedPath != filepath.ToSlash(path) {
			t.Fatalf("dsn path = %q, want %q", parsedPath, filepath.ToSlash(path))
		}
		if got.Fragment != "" {
			t.Fatalf("filename became URI fragment: %q", got.Fragment)
		}
		if got.Query().Get("_txlock") != "immediate" || got.Query().Get("_timefmt") != "rfc3339" {
			t.Fatalf("dsn query = %q", got.RawQuery)
		}
	}
}

func TestOpenPreservesFilenameCharacters(t *testing.T) {
	t.Parallel()
	names := []string{"with space.db", "hash#percent%.db"}
	if runtime.GOOS != "windows" {
		names = append(names, "question?mode=memory.db")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			db, err := Open(t.Context(), Config{Path: path})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			if _, err := db.ExecContext(t.Context(), `CREATE TABLE filename_check(value TEXT)`); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("database was not created at requested filename: %v", err)
			}
			reopened, err := Open(t.Context(), Config{Path: path})
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if _, err := reopened.ExecContext(t.Context(), `SELECT value FROM filename_check`); err != nil {
				t.Fatalf("reopen did not preserve database: %v", err)
			}
		})
	}
}

func TestOpenRelativeFilename(t *testing.T) {
	t.Chdir(t.TempDir())
	path := "relative #%.db"
	db, err := Open(t.Context(), Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("relative database path was not preserved: %v", err)
	}
}

func TestNormalizeConfigExpandsHomeAndDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := NormalizeConfig(Config{Path: "~/.manifold/test.db"})
	if err != nil {
		t.Fatalf("NormalizeConfig: %v", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	if cfg.Path != filepath.Join(home, ".manifold", "test.db") {
		t.Fatalf("unexpected path: %s", cfg.Path)
	}
	if cfg.BusyTimeoutMs != DefaultBusyTimeoutMs {
		t.Fatalf("expected default busy timeout, got %d", cfg.BusyTimeoutMs)
	}
	if cfg.MaxOpenConns != DefaultMaxOpenConns {
		t.Fatalf("expected default max open conns, got %d", cfg.MaxOpenConns)
	}
}

func TestRunMigrationRunsOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, Config{Path: filepath.Join(t.TempDir(), "migrations.db"), WAL: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	calls := 0
	migration := func(ctx context.Context, tx *sql.Tx) error {
		calls++
		_, err := tx.ExecContext(ctx, `CREATE TABLE migration_test(id INTEGER PRIMARY KEY)`)
		return err
	}
	if err := RunMigration(ctx, db, "001_test", migration); err != nil {
		t.Fatalf("RunMigration first: %v", err)
	}
	if err := RunMigration(ctx, db, "001_test", migration); err != nil {
		t.Fatalf("RunMigration second: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected migration to run once, got %d", calls)
	}
}

func TestMigrationRollsBackSchemaAndMarkerTogether(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := Open(ctx, Config{Path: profileCopy(t, true), WAL: true})
	require.NoError(t, err)
	defer db.Close()
	count := 0
	migration := func(ctx context.Context, tx *sql.Tx) error {
		count++
		_, err := tx.ExecContext(ctx, "CREATE TABLE drafts(id INTEGER PRIMARY KEY)")
		return err
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.Error(t, RunMigration(ctx, db, "  ", migration))
	require.ErrorIs(t, RunMigration(cancelled, db, "drafts", migration), context.Canceled)
	require.Zero(t, count)
	_, err = db.ExecContext(ctx, "CREATE TRIGGER block_marker BEFORE INSERT ON manifold_schema_migrations BEGIN SELECT RAISE(ABORT, 'marker failed'); END")
	require.NoError(t, err)
	require.ErrorContains(t, RunMigration(ctx, db, "drafts", migration), "marker failed")
	require.Equal(t, 1, count)
	_, err = db.ExecContext(ctx, "DROP TRIGGER block_marker")
	require.NoError(t, err)
	require.ErrorIs(t, RunMigration(ctx, db, "drafts", func(ctx context.Context, tx *sql.Tx) error {
		require.NoError(t, migration(ctx, tx))
		return context.Canceled
	}), context.Canceled)
	require.NoError(t, RunMigration(ctx, db, " drafts ", migration))
	require.NoError(t, RunMigration(ctx, db, "drafts", migration))
	require.Equal(t, 3, count)
	var markers int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM manifold_schema_migrations WHERE name='drafts'").Scan(&markers))
	require.Equal(t, 1, markers)
}

func TestVerifyReportsUnavailableCapabilities(t *testing.T) {
	t.Parallel()
	db, err := driver.Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	ctx := t.Context()
	require.ErrorContains(t, Verify(ctx, db), "Vec1")
	require.ErrorContains(t, RunMigration(ctx, db, "drafts", func(context.Context, *sql.Tx) error {
		t.Fatal("migration ran without a ledger")
		return nil
	}), "manifold_schema_migrations")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, Verify(cancelled, db), context.Canceled)
	require.ErrorIs(t, CheckContents(cancelled, db), context.Canceled)
}
