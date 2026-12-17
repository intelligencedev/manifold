package agentd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
	"manifold/internal/observability"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

func TestDiagnosticsRoutes(t *testing.T) {
	t.Parallel()
	r := observability.NewDesktopRecorder(t.TempDir())
	defer r.Shutdown(t.Context())
	for _, tc := range []struct {
		enabled bool
		path    string
		want    int
	}{
		{false, "overview?window=1h", 404},
		{true, "overview?window=1h", 200},
		{true, "overview?window=300h", 400},
		{true, "events?window=24h&limit=6", 200},
		{true, "events?window=24h&limit=900", 400},
		{true, "events?window=7d&cursor=private", 400},
		{true, "events?window=24h&limit=6&level=warn", 200},
		{true, "events?window=24h&limit=6&level=private", 400},
	} {
		mux := http.NewServeMux()
		a := &app{singleUser: tc.enabled, accessToken: "fixture", recorder: r}
		a.registerDiagnostics(mux)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/diagnostics/"+tc.path, nil))
		require.Equal(t, tc.want, w.Code, tc.path)
		if tc.want == 200 && strings.HasPrefix(tc.path, "overview") {
			require.Contains(t, w.Body.String(), `"browserGrants":0`)
			var overview struct {
				Host map[string]any `json:"host"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &overview))
			require.Len(t, overview.Host, 6)
			require.Positive(t, overview.Host["heapBytes"])
			require.Positive(t, overview.Host["goroutines"])
			require.Contains(t, overview.Host, "residentBytes")
			require.Contains(t, overview.Host, "profileFreeBytes")
			require.Contains(t, overview.Host, "lastGCPauseSeconds")
			require.Contains(t, overview.Host, "sampledAt")
		}
		require.NotContains(t, w.Body.String(), "private")
	}
}

func TestFirstVisibleRequiresKnownChatAndBoundedTiming(t *testing.T) {
	t.Parallel()
	rec := signalstest.New(t, nil)
	store := durable.NewMemoryStore()
	a := &app{durableStore: store, recorder: rec}
	task, _, err := store.SpawnTask(t.Context(), durable.SpawnRequest{Queue: durableChatQueue, Name: durableChatRunTaskName})
	require.NoError(t, err)
	post := func(id, elapsed, mode string) int {
		r := httptest.NewRequest("POST", "/api/diagnostics/visible", strings.NewReader(fmt.Sprintf(`{"run":"%s","milliseconds":%s,"mode":"%s"}`, id, elapsed, mode)))
		w := httptest.NewRecorder()
		a.firstVisible(w, r)
		return w.Code
	}
	require.Equal(t, 404, post("unknown", "100", "streamed"))
	require.Equal(t, 400, post(task.ID, "-1", "streamed"))
	require.Equal(t, 400, post(task.ID, "999999999", "streamed"))
	require.Equal(t, 400, post(task.ID, "120", "tool_only"))
	require.Equal(t, 204, post(task.ID, "120", "streamed"))
	require.Len(t, rec.Entries(), 1)
	require.Equal(t, task.ID, rec.Entries()[0].Correlation.RunID)
	require.Equal(t, 120*time.Millisecond, rec.Entries()[0].Event.(signals.RunFirstVisible).Duration)
}
func TestOverviewCountsOnlyActiveRoots(t *testing.T) {
	t.Parallel()
	store := durable.NewMemoryStore()
	parent, _, err := store.SpawnTask(t.Context(), durable.SpawnRequest{Queue: durableChatQueue, Name: durableChatRunTaskName})
	require.NoError(t, err)
	for _, req := range []durable.SpawnRequest{
		{Queue: durableChatQueue, Name: durableChatRunTaskName, ParentTaskID: parent.ID},
		{Queue: durableChatQueue, Name: durableChatRunTaskName, UserID: 42},
		{Queue: durableChatQueue, Name: "other"},
	} {
		_, _, err = store.SpawnTask(t.Context(), req)
		require.NoError(t, err)
	}
	rec := observability.NewLogRecorder()
	defer rec.Shutdown(t.Context())
	a := &app{singleUser: true, accessToken: "fixture", recorder: rec, durableStore: store}
	mux := http.NewServeMux()
	a.registerDiagnostics(mux)
	check := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/diagnostics/overview?window=24h", nil))
		require.Equal(t, 200, w.Code)
		require.Contains(t, w.Body.String(), fmt.Sprintf(`"activeRuns":%d`, want))
		require.Contains(t, w.Body.String(), `"pendingInputs":1`)
		var body struct{ Queue *queueHealth }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.Equal(t, &queueHealth{Queued: 2, Running: 1}, body.Queue)
		require.NotContains(t, w.Body.String(), "private-request")
	}
	claimed, run, ok, err := store.ClaimNext(t.Context(), []string{durableChatQueue}, "worker", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, parent.ID, claimed.ID)
	_, err = store.CreateWait(t.Context(), durable.Wait{ID: "fixture", RunID: run.ID, TaskID: parent.ID, Status: "waiting", Kind: durable.WaitKindEvent, EventName: durableChatInputAnswerEvent("private-request")})
	require.NoError(t, err)
	check(1)
	end := a.startChatObservation(chatRunContext(t.Context(), "root"), "root")
	check(2)
	end(signals.ModeStreamed, nil)
	end(signals.ModeStreamed, nil)
	check(1)
}

// Telemetry export was removed in P05. Diagnostics must stand alone, so the
// runtime may not link a remote exporter again, directly or transitively.
func TestRuntimeLinksNoTelemetryExporter(t *testing.T) {
	t.Parallel()
	for _, dep := range signalstest.Deps(t, ".") {
		require.NotContains(t, dep, "go.opentelemetry.io/otel/exporters")
		require.NotContains(t, dep, "go.opentelemetry.io/proto/otlp")
		require.NotContains(t, dep, "go.opentelemetry.io/contrib/instrumentation/host")
	}
}
