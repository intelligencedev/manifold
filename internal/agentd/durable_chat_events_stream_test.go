package agentd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"manifold/internal/durable"
)

// listEventsFailingStore fails every event listing, standing in for a store or
// context error hit mid-stream.
type listEventsFailingStore struct {
	durable.Store
}

func (s listEventsFailingStore) ListTaskEvents(context.Context, int64, string, int64) ([]durable.Event, durable.TaskStatus, bool, error) {
	return nil, "", false, errors.New("database is locked")
}

func serveChatRunEventsForTest(t *testing.T, app *app, runID string, after int64, timeout time.Duration) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/chat/runs/"+runID+"/events", nil).WithContext(ctx)
	req.Header.Set("Accept", "text/event-stream")
	rec := httptest.NewRecorder()
	app.serveChatRunEvents(rec, req, systemUserID, runID, after)
	return rec.Body.String()
}

// The client's fetch must resolve as soon as the stream opens. A run can take
// tens of seconds to emit its first event, and one parked on an approval prompt
// emits nothing at all.
func TestChatRunEventsOpensStreamBeforeFirstEvent(t *testing.T) {
	t.Parallel()
	store := durable.NewMemoryStore()
	app, task := spawnDurableChatTestRun(t, store)

	body := serveChatRunEventsForTest(t, app, task.ID, 0, 200*time.Millisecond)

	if !strings.HasPrefix(body, ": open") {
		t.Fatalf("stream did not open with a comment frame: %q", body)
	}
}

// A run waiting on an approval answer emits no events, so the connection has to
// be kept warm explicitly.
func TestChatRunEventsSendsKeepaliveWhileIdle(t *testing.T) {
	store := durable.NewMemoryStore()
	app, task := spawnDurableChatTestRun(t, store)

	previous := chatRunEventsKeepalive
	chatRunEventsKeepalive = 100 * time.Millisecond
	t.Cleanup(func() { chatRunEventsKeepalive = previous })

	// The stream polls every 500ms, so allow several ticks worth of headroom.
	body := serveChatRunEventsForTest(t, app, task.ID, 0, 2*time.Second)

	if got := strings.Count(body, ": keepalive"); got < 2 {
		t.Fatalf("keepalive frames = %d, want at least 2: %q", got, body)
	}
}

// A store failure is a transport problem. Reporting it as a chat "error" event
// tells the client the run itself died, and it abandons the stream instead of
// reconnecting -- so an approval prompt emitted later never arrives.
func TestChatRunEventsDoesNotReportStoreFailureAsRunError(t *testing.T) {
	t.Parallel()
	store := durable.NewMemoryStore()
	app, task := spawnDurableChatTestRun(t, store)
	failing := listEventsFailingStore{Store: store}
	app.durableStore = failing
	app.durableClient = durable.NewClient(failing)

	body := serveChatRunEventsForTest(t, app, task.ID, 0, 500*time.Millisecond)

	if strings.Contains(body, `"type":"error"`) {
		t.Fatalf("store failure surfaced as a run error event: %q", body)
	}
}
