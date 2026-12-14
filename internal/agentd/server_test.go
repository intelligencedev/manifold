package agentd

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"manifold/internal/desktopauth"
)

func TestStartRejectsInvalidContext(t *testing.T) {
	if _, err := Start(nil, ServerOptions{}); err == nil { //nolint:staticcheck // a nil context is the case under test
		t.Fatal("expected nil context error")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Start(ctx, ServerOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Start() error = %v, want context canceled", err)
	}
}

func TestListenHTTPOnHostUsesLoopback(t *testing.T) {
	listener, bindAddr, err := listenHTTPOnHost(0, "127.0.0.1")
	if err != nil {
		t.Fatalf("listenHTTPOnHost() error = %v", err)
	}
	defer listener.Close()

	host, _, err := net.SplitHostPort(bindAddr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", bindAddr, err)
	}
	if host != "127.0.0.1" {
		t.Fatalf("host = %q, want loopback", host)
	}
}

func TestListenHTTPOnHostExactUsesRandomPort(t *testing.T) {
	listener, bindAddr, err := listenHTTPOnHostExact(0, "127.0.0.1")
	if err != nil {
		t.Fatalf("listenHTTPOnHostExact() error = %v", err)
	}
	defer listener.Close()

	host, port, err := net.SplitHostPort(bindAddr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", bindAddr, err)
	}
	if host != "127.0.0.1" || port == "0" || port == "" {
		t.Fatalf("address = %q, want loopback random port", bindAddr)
	}
}

func TestDesktopAccessHandler(t *testing.T) {
	next := http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusNoContent)
	})
	handler := desktopAccessHandler("secret", false, next)

	tests := []struct {
		name   string
		path   string
		token  string
		status int
	}{
		{name: "API denied", path: "/api/status", status: http.StatusUnauthorized},
		{name: "API authorized", path: "/api/status", token: "secret", status: http.StatusNoContent},
		{name: "login callback denied", path: "/auth/callback", status: http.StatusUnauthorized},
		{name: "MCP callback", path: "/api/mcp/oauth/callback", status: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			if test.token != "" {
				request.Header.Set(desktopauth.HeaderName, test.token)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
		})
	}
}

func TestDesktopAccessHandlerAllowsWebAuthCallbackWhenConfigured(t *testing.T) {
	next := http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodGet, "/auth/callback", nil)
	response := httptest.NewRecorder()
	desktopAccessHandler("secret", true, next).ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}

func TestServerLifecycle(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	server := &Server{
		httpServer: &http.Server{Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
			response.WriteHeader(http.StatusNoContent)
		})},
		listener:     listener,
		baseURL:      "http://" + listener.Addr().String(),
		done:         make(chan error, 1),
		serveStopped: make(chan struct{}),
		cancel:       cancel,
	}
	server.serve(ctx)

	if server.URL() == "" {
		t.Fatal("URL() returned an empty URL")
	}
	response, err := http.Get(server.URL())
	if err != nil {
		t.Fatalf("GET server: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d", response.StatusCode)
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), time.Second)
	defer shutdownCancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
	if err := server.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("second Shutdown() error = %v", err)
	}

	select {
	case err := <-server.Done():
		if err != nil {
			t.Fatalf("Done() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not stop")
	}
}

func TestNilServerAccessors(t *testing.T) {
	var server *Server
	if got := server.URL(); got != "" {
		t.Fatalf("URL() = %q", got)
	}
	if got := server.Done(); got != nil {
		t.Fatal("Done() should return nil")
	}
	if err := server.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
}
