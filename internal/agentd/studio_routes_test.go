package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

// TestStudioRoutesGatedByConfig is the guard for the feature gate. Studio is
// off by default, and a disabled feature must not expose a surface at all
// rather than exposing one that errors when used.
func TestStudioRoutesGatedByConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		enabled    bool
		wantStatus int
	}{
		{name: "disabled is not routed", enabled: false, wantStatus: http.StatusNotFound},
		{name: "enabled is routed", enabled: true, wantStatus: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := &config.Config{}
			enabled := tt.enabled
			cfg.Studio.Enabled = &enabled
			a := &app{cfg: cfg}

			mux := http.NewServeMux()
			registerStudioRoutes(mux, a)

			req := httptest.NewRequest(http.MethodGet, "/api/studio/status", nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			require.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}

// TestStudioStatusReportsUnusableAsDisabled pins the honesty of /status: with
// no store wired, Studio cannot do anything, so a client must not be told it is
// available and left to discover otherwise on first use.
func TestStudioStatusReportsUnusableAsDisabled(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{}
	enabled := true
	cfg.Studio.Enabled = &enabled
	a := &app{cfg: cfg}

	mux := http.NewServeMux()
	registerStudioRoutes(mux, a)

	req := httptest.NewRequest(http.MethodGet, "/api/studio/status", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var status struct {
		Enabled bool `json:"enabled"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	require.False(t, status.Enabled, "studio without a store must not report itself enabled")
}

func TestRegisterStudioRoutesNilSafe(t *testing.T) {
	t.Parallel()

	require.NotPanics(t, func() {
		registerStudioRoutes(http.NewServeMux(), nil)
		registerStudioRoutes(http.NewServeMux(), &app{})
	})
}
