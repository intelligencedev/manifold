package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLocalOwners(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, ddl string
		shared    bool
	}{
		{"local and historical null", `CREATE TABLE chat_sessions(user_id INTEGER); INSERT INTO chat_sessions VALUES(NULL),(0);
 CREATE TABLE browser_preferences(user_id INTEGER,revision INTEGER,no_edits INTEGER); INSERT INTO browser_preferences VALUES(0,8,1);
 CREATE TABLE memory_shadow_jobs(user_message_id TEXT); INSERT INTO memory_shadow_jobs VALUES('synthetic');`, false},
		{"duplicate projects", `CREATE TABLE projects(user_id INTEGER,name TEXT); INSERT INTO projects VALUES(0,'local'),(7,'local')`, true},
		{"browser", `CREATE TABLE browser_preferences(user_id INTEGER,revision INTEGER); INSERT INTO browser_preferences VALUES(71,18)`, true},
		{"secret", `CREATE TABLE named_secrets(user_id INTEGER,ciphertext BLOB); INSERT INTO named_secrets VALUES(1,x'bad0')`, true},
		{"job", `CREATE TABLE durable_tasks(user_id INTEGER); INSERT INTO durable_tasks VALUES(-1)`, true},
		{"memory", `CREATE TABLE project_memory_events(owner INTEGER); INSERT INTO project_memory_events VALUES(47)`, true},
		{"tenant", `CREATE TABLE artifact_records(tenant_id INTEGER); INSERT INTO artifact_records VALUES(9)`, true},
		{"actor", `CREATE TABLE belief_promotions(actor_user_id INTEGER); INSERT INTO belief_promotions VALUES(12)`, true},
		{"account", `CREATE TABLE users(id INTEGER); INSERT INTO users VALUES(1)`, true},
		{"text", `CREATE TABLE "test""table"(USER_ID TEXT); INSERT INTO "test""table" VALUES('0')`, true},
		{"named history", `CREATE TABLE chat_sessions(user_id INTEGER,name TEXT); INSERT INTO chat_sessions VALUES(NULL,'a'),(0,'a'),(1001,'a')`, true},
		{"activity", `CREATE TABLE chat_agent_activities(user_id INTEGER); INSERT INTO chat_agent_activities VALUES(0),(1001)`, true},
		{"metrics", `CREATE TABLE llm_requests(user_id INTEGER,parent_user_message_id TEXT); INSERT INTO llm_requests VALUES(1001,'m')`, true},
		{"evolving memory", `CREATE TABLE evolving_memories(user_id INTEGER); INSERT INTO evolving_memories VALUES(1001)`, true},
		{"local graph and vector tenants", `CREATE TABLE magma_events(id TEXT,tenant TEXT NOT NULL DEFAULT ''); INSERT INTO magma_events VALUES('a','chat:0:project:6c'),('b',''),('c','docs');
 CREATE TABLE manifold_embeddings_meta(id TEXT,tenant TEXT); INSERT INTO manifold_embeddings_meta VALUES('a','chat:0:session:73'),('b',NULL)`, false},
		{"graph tenant", `CREATE TABLE magma_events(id TEXT,tenant TEXT); INSERT INTO magma_events VALUES('a','chat:0:project:6c'),('b','chat:1001:project:6c')`, true},
		{"entity tenant", `CREATE TABLE magma_entities(id TEXT,tenant TEXT); INSERT INTO magma_entities VALUES('a','chat:-1:session:73')`, true},
		{"local evolving tenant", `CREATE TABLE magma_events(id TEXT,tenant TEXT); INSERT INTO magma_events VALUES('a','user:0'),('b','user:0:extra'),('c','username')`, false},
		{"evolving tenant", `CREATE TABLE magma_events(id TEXT,tenant TEXT); INSERT INTO magma_events VALUES('a','user:0'),('b','user:1001')`, true},
		{"evolving tenant with suffix", `CREATE TABLE magma_entities(id TEXT,tenant TEXT); INSERT INTO magma_entities VALUES('a','user:01')`, true},
		{"vector tenant", `CREATE TABLE manifold_embeddings_meta(id TEXT,Tenant TEXT); INSERT INTO manifold_embeddings_meta VALUES('a','chat:12:project:6c')`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := profileCopy(t, true)
			db, err := Open(t.Context(), Config{Path: path, WAL: true})
			require.NoError(t, err)
			_, err = db.ExecContext(t.Context(), tc.ddl)
			require.NoError(t, err)
			check := func() {
				err := CheckLocalOwners(t.Context(), path)
				if tc.shared {
					require.ErrorIs(t, err, ErrSharedProfile)
				} else {
					require.NoError(t, err)
				}
			}
			check()
			require.NoError(t, db.Close())
			before := snapshot(t, filepath.Dir(path))
			check()
			check()
			require.Equal(t, before, snapshot(t, filepath.Dir(path)))
		})
	}
}

func TestLocalOwnersRejectUnreadableFiles(t *testing.T) {
	t.Parallel()
	// Characters that mean something in a database URI; Windows forbids "?" in names.
	name := "other?#.db"
	if runtime.GOOS == "windows" {
		name = "other#%.db"
	}
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, CheckLocalOwners(t.Context(), path))
	require.NoFileExists(t, path)
	require.NoError(t, CheckLocalOwners(t.Context(), ":memory:"))
	require.Error(t, CheckLocalOwners(t.Context(), "file:"+path))
	require.NoError(t, os.WriteFile(path, []byte("damaged"), 0600))
	require.Error(t, CheckLocalOwners(t.Context(), path))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, CheckLocalOwners(ctx, path), context.Canceled)
}
