package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agentd"
	"manifold/internal/desktop/ui"
	"manifold/internal/desktopauth"
	"manifold/internal/desktoptest"
)

// TestPrivateBridge starts the real desktop backend and asset handler without
// a discovery record. A subprocess contains process-wide policy and fixtures.
func TestPrivateBridge(t *testing.T) {
	if os.Getenv(desktoptest.ScenarioEnv) != desktoptest.Delegation {
		p := newProvider(
			step{Delegate: true}, step{Text: "editor response"}, step{Text: scriptedReply},
			step{Delegate: true}, step{Text: "editor response"}, step{Text: scriptedReply},
		)
		t.Cleanup(p.Close)
		root := fixtureRoot(t)
		exe, err := os.Executable()
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPrivateBridge$")
		cmd.Env = desktoptest.Environ(desktoptest.Delegation, root, p.endpoint())
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", output)
		require.True(t, p.delegated(), "expected a separate editor call and a tool result delivered to the parent, %d calls", p.served())
		return
	}
	require.NoError(t, desktoptest.Prepare())
	token, err := desktopauth.GenerateToken()
	require.NoError(t, err)
	server, err := agentd.Start(t.Context(), agentd.ServerOptions{LoopbackOnly: true, RandomPort: true, AccessToken: token, SingleUser: true})
	require.NoError(t, err)
	shutdown := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, server.Shutdown(ctx))
	}
	t.Cleanup(shutdown)
	require.True(t, strings.HasPrefix(server.URL(), "http://127.0.0.1:"))
	client := &http.Client{Timeout: time.Second * 4}
	direct, err := client.Get(server.URL() + "/api/status")
	require.NoError(t, err)
	require.NoError(t, direct.Body.Close())
	require.Equal(t, http.StatusUnauthorized, direct.StatusCode)
	handler, err := ui.NewHandler(ui.Options{BackendURL: server.URL(), AccessToken: token})
	require.NoError(t, err)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/chat/sessions", nil))
	require.Equal(t, http.StatusOK, response.Code, "%s", response.Body.String())
	var sessions []struct{ ID, Kind string }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &sessions))
	require.Len(t, sessions, 1)
	require.Equal(t, "pulse", sessions[0].Kind)
	// A new profile opens the Pulse Agent chat, which has no project.
	for _, session := range []string{"private-bridge", sessions[0].ID} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/agent/run?stream=0", strings.NewReader(`{"prompt":"Edit my draft","session_id":"`+session+`","memory_enabled":false}`))
		req.Header.Set("Content-Type", "application/json")
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		require.Equal(t, http.StatusOK, response.Code, "%s", response.Body.String())
		require.Contains(t, response.Body.String(), scriptedReply)
		require.False(t, strings.Contains(response.Body.String(), token), "token in reply")
	}
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	assertPrivateProfile(t, home)
	endpoint := server.URL()
	shutdown()
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusBadGateway, response.Code)
	require.False(t, strings.Contains(response.Body.String(), token))
	require.False(t, strings.Contains(response.Body.String(), endpoint))
}

func assertPrivateProfile(t *testing.T, home string) {
	t.Helper()
	root := filepath.Join(home, ".manifold")
	require.NoFileExists(t, filepath.Join(root, "desktop-api.json"))
	require.NoDirExists(t, filepath.Join(root, "skills", "manifold-api"))
	require.FileExists(t, filepath.Join(root, "skills", "warpp-workflow-authoring", "SKILL.md"))
}
