package agentd

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/observability"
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
	} {
		mux := http.NewServeMux()
		a := &app{singleUser: tc.enabled, accessToken: "fixture", recorder: r}
		a.registerDiagnostics(mux)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/diagnostics/"+tc.path, nil))
		require.Equal(t, tc.want, w.Code, tc.path)
		require.NotContains(t, w.Body.String(), "private")
	}
}
