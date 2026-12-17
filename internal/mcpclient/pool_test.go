package mcpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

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
	pool := NewMCPServerPool(cfg)
	t.Cleanup(pool.shared.Close)

	require.NoError(t, pool.RegisterFromConfig(context.Background(), tools.NewRegistry()))
	require.Positive(t, requests.Load(), "tokenless HTTP MCP server was skipped instead of contacted")
}

func TestPoolCloseRejectsRestart(t *testing.T) {
	t.Parallel()
	pool := NewMCPServerPool(&config.Config{})
	reg := tools.NewRegistry()
	pool.Close()
	pool.Close()
	require.ErrorIs(t, pool.RegisterFromConfig(t.Context(), reg), context.Canceled)
}
