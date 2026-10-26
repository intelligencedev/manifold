package sqlite

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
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
