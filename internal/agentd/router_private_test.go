package agentd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/durable"
	"manifold/internal/projects"
)

// routerTestToken stands in for the per-process token the desktop host creates.
const routerTestToken = "router-test-token"

const (
	plainText = "text/plain; charset=utf-8"
	jsonType  = "application/json"
)

// desktopRouter builds the handler chain the desktop app serves: the private
// token check, the shared middleware, the route table and the UI fallback.
// Start composes the same pieces in server.go; keep the two in step.
func desktopRouter(t *testing.T, a *app) http.Handler {
	t.Helper()
	mux := newRouter(a)
	require.NoError(t, registerFrontendUI(mux, frontendOptions{}))
	return desktopAccessHandler(routerTestToken, false, a.wrapWithMiddleware(mux))
}

// routeCall sends one request through a router. It carries the desktop token
// unless an edit removes it.
func routeCall(h http.Handler, method, target, body string, edits ...func(*http.Request)) *httptest.ResponseRecorder {
	var request *http.Request
	if body == "" {
		request = httptest.NewRequest(method, target, nil)
	} else {
		request = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	request.Header.Set(desktopauth.HeaderName, routerTestToken)
	for _, edit := range edits {
		edit(request)
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	return response
}

func withoutToken(r *http.Request) { r.Header.Del(desktopauth.HeaderName) }

func withHeader(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(name, value) }
}

// routeWant is the part of a response an adapter must keep stable.
type routeWant struct {
	status      int
	contentType string
	body        string // exact body; empty means not compared
}

func assertRoute(t *testing.T, response *httptest.ResponseRecorder, want routeWant) {
	t.Helper()
	assert.Equal(t, want.status, response.Code, "status; body %q", response.Body.String())
	assert.Equal(t, want.contentType, response.Header().Get("Content-Type"), "content type")
	if want.body != "" {
		assert.Equal(t, want.body, response.Body.String(), "body")
	}
}

func TestDesktopRouterAccess(t *testing.T) {
	t.Parallel()
	store := durable.NewMemoryStore()
	a := &app{cfg: &config.Config{}, singleUser: true, durableStore: store, durableClient: durable.NewClient(store)}
	router := desktopRouter(t, a)
	const route = "/api/durable/queues"

	t.Run("a request without the token is refused before the route", func(t *testing.T) {
		t.Parallel()
		for _, edit := range []func(*http.Request){withoutToken, withHeader(desktopauth.HeaderName, "wrong")} {
			response := routeCall(router, http.MethodGet, route, "", edit)
			assertRoute(t, response, routeWant{http.StatusUnauthorized, plainText, "unauthorized\n"})
			assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			assert.Empty(t, response.Header().Get("WWW-Authenticate"))
			assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))
		}
	})

	t.Run("the token opens the route", func(t *testing.T) {
		t.Parallel()
		response := routeCall(router, http.MethodGet, route, "")
		assertRoute(t, response, routeWant{status: http.StatusOK, contentType: jsonType})
		assert.Equal(t, "*", response.Header().Get("Access-Control-Allow-Origin"))
	})

	t.Run("another site cannot preflight", func(t *testing.T) {
		t.Parallel()
		response := routeCall(router, http.MethodOptions, route, "", withoutToken,
			withHeader("Origin", "https://other.example"),
			withHeader("Access-Control-Request-Method", http.MethodGet),
			withHeader("Access-Control-Request-Headers", desktopauth.HeaderName))
		assertRoute(t, response, routeWant{http.StatusForbidden, plainText, "forbidden\n"})
		assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))
	})

	t.Run("the packaged Windows origin can preflight", func(t *testing.T) {
		t.Parallel()
		response := routeCall(router, http.MethodOptions, route, "", withoutToken,
			withHeader("Origin", "http://wails.localhost"),
			withHeader("Access-Control-Request-Method", http.MethodGet),
			withHeader("Access-Control-Request-Headers", desktopauth.HeaderName))
		assert.Equal(t, http.StatusNoContent, response.Code)
		assert.Equal(t, "http://wails.localhost", response.Header().Get("Access-Control-Allow-Origin"))
		assert.Equal(t, "GET, POST", response.Header().Get("Access-Control-Allow-Methods"))
	})

	t.Run("another site without the token learns nothing", func(t *testing.T) {
		t.Parallel()
		response := routeCall(router, http.MethodGet, route, "", withoutToken, withHeader("Origin", "https://other.example"))
		assertRoute(t, response, routeWant{http.StatusUnauthorized, plainText, "unauthorized\n"})
		assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))
	})

	// The shared middleware still answers every origin once the token is
	// present. P01 retires this; until then an adapter move must not change it.
	t.Run("a token holder gets the shared CORS headers", func(t *testing.T) {
		t.Parallel()
		response := routeCall(router, http.MethodGet, route, "", withHeader("Origin", "https://other.example"))
		assert.Equal(t, http.StatusOK, response.Code)
		assert.Equal(t, "https://other.example", response.Header().Get("Access-Control-Allow-Origin"))
		assert.Equal(t, "true", response.Header().Get("Access-Control-Allow-Credentials"))
		assert.Equal(t, "GET, POST, PUT, PATCH, DELETE, OPTIONS", response.Header().Get("Access-Control-Allow-Methods"))
	})

	t.Run("OPTIONS with the token never reaches a route", func(t *testing.T) {
		t.Parallel()
		response := routeCall(router, http.MethodOptions, route, "")
		assert.Equal(t, http.StatusNoContent, response.Code)
		assert.Empty(t, response.Header().Get("Allow"))
		assert.Empty(t, response.Body.String())
	})

	t.Run("only the tool-server sign-in return path skips the token", func(t *testing.T) {
		t.Parallel()
		response := routeCall(router, http.MethodGet, "/api/mcp/oauth/callback", "", withoutToken)
		assertRoute(t, response, routeWant{http.StatusBadRequest, plainText, "state missing\n"})

		for _, path := range []string{"/auth/callback", "/api/mcp/oauth/callback/", "/api/mcp/oauth/start", "/api/mcp/oauth/bootstrap"} {
			response := routeCall(router, http.MethodGet, path, "", withoutToken)
			assert.Equal(t, http.StatusUnauthorized, response.Code, path)
		}
	})
}

func TestDesktopRouterProjectScope(t *testing.T) {
	t.Parallel()
	service := projects.NewService(t.TempDir(), "")
	local, err := service.CreateProject(t.Context(), systemUserID, "local")
	require.NoError(t, err)
	foreign, err := service.CreateProject(t.Context(), 7, "foreign")
	require.NoError(t, err)
	router := desktopRouter(t, &app{cfg: &config.Config{}, singleUser: true, projectsService: service})
	list := routeCall(router, http.MethodGet, "/api/projects?userId=7&usage=false", "")
	assertRoute(t, list, routeWant{status: 200, contentType: jsonType})
	assert.Contains(t, list.Body.String(), local.ID)
	assert.NotContains(t, list.Body.String(), foreign.ID)
	assertRoute(t, routeCall(router, http.MethodGet, "/api/projects/"+local.ID+"/tree", ""), routeWant{status: 200, contentType: jsonType})
	assertRoute(t, routeCall(router, http.MethodGet, "/api/projects/"+foreign.ID+"/tree?userId=7", ""), routeWant{404, plainText, "not found\n"})
}

func TestDesktopRouterMemoryAccess(t *testing.T) {
	t.Parallel()
	for _, auth := range []bool{false, true} {
		router := desktopRouter(t, &app{cfg: &config.Config{Auth: config.AuthConfig{Enabled: auth}}, singleUser: true})
		for _, path := range []string{"/api/observability/memory", "/api/observability/memory/"} {
			got := routeCall(router, http.MethodGet, path, "")
			if auth {
				assertRoute(t, got, routeWant{401, plainText, "unauthorized\n"})
				assert.Equal(t, `Bearer realm="sio"`, got.Header().Get("WWW-Authenticate"))
				continue
			}
			assertRoute(t, got, routeWant{status: 200, contentType: jsonType})
			assert.Contains(t, got.Body.String(), "/api/observability/memory/graph")
		}
	}
}
