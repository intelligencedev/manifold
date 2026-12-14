package databases

import (
	"path/filepath"
	"testing"

	"manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/require"
)

func TestWorkflowStartupPreservesLegacyData(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "desktop.db")
	for pass := range 2 {
		db, err := sqlite.Open(ctx, sqlite.Config{Path: path})
		require.NoError(t, err)
		if pass == 0 {
			_, err = db.ExecContext(ctx, `CREATE TABLE flow_v2_workflows (id TEXT PRIMARY KEY, payload BLOB);
 INSERT INTO flow_v2_workflows VALUES('retired',x'0001FF');
 CREATE INDEX legacy_workflow ON flow_v2_workflows(id);`)
			require.NoError(t, err)
		}
		store := NewSQLiteWarppStore(db)
		require.NoError(t, store.Init(ctx))
		var saved []byte
		require.NoError(t, db.QueryRowContext(ctx, "SELECT payload FROM flow_v2_workflows INDEXED BY legacy_workflow WHERE id='retired'").Scan(&saved))
		require.Equal(t, []byte{0, 1, 255}, saved)
		records, err := store.ListWorkflows(ctx, 0)
		require.NoError(t, err)
		require.Empty(t, records)
		require.NoError(t, db.Close())
	}
}
