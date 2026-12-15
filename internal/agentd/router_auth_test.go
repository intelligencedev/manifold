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
