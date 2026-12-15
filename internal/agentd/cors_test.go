package agentd

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"manifold/internal/config"
)

// The desktop server answers only its own window. The token middleware owns the
// single allowed origin; the shared middleware adds no CORS headers of its own.
func TestWrapWithMiddlewareSendsNoCORSHeaders(t *testing.T) {
	t.Parallel()

	for _, method := range []string{http.MethodOptions, http.MethodGet} {
		called := false
		a := &app{cfg: &config.Config{}}
		handler := a.wrapWithMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusTeapot)
		}))
		req := httptest.NewRequest(method, "/agent/run", nil)
		req.Header.Set("Origin", "http://localhost:5173")
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		res := httptest.NewRecorder()

		handler.ServeHTTP(res, req)

		assert.True(t, called, method)
		assert.Equal(t, http.StatusTeapot, res.Code, method)
		for _, name := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Access-Control-Allow-Methods", "Access-Control-Allow-Headers"} {
			assert.Empty(t, res.Header().Get(name), method+" "+name)
		}
	}
}
