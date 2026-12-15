package agentd

import (
	"net/http"
	"testing"

	"manifold/internal/config"
)

// The desktop app has one local owner. No account, sign-in or preference
// route exists, whatever the configuration says about authentication.
func TestRouterHasNoAccountRoutes(t *testing.T) {
	t.Parallel()
	for _, cfg := range []config.Config{{}, {Auth: config.AuthConfig{Enabled: true}}} {
		router := desktopRouter(t, &app{cfg: &cfg, singleUser: true})
		for _, path := range []string{"/api/me", "/api/me/preferences", "/api/me/preferences/project", "/api/users", "/api/users/1", "/auth/login", "/auth/callback", "/auth/logout"} {
			assertRoute(t, routeCall(router, http.MethodGet, path, ""), routeWant{http.StatusNotFound, plainText, notFoundPage})
		}
	}
}

// MASS was removed. Its study routes must not come back with a stray handler.
func TestRouterHasNoMassRoutes(t *testing.T) {
	t.Parallel()
	cfg := config.Config{}
	router := desktopRouter(t, &app{cfg: &cfg, singleUser: true})
	for _, path := range []string{"/api/mass/defaults", "/api/mass/studies", "/api/mass/studies/study-1", "/api/mass/studies/study-1/advance"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			assertRoute(t, routeCall(router, method, path, ""), routeWant{http.StatusNotFound, plainText, notFoundPage})
		}
	}
}

// Code QA was removed. Its run routes must not come back with a stray handler.
func TestRouterHasNoCodeQARoutes(t *testing.T) {
	t.Parallel()
	cfg := config.Config{}
	router := desktopRouter(t, &app{cfg: &cfg, singleUser: true})
	for _, path := range []string{"/api/codeqa/runs", "/api/codeqa/runs/run-1", "/api/codeqa/runs/run-1/events"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			assertRoute(t, routeCall(router, method, path, ""), routeWant{http.StatusNotFound, plainText, notFoundPage})
		}
	}
}
