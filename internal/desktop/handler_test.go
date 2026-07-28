package desktop

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewHandlerRoutesFrontendAndBackend(t *testing.T) {
	t.Parallel()

	backend := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Content-Type", "text/plain")
		_, _ = response.Write([]byte("backend:" + request.URL.Path))
	}))
	t.Cleanup(backend.Close)

	handler, err := NewHandler(Options{BackendURL: backend.URL})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}

	tests := []struct {
		name     string
		path     string
		contains string
	}{
		{name: "SPA route", path: "/chat", contains: `data-host="desktop"`},
		{name: "API route", path: "/api/status", contains: "backend:/api/status"},
		{name: "agent route", path: "/agent/run", contains: "backend:/agent/run"},
		{name: "speech route", path: "/stt", contains: "backend:/stt"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d", response.Code)
			}
			if !strings.Contains(response.Body.String(), test.contains) {
				t.Fatalf("body %q does not contain %q", response.Body.String(), test.contains)
			}
		})
	}
}

func TestNewHandlerRejectsInvalidBackendURL(t *testing.T) {
	t.Parallel()

	for _, backendURL := range []string{"localhost:32180", "file:///tmp/manifold.sock", "://invalid"} {
		backendURL := backendURL
		t.Run(backendURL, func(t *testing.T) {
			t.Parallel()
			if _, err := NewHandler(Options{BackendURL: backendURL}); err == nil {
				t.Fatal("expected invalid backend URL error")
			}
		})
	}
}

func TestNewHandlerReportsUnavailableBackend(t *testing.T) {
	t.Parallel()

	handler, err := NewHandler(Options{BackendURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if response.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadGateway)
	}
	if !strings.Contains(response.Body.String(), "backend is unavailable") {
		t.Fatalf("unexpected body: %q", response.Body.String())
	}
}

func TestNewHandlerInjectsDesktopToken(t *testing.T) {
	t.Parallel()

	backend := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Manifold-Desktop-Token") != "secret" {
			http.Error(response, "missing token", http.StatusUnauthorized)
			return
		}
		response.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(backend.Close)

	handler, err := NewHandler(Options{BackendURL: backend.URL, AccessToken: "secret"})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}
