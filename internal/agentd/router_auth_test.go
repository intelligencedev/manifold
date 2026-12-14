package agentd

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func TestMeRouteTerminatesWhenAuthDisabled(t *testing.T) {
	app := &app{cfg: &config.Config{}}
	mux := newRouter(app)
	if err := app.registerFrontend(mux); err != nil {
		t.Fatalf("register frontend: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	app.wrapWithMiddleware(mux).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type = %q, want application/json", got)
	}
}

func TestFrontendCannotBeRedirectedByLaunchEnvironment(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	defer remote.Close()
	t.Setenv("FRONTEND_DEV_PROXY", remote.URL)
	a := &app{cfg: &config.Config{}}
	mux := http.NewServeMux()
	require.NoError(t, a.registerFrontend(mux))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, rec.Code)
}
