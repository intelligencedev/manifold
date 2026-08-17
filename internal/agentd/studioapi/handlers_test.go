package studioapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/observability"
	"manifold/internal/persistence/databases"
	"manifold/internal/projects"
	"manifold/internal/studio/gpu"
	"manifold/internal/studio/model"
	"manifold/internal/studio/ops"
	"manifold/internal/studio/runtime"
	"manifold/internal/studio/service"
)

// The Enabled field is tri-state (nil means unset, therefore on), so tests
// need addressable values.
var (
	enabledTrue  = true
	enabledFalse = false
)

type fakeProjects struct{}

func (fakeProjects) CreateProjectKind(_ context.Context, _ int64, name, kind string) (projects.Project, error) {
	return projects.Project{ID: "manifold-1", Name: name, Kind: kind}, nil
}

func testDeps(t *testing.T, userID int64, authErr error) Deps {
	t.Helper()

	store := databases.NewMemoryStudioStore()
	require.NoError(t, store.Init(context.Background()))

	svc := service.New(service.Deps{
		Store:    store,
		Projects: fakeProjects{},
		// Production wires one runtime per process; without it here, writes
		// publish into the void and the stream tests would pass vacuously.
		Events:   runtime.New(),
		GPU:      gpu.Unavailable("test"),
		Config:   config.StudioConfig{Enabled: &enabledTrue, Export: config.StudioExportConfig{DefaultFormat: "wav"}},
		LookPath: func(string) (string, error) { return "", errors.New("not found") },
	})

	return Deps{
		RequireUserID: func(*http.Request) (int64, error) {
			if authErr != nil {
				return 0, authErr
			}
			return userID, nil
		},
		Service: func() *service.Service { return svc },
		// Mirrors agentd's writeJSON, which redacts before encoding. Encoding
		// directly here would hide wire-shape differences the redactor
		// introduces — it does not promote anonymous embedded struct fields,
		// so an embedded response type serializes nested rather than inlined.
		WriteJSON: func(w http.ResponseWriter, status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(observability.RedactValue(v))
		},
		WriteError: func(w http.ResponseWriter, status int, err error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		},
	}
}

func do(h http.HandlerFunc, method, target string, body any) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, reader)
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestStatusHandler(t *testing.T) {
	t.Parallel()

	rec := do(StatusHandler(testDeps(t, 1, nil)), http.MethodGet, "/api/studio/status", nil)
	require.Equal(t, http.StatusOK, rec.Code)

	var status service.Status
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	require.True(t, status.Enabled)
	require.Equal(t, "wav", status.DefaultExportFormat)
	require.False(t, status.GPU.Available)
}

func TestStatusHandlerRejectsNonGet(t *testing.T) {
	t.Parallel()

	rec := do(StatusHandler(testDeps(t, 1, nil)), http.MethodPost, "/api/studio/status", nil)
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestHandlersRequireAuth(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 0, errors.New("no user"))
	for name, h := range map[string]http.HandlerFunc{
		"status":   StatusHandler(deps),
		"projects": ProjectsHandler(deps),
		"detail":   ProjectDetailHandler(deps),
	} {
		t.Run(name, func(t *testing.T) {
			rec := do(h, http.MethodGet, "/api/studio/projects/x", nil)
			require.Equal(t, http.StatusUnauthorized, rec.Code)
		})
	}
}

// TestUnwiredDepsAreUnavailable covers the feature being configured off or
// half-wired: handlers must report 503 rather than panicking on a nil callback.
func TestUnwiredDepsAreUnavailable(t *testing.T) {
	t.Parallel()

	rec := do(ProjectsHandler(Deps{}), http.MethodGet, "/api/studio/projects", nil)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestProjectLifecycle(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)

	created := do(ProjectsHandler(deps), http.MethodPost, "/api/studio/projects",
		map[string]any{"name": "My Song"})
	require.Equal(t, http.StatusCreated, created.Code)

	var summary service.ProjectSummary
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &summary))
	require.Equal(t, "My Song", summary.Name)
	require.NotEmpty(t, summary.ID)

	list := do(ProjectsHandler(deps), http.MethodGet, "/api/studio/projects", nil)
	require.Equal(t, http.StatusOK, list.Code)
	var listed struct {
		Projects []service.ProjectSummary `json:"projects"`
	}
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &listed))
	require.Len(t, listed.Projects, 1)

	detail := do(ProjectDetailHandler(deps), http.MethodGet, "/api/studio/projects/"+summary.ID, nil)
	require.Equal(t, http.StatusOK, detail.Code)
	var got service.ProjectDetail
	require.NoError(t, json.Unmarshal(detail.Body.Bytes(), &got))
	require.Equal(t, summary.ID, got.Document.ID)
	require.NoError(t, got.Document.Validate())

	// Pin the wire shape: summary fields must be top-level, not nested under an
	// embedded-struct key. A live smoke test caught exactly this regression.
	var wire map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(detail.Body.Bytes(), &wire))
	for _, key := range []string{"id", "name", "manifold_project_id", "version", "document"} {
		require.Contains(t, wire, key)
	}
	require.NotContains(t, wire, "ProjectSummary")

	doc := got.Document
	doc.Name = "Renamed"
	updated := do(ProjectDetailHandler(deps), http.MethodPut, "/api/studio/projects/"+summary.ID,
		map[string]any{"document": doc, "base_version": got.Version})
	require.Equal(t, http.StatusOK, updated.Code)

	deleted := do(ProjectDetailHandler(deps), http.MethodDelete, "/api/studio/projects/"+summary.ID, nil)
	require.Equal(t, http.StatusNoContent, deleted.Code)

	missing := do(ProjectDetailHandler(deps), http.MethodGet, "/api/studio/projects/"+summary.ID, nil)
	require.Equal(t, http.StatusNotFound, missing.Code)
}

func TestCreateProjectRejectsBadBody(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/studio/projects", bytes.NewReader([]byte("{not json")))
	rec := httptest.NewRecorder()
	ProjectsHandler(deps)(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "error")
}

// TestReplaceConflictReturns409 is the contract the client's rebase logic keys
// off: a stale write must be distinguishable from a bad request.
func TestReplaceConflictReturns409(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	created := do(ProjectsHandler(deps), http.MethodPost, "/api/studio/projects",
		map[string]any{"name": "Song"})
	var summary service.ProjectSummary
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &summary))

	doc := model.NewProject(summary.ID, "Song")
	doc.ManifoldProjectID = summary.ManifoldProjectID

	first := do(ProjectDetailHandler(deps), http.MethodPut, "/api/studio/projects/"+summary.ID,
		map[string]any{"document": doc, "base_version": summary.Version})
	require.Equal(t, http.StatusOK, first.Code)

	second := do(ProjectDetailHandler(deps), http.MethodPut, "/api/studio/projects/"+summary.ID,
		map[string]any{"document": doc, "base_version": summary.Version})
	require.Equal(t, http.StatusConflict, second.Code)
}

func TestReplaceHonorsIfMatchHeader(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	created := do(ProjectsHandler(deps), http.MethodPost, "/api/studio/projects",
		map[string]any{"name": "Song"})
	var summary service.ProjectSummary
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &summary))

	doc := model.NewProject(summary.ID, "Song")
	doc.ManifoldProjectID = summary.ManifoldProjectID
	encoded, _ := json.Marshal(map[string]any{"document": doc})

	req := httptest.NewRequest(http.MethodPut, "/api/studio/projects/"+summary.ID, bytes.NewReader(encoded))
	req.Header.Set("If-Match", `"1"`)
	rec := httptest.NewRecorder()
	ProjectDetailHandler(deps)(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// Replaying the same header is now stale.
	req2 := httptest.NewRequest(http.MethodPut, "/api/studio/projects/"+summary.ID, bytes.NewReader(encoded))
	req2.Header.Set("If-Match", `"1"`)
	rec2 := httptest.NewRecorder()
	ProjectDetailHandler(deps)(rec2, req2)
	require.Equal(t, http.StatusConflict, rec2.Code)
}

func TestProjectDetailRejectsEmptyID(t *testing.T) {
	t.Parallel()

	rec := do(ProjectDetailHandler(testDeps(t, 1, nil)), http.MethodGet, "/api/studio/projects/", nil)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// TestProjectsAreScopedToUser is the isolation guarantee: user 2 must not see or
// reach user 1's song even knowing its id.
func TestProjectsAreScopedToUser(t *testing.T) {
	t.Parallel()

	store := databases.NewMemoryStudioStore()
	require.NoError(t, store.Init(context.Background()))
	svc := service.New(service.Deps{
		Store:    store,
		Projects: fakeProjects{},
		// Production wires one runtime per process; without it here, writes
		// publish into the void and the stream tests would pass vacuously.
		Events:   runtime.New(),
		GPU:      gpu.Unavailable("test"),
		Config:   config.StudioConfig{Enabled: &enabledTrue},
		LookPath: func(string) (string, error) { return "", errors.New("not found") },
	})

	depsFor := func(userID int64) Deps {
		return Deps{
			RequireUserID: func(*http.Request) (int64, error) { return userID, nil },
			Service:       func() *service.Service { return svc },
			WriteJSON: func(w http.ResponseWriter, status int, v any) {
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(v)
			},
			WriteError: func(w http.ResponseWriter, status int, err error) {
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			},
		}
	}

	created := do(ProjectsHandler(depsFor(1)), http.MethodPost, "/api/studio/projects",
		map[string]any{"name": "Private"})
	var summary service.ProjectSummary
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &summary))

	other := do(ProjectDetailHandler(depsFor(2)), http.MethodGet, "/api/studio/projects/"+summary.ID, nil)
	require.Equal(t, http.StatusNotFound, other.Code)

	otherList := do(ProjectsHandler(depsFor(2)), http.MethodGet, "/api/studio/projects", nil)
	var listed struct {
		Projects []service.ProjectSummary `json:"projects"`
	}
	require.NoError(t, json.Unmarshal(otherList.Body.Bytes(), &listed))
	require.Empty(t, listed.Projects)
}

// --- ops endpoint ------------------------------------------------------------

func opsBody(t *testing.T, baseVersion int64, name string) map[string]any {
	t.Helper()
	op, err := ops.NewOp(ops.ProjectRename, ops.RenameArgs{Name: name})
	require.NoError(t, err)
	return map[string]any{"base_version": baseVersion, "ops": []ops.Op{op}, "origin": "test"}
}

func seedProject(t *testing.T, deps Deps) service.ProjectSummary {
	t.Helper()
	summary, err := deps.Service().CreateProject(context.Background(), 1, "Song")
	require.NoError(t, err)
	return summary
}

func TestOpsEndpointAppliesAndReturnsInverse(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	created := seedProject(t, deps)

	rec := do(ProjectDetailHandler(deps), http.MethodPost,
		"/api/studio/projects/"+created.ID+"/ops", opsBody(t, created.Version, "Renamed"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var body struct {
		Version int64    `json:"version"`
		Name    string   `json:"name"`
		Inverse []ops.Op `json:"inverse"`
		Origin  string   `json:"origin"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "Renamed", body.Name)
	require.Greater(t, body.Version, created.Version)
	require.Len(t, body.Inverse, 1)
	// Echoed so a client can ignore its own edit when it returns over SSE.
	require.Equal(t, "test", body.Origin)
}

func TestOpsEndpointConflictOnStaleVersion(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	created := seedProject(t, deps)

	first := do(ProjectDetailHandler(deps), http.MethodPost,
		"/api/studio/projects/"+created.ID+"/ops", opsBody(t, created.Version, "First"))
	require.Equal(t, http.StatusOK, first.Code)

	// The second client still holds the old version. Without this check it
	// would silently overwrite the first client's edit.
	stale := do(ProjectDetailHandler(deps), http.MethodPost,
		"/api/studio/projects/"+created.ID+"/ops", opsBody(t, created.Version, "Second"))
	require.Equal(t, http.StatusConflict, stale.Code)
}

func TestOpsEndpointUnprocessableForRefusedEdit(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	created := seedProject(t, deps)

	rec := do(ProjectDetailHandler(deps), http.MethodPost,
		"/api/studio/projects/"+created.ID+"/ops", map[string]any{
			"base_version": created.Version,
			"ops":          []map[string]any{{"op": "not.real", "args": map[string]any{}}},
		})

	// 422, not 400: the request parsed fine but described an inapplicable edit.
	// The reason must survive so an agent can correct itself.
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	require.Contains(t, rec.Body.String(), "unknown operation")
}

func TestOpsEndpointRejectsEmptyBatch(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	created := seedProject(t, deps)

	rec := do(ProjectDetailHandler(deps), http.MethodPost,
		"/api/studio/projects/"+created.ID+"/ops",
		map[string]any{"base_version": created.Version, "ops": []any{}})
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestOpsEndpointRejectsWrongMethod(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	created := seedProject(t, deps)

	rec := do(ProjectDetailHandler(deps), http.MethodGet,
		"/api/studio/projects/"+created.ID+"/ops", nil)
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestUnknownSubResourceIsNotFound(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	rec := do(ProjectDetailHandler(deps), http.MethodGet,
		"/api/studio/projects/abc/nonsense", nil)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// syncRecorder makes a ResponseRecorder safe to read from the test goroutine
// while the handler writes from its own. Without it the race detector flags the
// test harness rather than the code under test.
type syncRecorder struct {
	mu  sync.Mutex
	rec *httptest.ResponseRecorder
}

func newSyncRecorder() *syncRecorder {
	return &syncRecorder{rec: httptest.NewRecorder()}
}

func (s *syncRecorder) Header() http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec.Header()
}

func (s *syncRecorder) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec.Write(b)
}

func (s *syncRecorder) WriteHeader(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rec.WriteHeader(code)
}

// Flush satisfies http.Flusher, which the SSE handler requires.
func (s *syncRecorder) Flush() {}

func (s *syncRecorder) body() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec.Body.String()
}

// --- events stream -----------------------------------------------------------

// TestEventsStreamDeliversWritesToAnotherClient is the Phase 1 exit criterion in
// miniature: one client writes, a second client watching the stream sees it.
func TestEventsStreamDeliversWritesToAnotherClient(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	created := seedProject(t, deps)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rec := newSyncRecorder()
	req := httptest.NewRequest(http.MethodGet,
		"/api/studio/projects/"+created.ID+"/events", nil).WithContext(ctx)

	done := make(chan struct{})
	go func() {
		defer close(done)
		ProjectDetailHandler(deps)(rec, req)
	}()

	// Give the subscriber time to attach before writing, otherwise the test
	// races the handler rather than the code under test.
	require.Eventually(t, func() bool {
		return strings.Contains(rec.body(), string(runtime.EventSnapshot))
	}, 2*time.Second, 10*time.Millisecond, "the stream must open with a snapshot")

	writer := do(ProjectDetailHandler(deps), http.MethodPost,
		"/api/studio/projects/"+created.ID+"/ops", opsBody(t, created.Version, "From another client"))
	require.Equal(t, http.StatusOK, writer.Code)

	require.Eventually(t, func() bool {
		return strings.Contains(rec.body(), string(runtime.EventOpApplied))
	}, 2*time.Second, 10*time.Millisecond, "the watching client must receive the write")

	body := rec.body()
	require.Contains(t, body, "project.rename", "the event carries the operations that were applied")
	require.Contains(t, body, `"origin":"test"`, "origin is echoed so a client can skip its own edit")

	cancel()
	<-done
}

func TestEventsStreamRequiresGet(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	created := seedProject(t, deps)

	rec := do(ProjectDetailHandler(deps), http.MethodPost,
		"/api/studio/projects/"+created.ID+"/events", nil)
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestEventsStreamOnMissingProject(t *testing.T) {
	t.Parallel()

	deps := testDeps(t, 1, nil)
	// Attaching must fail immediately rather than hanging on a stream that can
	// never produce anything.
	rec := do(ProjectDetailHandler(deps), http.MethodGet,
		"/api/studio/projects/does-not-exist/events", nil)
	require.Equal(t, http.StatusNotFound, rec.Code)
}
