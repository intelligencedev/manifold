package agentd

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"
)

type chatRunFixture struct {
	ctx    context.Context
	store  durable.Store
	client *durable.Client
	chats  persist.ChatStore
	app    *app
}

func newChatRunFixture(t *testing.T) chatRunFixture {
	t.Helper()
	ctx := context.Background()
	db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "chat.db"), MaxOpenConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	store := durable.NewMemoryStore()
	client := durable.NewClient(store)
	chats := databases.NewSQLiteChatStore(db)
	return chatRunFixture{
		ctx:    ctx,
		store:  store,
		client: client,
		chats:  chats,
		app:    &app{durableStore: store, durableClient: client, chatStore: chats, commandPolicyStore: databases.NewMemoryCommandPolicyStore()},
	}
}

func (f chatRunFixture) session(t *testing.T, id string) {
	t.Helper()
	_, err := f.chats.EnsureSession(f.ctx, nil, id, id)
	require.NoError(t, err)
}

// spawn queues a chat run for a session. Runs are spaced so their creation
// order is unambiguous.
func (f chatRunFixture) spawn(t *testing.T, sessionID string) string {
	t.Helper()
	time.Sleep(2 * time.Millisecond)
	spawned, err := f.client.Spawn(f.ctx, durable.SpawnRequest{
		Queue:  durableChatQueue,
		Name:   durableChatRunTaskName,
		UserID: systemUserID,
		Params: map[string]any{"request": map[string]any{"session_id": sessionID}},
	})
	require.NoError(t, err)
	return spawned.TaskID
}

// park runs the oldest queued chat run up to an unanswered approval prompt.
func (f chatRunFixture) park(t *testing.T, wantID string) {
	t.Helper()
	task, run, ok, err := f.store.ClaimNext(f.ctx, []string{durableChatQueue}, "worker", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, wantID, task.ID)
	recordChatInputRequest(t, f.store, task.ID, "request-"+task.ID)
	require.NoError(t, f.store.MarkTaskWaiting(f.ctx, task.ID, run.ID))
}

func (f chatRunFixture) status(t *testing.T, id string) durable.TaskStatus {
	t.Helper()
	task, found, err := f.store.GetTask(f.ctx, systemUserID, id)
	require.NoError(t, err)
	require.True(t, found)
	return task.Status
}

// Chat sessions are keyed by UUID; run parameters normalize anything else.
const (
	keptSession       = "8f0f7e8e-1f7c-4a39-9a55-3f3c2b1c0d01"
	supersededSession = "8f0f7e8e-1f7c-4a39-9a55-3f3c2b1c0d02"
	deletedSession    = "8f0f7e8e-1f7c-4a39-9a55-3f3c2b1c0d03"
	otherSession      = "8f0f7e8e-1f7c-4a39-9a55-3f3c2b1c0d04"
)

func TestCancelOrphanedChatRuns(t *testing.T) {
	t.Parallel()
	f := newChatRunFixture(t)
	f.session(t, keptSession)
	f.session(t, supersededSession)

	deleted := f.spawn(t, deletedSession)
	f.park(t, deleted)
	stale := f.spawn(t, supersededSession)
	f.park(t, stale)
	current := f.spawn(t, keptSession)
	f.park(t, current)
	newer := f.spawn(t, supersededSession)

	f.app.cancelOrphanedChatRuns(f.ctx)

	require.Equal(t, durable.TaskStatusCancelled, f.status(t, deleted))
	require.Equal(t, []string{"request-" + deleted}, cancelledChatRequestIDs(t, f.store, deleted))
	require.Equal(t, durable.TaskStatusCancelled, f.status(t, stale))
	require.Equal(t, []string{"request-" + stale}, cancelledChatRequestIDs(t, f.store, stale))
	// The latest run of a live session still waits for its answer.
	require.Equal(t, durable.TaskStatusWaiting, f.status(t, current))
	require.Empty(t, cancelledChatRequestIDs(t, f.store, current))
	require.Equal(t, durable.TaskStatusQueued, f.status(t, newer))

	// A second sweep finds nothing more to do.
	f.app.cancelOrphanedChatRuns(f.ctx)
	require.Equal(t, durable.TaskStatusWaiting, f.status(t, current))
	require.Len(t, cancelledChatRequestIDs(t, f.store, deleted), 1)
}

func TestDeleteChatSessionAndRunsCancelsTheSessionsRuns(t *testing.T) {
	t.Parallel()
	f := newChatRunFixture(t)
	f.session(t, deletedSession)
	f.session(t, otherSession)
	waiting := f.spawn(t, deletedSession)
	f.park(t, waiting)
	queued := f.spawn(t, deletedSession)
	untouched := f.spawn(t, otherSession)

	require.NoError(t, f.app.deleteChatSessionAndRuns(f.ctx, nil, systemUserID, deletedSession))

	_, err := f.chats.GetSession(f.ctx, nil, deletedSession)
	require.ErrorIs(t, err, persist.ErrNotFound)
	require.Equal(t, durable.TaskStatusCancelled, f.status(t, waiting))
	require.Equal(t, []string{"request-" + waiting}, cancelledChatRequestIDs(t, f.store, waiting))
	require.Equal(t, durable.TaskStatusCancelled, f.status(t, queued))
	require.Equal(t, durable.TaskStatusQueued, f.status(t, untouched))
}

func TestDeleteChatSessionAndRunsLeavesRunsOfARefusedDelete(t *testing.T) {
	t.Parallel()
	f := newChatRunFixture(t)
	pulse := f.spawn(t, pulseAgentSessionID())
	missing := f.spawn(t, deletedSession)

	require.ErrorIs(t, f.app.deleteChatSessionAndRuns(f.ctx, nil, systemUserID, pulseAgentSessionID()), persist.ErrForbidden)
	require.ErrorIs(t, f.app.deleteChatSessionAndRuns(f.ctx, nil, systemUserID, deletedSession), persist.ErrNotFound)

	require.Equal(t, durable.TaskStatusQueued, f.status(t, pulse))
	require.Equal(t, durable.TaskStatusQueued, f.status(t, missing))
}
