package mcpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/tools"
)

func TestMCPServerPoolRegisterFromConfigAttemptsTokenlessHTTPServer(t *testing.T) {
	t.Parallel()

	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "test server intentionally rejects the MCP handshake", http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)

	cfg := &config.Config{
		MCP: config.MCPConfig{
			Servers: []config.MCPServerConfig{{
				Name: "unauthenticated-http",
				URL:  server.URL,
			}},
		},
	}
	pool := NewMCPServerPool(cfg, nil, nil)
	t.Cleanup(pool.shared.Close)

	require.NoError(t, pool.RegisterFromConfig(context.Background(), tools.NewRegistry()))
	require.Positive(t, requests.Load(), "tokenless HTTP MCP server was skipped instead of contacted")
}

func TestMCPServerPool_RequiresPerUserMCP(t *testing.T) {
	tests := []struct {
		name     string
		cfg      *config.Config
		expected bool
	}{
		{
			name:     "nil config",
			cfg:      nil,
			expected: false,
		},
		{
			name: "simple mode - auth disabled",
			cfg: &config.Config{
				Auth: config.AuthConfig{Enabled: false},
				MCP: config.MCPConfig{
					Servers: []config.MCPServerConfig{{Name: "pd", PathDependent: true}},
				},
			},
			expected: false,
		},
		{
			name: "auth enabled without path-dependent servers",
			cfg: &config.Config{
				Auth: config.AuthConfig{Enabled: true},
			},
			expected: false,
		},
		{
			name: "auth enabled with path-dependent servers",
			cfg: &config.Config{
				Auth: config.AuthConfig{Enabled: true},
				MCP: config.MCPConfig{
					Servers: []config.MCPServerConfig{{Name: "pd", PathDependent: true}},
				},
			},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var pool *MCPServerPool
			if tt.cfg == nil {
				pool = &MCPServerPool{}
			} else {
				pool = NewMCPServerPool(tt.cfg, nil, nil)
			}
			if got := pool.RequiresPerUserMCP(); got != tt.expected {
				t.Errorf("RequiresPerUserMCP() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestMCPServerPool_ResolveServerConfig(t *testing.T) {
	pool := &MCPServerPool{}

	srv := config.MCPServerConfig{
		Name:    "chrome-devtools",
		Command: "docker",
		Args: []string{
			"run",
			"-v",
			"{{PROJECT_DIR}}:/app/files",
			"--workdir",
			"{{PROJECT_DIR}}",
		},
		Env: map[string]string{
			"PROJECT_PATH": "{{PROJECT_DIR}}",
			"HOME":         "/home/user",
		},
		Workdir: "{{PROJECT_DIR}}",
		ToolDefaults: map[string]map[string]any{
			"take_screenshot": {
				"filePath": "{{PROJECT_DIR}}/.manifold/screenshots/screenshot-{{TIMESTAMP}}.png",
			},
		},
	}

	resolved := pool.resolveServerConfig(srv, "/tmp/workspace/user1/project-abc")

	// Check args expansion
	expectedArgs := []string{
		"run",
		"-v",
		"/tmp/workspace/user1/project-abc:/app/files",
		"--workdir",
		"/tmp/workspace/user1/project-abc",
	}
	if len(resolved.Args) != len(expectedArgs) {
		t.Fatalf("Args length mismatch: got %d, want %d", len(resolved.Args), len(expectedArgs))
	}
	for i, arg := range resolved.Args {
		if arg != expectedArgs[i] {
			t.Errorf("Args[%d] = %q, want %q", i, arg, expectedArgs[i])
		}
	}

	// Check env expansion
	if resolved.Env["PROJECT_PATH"] != "/tmp/workspace/user1/project-abc" {
		t.Errorf("Env[PROJECT_PATH] = %q, want %q", resolved.Env["PROJECT_PATH"], "/tmp/workspace/user1/project-abc")
	}
	if resolved.Env["HOME"] != "/home/user" {
		t.Errorf("Env[HOME] = %q, want %q (should not be modified)", resolved.Env["HOME"], "/home/user")
	}
	if resolved.Workdir != "/tmp/workspace/user1/project-abc" {
		t.Errorf("Workdir = %q, want project dir", resolved.Workdir)
	}
	if got := resolved.ToolDefaults["take_screenshot"]["filePath"]; got != "/tmp/workspace/user1/project-abc/.manifold/screenshots/screenshot-{{TIMESTAMP}}.png" {
		t.Errorf("tool default filePath = %q", got)
	}

	// Check original is not modified
	if srv.Args[2] != "{{PROJECT_DIR}}:/app/files" {
		t.Error("Original config was modified")
	}
}

func TestMCPServerPool_SimpleMode_SkipsPerUserSetup(t *testing.T) {
	cfg := &config.Config{
		Auth: config.AuthConfig{Enabled: false},
		MCP: config.MCPConfig{
			Servers: []config.MCPServerConfig{
				{Name: "test", PathDependent: true},
			},
		},
	}

	pool := NewMCPServerPool(cfg, nil, nil)

	// In simple mode, EnsureUserSession should be a no-op
	err := pool.EnsureUserSession(context.Background(), nil, 123, "project-1", "/tmp/ws")
	if err != nil {
		t.Errorf("EnsureUserSession() error = %v, want nil", err)
	}

	if got := len(pool.perUser); got != 0 {
		t.Errorf("len(pool.perUser) = %d, want 0", got)
	}
}

func TestMCPServerPool_PathDependentServerCategorization(t *testing.T) {
	cfg := &config.Config{
		MCP: config.MCPConfig{
			Servers: []config.MCPServerConfig{
				{Name: "shared1", PathDependent: false},
				{Name: "shared2", PathDependent: false},
				{Name: "peruser1", PathDependent: true},
				{Name: "peruser2", PathDependent: true},
			},
		},
	}

	pool := NewMCPServerPool(cfg, nil, nil)

	if len(pool.pathDependentServers) != 2 {
		t.Errorf("pathDependentServers count = %d, want 2", len(pool.pathDependentServers))
	}

	names := make(map[string]bool)
	for _, srv := range pool.pathDependentServers {
		names[srv.Name] = true
	}
	if !names["peruser1"] || !names["peruser2"] {
		t.Error("Expected peruser1 and peruser2 in pathDependentServers")
	}
}

func TestMCPServerPool_UserSessionTracking(t *testing.T) {
	pool := &MCPServerPool{perUser: make(map[int64]*userMCPState)}

	if _, exists := pool.perUser[1]; exists {
		t.Error("Expected no session for user 1")
	}

	pool.perUser[1] = &userMCPState{
		projectID:     "proj-a",
		workspacePath: "/tmp/ws/1",
		lastAccess:    time.Now(),
		manager:       NewManager(),
	}

	state, exists := pool.perUser[1]
	if !exists {
		t.Fatal("Expected session for user 1")
	}
	if state.projectID != "proj-a" {
		t.Errorf("state.projectID = %q, want %q", state.projectID, "proj-a")
	}
	if got := len(pool.perUser); got != 1 {
		t.Errorf("len(pool.perUser) = %d, want 1", got)
	}
}

func TestMCPServerPool_ReapIdleSessionsNotifiesToolsChanged(t *testing.T) {
	pool := &MCPServerPool{
		perUser: map[int64]*userMCPState{
			1: {
				manager:    NewManager(),
				lastAccess: time.Now().Add(-time.Hour),
				toolNames:  []string{"dynamic_tool"},
			},
		},
	}
	calls := 0
	pool.SetToolsChangedCallback(func() { calls++ })

	pool.reapIdleSessions(tools.NewRegistry(), time.Minute)

	if calls != 1 {
		t.Fatalf("expected tools changed callback once, got %d", calls)
	}
	if len(pool.perUser) != 0 {
		t.Fatalf("expected idle session to be removed, got %d", len(pool.perUser))
	}
}

func TestPoolCloseJoinsReaperAndRejectsRestart(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	cfg.Auth.Enabled = true
	cfg.MCP.Servers = []config.MCPServerConfig{{Name: "local", PathDependent: true}}
	pool := NewMCPServerPool(cfg, nil, nil)
	reg := tools.NewRegistry()
	pool.perUser[7] = &userMCPState{manager: NewManager(), projectID: "p", lastAccess: time.Now()}
	pool.StartReaper(t.Context(), reg, time.Millisecond, time.Hour)
	pool.Close()
	pool.Close()
	require.Empty(t, pool.perUser)
	require.ErrorIs(t, pool.RegisterFromConfig(t.Context(), reg), context.Canceled)
	require.ErrorIs(t, pool.EnsureUserSession(t.Context(), reg, 7, "p", "path"), context.Canceled)
}
