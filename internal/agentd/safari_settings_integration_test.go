//go:build darwin

package agentd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"manifold/internal/config"
	"manifold/internal/desktop"
	"manifold/internal/desktopauth"
)

// TestSignedSafariSettings runs against an isolated signed test double only.
// No desktop token goes to the JS process, just the loopback asset server URL.
func TestSignedSafariSettings(t *testing.T) {
	if os.Getenv("MANIFOLD_SIGNED_SETTINGS_TEST") != "1" {
		t.Skip("run extensions/browser/tests/settings.sh")
	}
	root, err := filepath.Abs("../..")
	require.NoError(t, err)
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	cmd := exec.CommandContext(t.Context(), "bash", filepath.Join(root, "extensions/browser/tests/settings.sh"), "--fixture", home)
	out, err := cmd.Output()
	require.NoError(t, err)
	require.Len(t, out, 40)
	t.Setenv("MANIFOLD_SAFARI_CDHASH", string(out))
	t.Setenv("HOME", home)
	a := &app{cfg: &config.Config{}}
	a.cfg.Browser.Enabled = true
	a.cfg.Browser.Safari.Enabled = true
	token, err := desktopauth.GenerateToken()
	require.NoError(t, err)
	var checks atomic.Int32
	routes := http.NewServeMux()
	routes.HandleFunc("/api/browser/settings", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	routes.HandleFunc("/api/browser/safari/health", func(w http.ResponseWriter, r *http.Request) {
		if checks.Add(1) == 2 {
			// Simulate an uninstalled probe after a successful check.
			path := filepath.Join(home, "Applications", "ManifoldProbe.app")
			if err := os.Rename(path, path+".removed"); err != nil {
				t.Error(err)
			}
		}
		a.safariHealthCheck(w, r)
	})
	backend := httptest.NewServer(desktopAccessHandler(token, false, routes))
	defer backend.Close()
	proxy, err := desktop.NewHandler(desktop.Options{BackendURL: backend.URL, AccessToken: token})
	require.NoError(t, err)
	ui := httptest.NewServer(proxy)
	defer ui.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd = exec.CommandContext(ctx, "node_modules/.bin/vitest", "run", "tests/safari-settings-integration.spec.ts")
	cmd.Dir = filepath.Join(root, "web/agentd-ui")
	cmd.Env = append(os.Environ(), "MANIFOLD_TEST_SETTINGS_URL="+ui.URL, "VITE_AGENT_API_BASE_URL=/api")
	log, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", log)
	require.EqualValues(t, 2, checks.Load())
}
