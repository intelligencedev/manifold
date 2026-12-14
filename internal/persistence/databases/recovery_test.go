package databases

import (
	"manifold/internal/agent/memory/artifact"
	"manifold/internal/persistence"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/secrets"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrepareRecovery(t *testing.T) {
	ctx := t.Context()
	db := openTestSQLite(t)
	key := testDatabaseSecretsCodec(t)
	var source string
	require.NoError(t, db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&source))
	store := NewSQLiteNamedSecretsStoreWithCodec(db, key)
	_, err := store.Upsert(ctx, 0, persistence.NamedSecret{Name: "secret-test"}, "marker-private")
	require.NoError(t, err)
	_, err = NewSQLiteSpecialistsStoreWithCodec(db, key).Upsert(ctx, 0, persistence.Specialist{Name: "test", APIKeySecret: "secret-test", Model: "model"})
	require.NoError(t, err)
	_, err = NewSQLiteMCPStoreWithCodec(db, key).Upsert(ctx, 0, persistence.MCPServer{Name: "test", Env: map[string]string{"KEY": "marker-private"}})
	require.NoError(t, err)
	_, err = NewSQLiteArtifactStore(db).UpsertArtifact(ctx, artifact.Artifact{Title: "test"})
	require.NoError(t, err)
	_, err = db.Exec("CREATE TABLE pulse_rooms(enabled INTEGER);INSERT INTO pulse_rooms VALUES(1);CREATE TABLE durable_tasks(status TEXT); CREATE TABLE browser_grants(token TEXT); INSERT INTO browser_grants VALUES('active-permission-marker'); CREATE TABLE command_policy_session_overrides(allow_all_commands INTEGER);INSERT INTO command_policy_session_overrides VALUES(1)")
	require.NoError(t, err)
	prepare := func(codec secrets.Codec) (RecoverySummary, error) {
		path := filepath.Join(t.TempDir(), "restore.db")
		require.NoError(t, sqlite.Snapshot(ctx, source, path))
		summary, err := PrepareRecovery(ctx, path, codec)
		if err == nil {
			copyDB, e := sqlite.Open(ctx, sqlite.Config{Path: path})
			require.NoError(t, e)
			defer copyDB.Close()
			var enabled int
			require.NoError(t, copyDB.QueryRow("SELECT enabled FROM pulse_rooms").Scan(&enabled))
			require.Zero(t, enabled)
			var live int
			require.NoError(t, copyDB.QueryRow("SELECT (SELECT count(*) FROM browser_grants)+(SELECT count(*) FROM command_policy_session_overrides)").Scan(&live))
			require.Zero(t, live)
			raw, e := os.ReadFile(path)
			require.NoError(t, e)
			require.NotContains(t, string(raw), "active-permission-marker")
		}
		return summary, err
	}
	result, err := prepare(key)
	require.NoError(t, err)
	require.Equal(t, RecoverySummary{Secrets: 1, Artifacts: 1, Paused: 1}, result)
	var enabled int
	require.NoError(t, db.QueryRow("SELECT enabled FROM pulse_rooms").Scan(&enabled))
	require.Equal(t, 1, enabled)
	require.NoError(t, db.QueryRow("SELECT count(*) FROM browser_grants").Scan(&enabled))
	require.Equal(t, 1, enabled)
	_, err = db.Exec("CREATE TABLE private_table_marker(n INTEGER CHECK(n>0)); PRAGMA ignore_check_constraints=ON; INSERT INTO private_table_marker VALUES(0); PRAGMA ignore_check_constraints=OFF")
	require.NoError(t, err)
	_, err = prepare(key)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private_table_marker")
	_, err = db.Exec("DROP TABLE private_table_marker")
	require.NoError(t, err)
	wrong, err := secrets.NewCodec([]byte("a-test-wrong-key0000000000000000"))
	require.NoError(t, err)
	_, err = prepare(wrong)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "marker")
	_, err = db.Exec("INSERT INTO durable_tasks VALUES ('waiting')")
	require.NoError(t, err)
	_, err = prepare(key)
	require.ErrorIs(t, err, ErrUnfinishedTasks)
	_, err = db.Exec("UPDATE durable_tasks SET status='completed';UPDATE artifact_records SET payload='{}'")
	require.NoError(t, err)
	_, err = prepare(key)
	require.Error(t, err)
	_, err = db.Exec("DELETE FROM artifact_records;DELETE FROM named_secrets")
	require.NoError(t, err)
	_, err = prepare(key)
	require.Error(t, err)
}
