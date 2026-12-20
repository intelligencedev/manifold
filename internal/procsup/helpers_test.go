package procsup

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"database/sql"
	"manifold/internal/persistence/sqlite"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(context.Background(), sqlite.Config{Path: filepath.Join(t.TempDir(), "p.db"), WAL: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = sqlite.RunMigration(t.Context(), db, "children", Migrate); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func count(t *testing.T, db *sql.DB) int {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM child_processes`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
