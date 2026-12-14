package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/playground"
	"manifold/internal/playground/dataset"
	"manifold/internal/playground/experiment"
	"manifold/internal/playground/registry"
)

func TestPlaygroundRoutes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := sqlite.Open(ctx, sqlite.Config{Path: filepath.Join(t.TempDir(), "play.db"), WAL: true})
	require.NoError(t, err)
	defer db.Close()
	store, err := databases.NewSQLitePlaygroundStore(ctx, db)
	require.NoError(t, err)
	svc := playground.NewService(playground.Config{}, playground.Dependencies{Registry: registry.New(store), Datasets: dataset.NewService(store), Experiments: experiment.NewRepository(), Store: store})
	handler := Tracing(NewServer(svc))
	check := func(method, path, body string, status int, contains string) {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, method, "/api/v1/playground/"+path, strings.NewReader(body))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, "%s %s %s", method, path, w.Body.String())
		if contains != "" {
			require.Contains(t, w.Body.String(), contains, path)
		}
		if status == 204 {
			require.Empty(t, w.Body.String())
		}
	}
	for _, name := range []string{"prompts", "datasets", "experiments"} {
		check("POST", name, "{", 400, "")
		check("PATCH", name, "", http.StatusMethodNotAllowed, "")
		check("GET", name+"/missing", "", 404, "")
	}
	check("POST", "prompts/p/versions", "{", 400, "")
	check("PUT", "datasets/d", "{", 400, "")
	check("PUT", "datasets/missing", `{"dataset":{"name":"changed"}}`, 404, "not found")
	check("POST", "experiments", `{"execution":{"specialistName":"unavailable"}}`, 503, "unavailable")
	check("POST", "prompts", `{"id":"p","name":"example"}`, 201, "example")
	check("GET", "prompts", "", 200, "example")
	check("POST", "prompts", `{"name":"generated"}`, 201, "generated")
	check("POST", "prompts", `{"id":"p","name":"replacement"}`, 409, "")
	check("GET", "prompts/p", "", 200, "example")
	check("POST", "prompts/p/versions", `{"id":"v","template":"hello"}`, 201, "hello")
	check("GET", "prompts/p/versions", "", 200, "hello")
	check("POST", "datasets", `{"dataset":{"id":"d","name":"samples"},"rows":[]}`, 201, "samples")
	check("GET", "datasets", "", 200, "samples")
	check("GET", "datasets/d", "", 200, "samples")
	check("PUT", "datasets/d", `{"dataset":{"id":"other"}}`, 400, "mismatch")
	check("PUT", "datasets/d", `{"dataset":{"name":"changed"}}`, 200, "changed")
	check("POST", "experiments", `{"id":"e","name":"trial","datasetId":"d"}`, 201, "trial")
	check("GET", "experiments", "", 200, "trial")
	check("GET", "experiments/e", "", 200, "trial")
	check("GET", "experiments/e/runs", "", 200, "runs")
	check("GET", "runs/missing/results", "", 200, "results")
	check("POST", "experiments/missing/runs", "{}", 404, "")
	for _, path := range []string{"experiments/e", "datasets/d", "prompts/p"} {
		check("DELETE", path, "", 204, "")
		check("GET", path, "", 404, "")
	}
}

func TestStatusFromError(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]int{
		registry.ErrPromptExists: 409, playground.ErrSpecialistNotFound: 404,
		playground.ErrSpecialistPaused: 400, playground.ErrSpecialistRunnerUnavailable: 503,
		playground.ErrActiveRun: 500,
	} {
		require.Equal(t, want, statusFromError(err))
	}
}

func TestTraceNameUsesRouteInsteadOfResourceID(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest("GET", "/api/v1/playground/prompts/private-id", nil)
	require.Equal(t, "GET unmatched", requestSpanName(r))
	for _, pattern := range []string{"/api/v1/playground/prompts/{id}", "GET /api/v1/playground/prompts/{id}"} {
		r.Pattern = pattern
		require.Equal(t, "GET /api/v1/playground/prompts/{id}", requestSpanName(r))
	}
}
