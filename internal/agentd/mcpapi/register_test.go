package mcpapi

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/persistence"
)

// A remote MCP server that needs no credential is an ordinary configuration —
// an endpoint on a private network, behind a tunnel, or fronted by a proxy that
// authenticates for it. Registration used to skip any URL server with no token,
// which meant its tools never reached the tool registry and never appeared in
// the specialist tool picker, while "Test connection" (a separate probe that has
// no such gate) reported the server healthy and listed its tools. These pin the
// distinction the gate is now drawn on: OAuth CONFIGURED but unfinished defers;
// nothing else does.
func TestAwaitsOAuth(t *testing.T) {
	cases := []struct {
		name   string
		server persistence.MCPServer
		want   bool
	}{
		{
			name:   "local stdio server is never awaiting oauth",
			server: persistence.MCPServer{Command: "docker"},
			want:   false,
		},
		{
			name:   "remote with no credential and no oauth config registers",
			server: persistence.MCPServer{URL: "http://192.168.1.47:32182/mcp"},
			want:   false,
		},
		{
			name: "remote with a bearer token registers",
			server: persistence.MCPServer{
				URL:         "https://example.com/mcp",
				BearerToken: "secret",
			},
			want: false,
		},
		{
			name: "oauth client id but no token yet defers",
			server: persistence.MCPServer{
				URL:           "https://example.com/mcp",
				OAuthClientID: "client-123",
			},
			want: true,
		},
		{
			name: "oauth provider but no token yet defers",
			server: persistence.MCPServer{
				URL:           "https://example.com/mcp",
				OAuthProvider: "dynamic",
			},
			want: true,
		},
		{
			name: "oauth configured and authorized registers",
			server: persistence.MCPServer{
				URL:              "https://example.com/mcp",
				OAuthClientID:    "client-123",
				OAuthAccessToken: "token",
			},
			want: false,
		},
		{
			// Whitespace is what a pasted-then-cleared field leaves behind; it
			// must not read as "OAuth is configured" and strand the server.
			name: "blank oauth fields do not count as configured",
			server: persistence.MCPServer{
				URL:           "https://example.com/mcp",
				OAuthClientID: "   ",
				OAuthProvider: "\t",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AwaitsOAuth(tc.server); got != tc.want {
				t.Fatalf("AwaitsOAuth() = %v, want %v", got, tc.want)
			}
		})
	}
}

// registerCapture records what registerServer forwarded, so the tests below can
// assert on the branch taken rather than on log output.
type registerCapture struct {
	registered []config.MCPServerConfig
	removed    []string
	refreshed  int
	toolsRerun int
}

func (c *registerCapture) deps() ServerHandlerDeps {
	return ServerHandlerDeps{
		RefreshAndConvert: func(_ context.Context, s persistence.MCPServer) (config.MCPServerConfig, bool, error) {
			c.refreshed++
			return config.MCPServerConfig{Name: s.Name, URL: s.URL}, false, nil
		},
		Register: func(_ context.Context, cfg config.MCPServerConfig) error {
			c.registered = append(c.registered, cfg)
			return nil
		},
		Remove:       func(name string) { c.removed = append(c.removed, name) },
		RefreshTools: func() { c.toolsRerun++ },
	}
}

func TestRegisterServerConnectsUnauthenticatedRemote(t *testing.T) {
	capture := &registerCapture{}
	server := persistence.MCPServer{Name: "comfy", URL: "http://192.168.1.47:32182/mcp"}

	registerServer(httptest.NewRequest(http.MethodPost, "/api/mcp/servers", nil), capture.deps(), server)

	if len(capture.registered) != 1 {
		t.Fatalf("registered %d servers, want 1 — an unauthenticated remote must connect", len(capture.registered))
	}
	if capture.registered[0].URL != server.URL {
		t.Fatalf("registered URL = %q, want %q", capture.registered[0].URL, server.URL)
	}
	// The specialist tool picker reads the tool registry, so a registration
	// that never triggers the refresh leaves the tools invisible even though
	// the client connected.
	if capture.toolsRerun != 1 {
		t.Fatalf("tool refresh ran %d times, want 1", capture.toolsRerun)
	}
}

func TestRegisterServerDefersWhenOAuthIsConfiguredButUnfinished(t *testing.T) {
	capture := &registerCapture{}
	server := persistence.MCPServer{
		Name:          "remote-oauth",
		URL:           "https://example.com/mcp",
		OAuthClientID: "client-123",
	}

	registerServer(httptest.NewRequest(http.MethodPost, "/api/mcp/servers", nil), capture.deps(), server)

	if len(capture.registered) != 0 {
		t.Fatalf("registered %d servers, want 0 — OAuth is configured but unauthorized", len(capture.registered))
	}
	if capture.refreshed != 0 {
		t.Fatalf("refresh ran %d times, want 0", capture.refreshed)
	}
}

func TestRegisterServerStillConnectsLocalServers(t *testing.T) {
	capture := &registerCapture{}
	server := persistence.MCPServer{Name: "brave", Command: "docker"}

	registerServer(httptest.NewRequest(http.MethodPost, "/api/mcp/servers", nil), capture.deps(), server)

	if len(capture.registered) != 1 {
		t.Fatalf("registered %d servers, want 1", len(capture.registered))
	}
}

// The Settings toggle only means anything if a disabled server is never dialed.
// Before this gate, saving with disabled=true still connected the server — the
// flag was read at startup and nowhere else.
func TestRegisterServerSkipsDisabledServer(t *testing.T) {
	capture := &registerCapture{}
	server := persistence.MCPServer{Name: "comfy", URL: "http://192.168.1.47:32183/mcp", Disabled: true}

	registerServer(httptest.NewRequest(http.MethodPost, "/api/mcp/servers", nil), capture.deps(), server)

	if len(capture.registered) != 0 {
		t.Fatalf("registered %d servers, want 0 — a disabled server must not be dialed", len(capture.registered))
	}
	if capture.refreshed != 0 {
		t.Fatalf("token refresh ran %d times, want 0", capture.refreshed)
	}
}

// Disabling a running server has to drop its live session; leaving it up would
// keep its tools in the registry until the next restart.
func TestRegisterServerUnregistersOnDisable(t *testing.T) {
	capture := &registerCapture{}
	server := persistence.MCPServer{Name: "comfy", URL: "http://192.168.1.47:32183/mcp", Disabled: true}

	registerServer(httptest.NewRequest(http.MethodPut, "/api/mcp/servers/comfy", nil), capture.deps(), server)

	if len(capture.removed) != 1 || capture.removed[0] != "comfy" {
		t.Fatalf("removed = %v, want [comfy]", capture.removed)
	}
	if capture.toolsRerun != 1 {
		t.Fatalf("tool refresh ran %d times, want 1", capture.toolsRerun)
	}
}

// The response drove the row's label, so reporting "connected" for a server the
// API had just declined to connect made the toggle look like it had failed.
func TestSavedServerStatusReportsDisabled(t *testing.T) {
	failures := map[string]string{"broken": "exec failed"}
	for _, tc := range []struct {
		server persistence.MCPServer
		want   string
	}{
		{persistence.MCPServer{Name: "broken", Disabled: true}, "disabled"},
		{persistence.MCPServer{Name: "ok"}, "connected"},
		{persistence.MCPServer{Name: "broken"}, "error"},
	} {
		if got := savedServerStatus(tc.server, failures); got != tc.want {
			t.Fatalf("savedServerStatus(%+v) = %q, want %q", tc.server, got, tc.want)
		}
	}
}

// A failed registration removed the server's previous tools, so the
// discovery index must refresh even though the server did not connect.
func TestRegisterServerRefreshesToolsAfterFailure(t *testing.T) {
	capture := &registerCapture{}
	deps := capture.deps()
	deps.Register = func(context.Context, config.MCPServerConfig) error { return errors.New("exec failed") }
	registerServer(httptest.NewRequest(http.MethodPost, "/api/mcp/servers", nil), deps, persistence.MCPServer{Name: "broken", Command: "missing"})
	if capture.toolsRerun != 1 {
		t.Fatalf("tool refresh ran %d times, want 1", capture.toolsRerun)
	}
}

// Before the fix every enabled server was listed as connected, so a server
// whose binary was missing looked healthy while contributing no tools.
func TestListServersReportsRegistrationFailures(t *testing.T) {
	store := newFakeMCPStore()
	store.servers["broken"] = persistence.MCPServer{Name: "broken", Command: "missing"}
	store.servers["fine"] = persistence.MCPServer{Name: "fine", Command: "present"}
	deps := testDeps(store)
	deps.ConfigServers = func() []config.MCPServerConfig {
		return []config.MCPServerConfig{{Name: "configured", Command: "missing"}, {Name: "healthy", Command: "present"}}
	}
	deps.Failures = func() map[string]string {
		return map[string]string{"broken": "exec failed", "configured": "exec failed"}
	}
	rec := httptest.NewRecorder()
	ServersHandler(deps)(rec, httptest.NewRequest(http.MethodGet, "/api/mcp/servers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var got []ServerResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	for _, server := range got {
		status[server.Name] = server.Status
	}
	want := map[string]string{"broken": "error", "fine": "connected", "configured": "error", "healthy": "connected"}
	if !maps.Equal(status, want) {
		t.Fatalf("statuses = %v, want %v", status, want)
	}
	if strings.Contains(rec.Body.String(), "exec failed") {
		t.Fatal("failure text must stay in the log, not the response")
	}
}
