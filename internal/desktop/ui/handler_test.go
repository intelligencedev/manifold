package ui

import (
	"io"
	"manifold/internal/desktopauth"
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

func TestNewHandlerReportsBackendPort(t *testing.T) {
	t.Parallel()

	handler, err := NewHandler(Options{BackendURL: "http://127.0.0.1:54321"})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, runtimeInfoPath, nil))

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if got, want := response.Header().Get("Content-Type"), "application/json"; got != want {
		t.Fatalf("Content-Type = %q, want %q", got, want)
	}
	if got, want := strings.TrimSpace(response.Body.String()), `{"host":"127.0.0.1","port":"54321"}`; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestNewHandlerReportsDefaultBackendPort(t *testing.T) {
	t.Parallel()

	tests := []struct {
		backendURL string
		port       string
	}{
		{backendURL: "http://manifold.example", port: "80"},
		{backendURL: "https://manifold.example", port: "443"},
	}
	for _, test := range tests {
		test := test
		t.Run(test.backendURL, func(t *testing.T) {
			t.Parallel()
			handler, err := NewHandler(Options{BackendURL: test.backendURL})
			if err != nil {
				t.Fatalf("NewHandler() error = %v", err)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, runtimeInfoPath, nil))

			if got, want := strings.TrimSpace(response.Body.String()), `{"host":"manifold.example","port":"`+test.port+`"}`; got != want {
				t.Fatalf("body = %q, want %q", got, want)
			}
		})
	}
}

func TestNewHandlerReportsIPv6BackendHost(t *testing.T) {
	t.Parallel()

	handler, err := NewHandler(Options{BackendURL: "http://[::1]:54321"})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, runtimeInfoPath, nil))

	if got, want := strings.TrimSpace(response.Body.String()), `{"host":"::1","port":"54321"}`; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestNewHandlerRejectsRuntimeInfoWrites(t *testing.T) {
	t.Parallel()

	handler, err := NewHandler(Options{BackendURL: "http://127.0.0.1:54321"})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, runtimeInfoPath, nil))

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
	if got, want := response.Header().Get("Allow"), http.MethodGet; got != want {
		t.Fatalf("Allow = %q, want %q", got, want)
	}
}

func TestNewHandlerKeepsTheAccessTokenItAdds(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(response, request.Header.Get(desktopauth.HeaderName))
	}))
	t.Cleanup(backend.Close)
	handler, err := NewHandler(Options{BackendURL: backend.URL, AccessToken: "secret"})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}

	// A proxy drops every header that Connection names.
	request := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	request.Header.Set("Connection", desktopauth.HeaderName)
	request.Header.Set(desktopauth.HeaderName, "forged")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if got := response.Body.String(); got != "secret" {
		t.Fatalf("backend received token %q, want the host's", got)
	}
}

func TestTokenRequiresPrivateLoopbackOrigin(t *testing.T) {
	t.Parallel()
	for _, origin := range []string{"http://localhost:5000", "http://127.0.0.1:1234/path", "http://example.test", "http://127.0.0.1:42?secret=x", "http://[::1]:0"} {
		if _, err := NewHandler(Options{BackendURL: origin, AccessToken: "secret"}); err == nil {
			t.Errorf("accepted %q", origin)
		}
	}
}

func TestClosedBridgeCannotForwardToLiveListener(t *testing.T) {
	t.Parallel()
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("revoked request reached listener") }))
	defer target.Close()
	stopped := make(chan struct{})
	handler, err := NewHandler(Options{BackendURL: target.URL, AccessToken: "fixture", Stopped: stopped})
	if err != nil {
		t.Fatal(err)
	}
	close(stopped)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rr.Code != http.StatusBadGateway {
		t.Fatal(rr.Code)
	}
}
