package desktopauth

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStreamPreflight(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, origin, method, headers string
		status                        int
	}{
		{"allowed", "http://wails.localhost", "POST", "content-type, x-manifold-desktop-token", 204},
		{"events", "http://wails.localhost", "GET", HeaderName, 204},
		{"hostile", "https://evil.example", "GET", HeaderName, 403},
		{"opaque", "null", "GET", HeaderName, 403},
		{"suffix", "http://wails.localhost.evil.example", "GET", HeaderName, 403},
		{"method", "http://wails.localhost", "DELETE", HeaderName, 403},
		{"header", "http://wails.localhost", "GET", HeaderName + ", Authorization", 403},
		{"no token header", "http://wails.localhost", "GET", "Accept", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := Middleware("secret", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("preflight reached backend") }))
			r := httptest.NewRequest(http.MethodOptions, "/agent/run", nil)
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Access-Control-Request-Method", tc.method)
			r.Header.Set("Access-Control-Request-Headers", tc.headers)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status = %d", w.Code)
			}
			if tc.status == 204 && w.Header().Get("Access-Control-Allow-Origin") != tc.origin {
				t.Fatal("missing allowed origin")
			}
			if tc.status == 403 && w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("untrusted origin allowed")
			}
		})
	}
}

func TestDirectStreamDeliversBeforeHandlerReturns(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	srv := httptest.NewServer(Middleware("secret", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})))
	defer srv.Close()
	defer close(release)
	client := srv.Client()
	client.Timeout = 3 * time.Second
	for _, token := range []string{"", "wrong", "secret"} {
		r, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		r.Header.Set("Origin", "http://wails.localhost")
		r.Header.Set(HeaderName, token)
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != "http://wails.localhost" {
			t.Fatal("missing CORS header")
		}
		if token != "secret" {
			resp.Body.Close()
			if resp.StatusCode != 401 {
				t.Fatal("missing or invalid token accepted")
			}
			continue
		}
		line, err := bufio.NewReader(resp.Body).ReadString('\n')
		resp.Body.Close()
		if err != nil || line != "data: first\n" {
			t.Fatalf("first chunk unavailable before completion: %q, %v", line, err)
		}
	}
}

func TestGenerateToken(t *testing.T) {
	t.Parallel()

	first, err := GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}
	second, err := GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}
	if len(first) < 40 {
		t.Fatalf("token length = %d, want at least 40", len(first))
	}
	if first == second {
		t.Fatal("generated tokens must be unique")
	}
}

func TestMiddleware(t *testing.T) {
	t.Parallel()

	protected := Middleware("secret", http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusNoContent)
	}))

	tests := []struct {
		name   string
		token  string
		status int
	}{
		{name: "missing", status: http.StatusUnauthorized},
		{name: "incorrect", token: "not-secret", status: http.StatusUnauthorized},
		{name: "authorized", token: "secret", status: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			request := httptest.NewRequest(http.MethodGet, "/api/status", nil)
			if test.token != "" {
				request.Header.Set(HeaderName, test.token)
			}
			response := httptest.NewRecorder()
			protected.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
		})
	}
}

func TestMiddlewareWithoutTokenPassesThrough(t *testing.T) {
	t.Parallel()

	handler := Middleware("", http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusAccepted)
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestVerifiedIsScopedToAuthenticatedRequest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, token string
		verified    bool
	}{
		{"authenticated", "fixture", true},
		{"pass-through", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/status", nil)
			r.Header.Set(HeaderName, "fixture")
			if Verified(r) {
				t.Fatal("an unchecked token must not mark the caller verified")
			}
			called := false
			h := Middleware(tc.token, http.HandlerFunc(func(_ http.ResponseWriter, next *http.Request) {
				called = true
				if Verified(next) != tc.verified {
					t.Errorf("Verified = %t, want %t", Verified(next), tc.verified)
				}
			}))
			h.ServeHTTP(httptest.NewRecorder(), r)
			if !called || Verified(r) {
				t.Fatalf("handler called = %t, original request verified = %t", called, Verified(r))
			}
		})
	}
}

func TestBackendURL(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"http://127.0.0.1:1", "http://[::1]:65535/"} {
		target, err := BackendURL(raw, true)
		if err != nil || target.String() != raw {
			t.Errorf("loopback %q: %v", raw, err)
		}
	}
	for _, raw := range []string{"http://localhost:80", "https://127.0.0.1:12", "http://127.0.0.1:0", "http://127.0.0.1:1?", "http://127.0.0.1:22/x", "http://127.0.0.1:2/%2F", "http://user@127.0.0.1:100", "http://127.0.0.1:65536", "http://[::1%25foo]:5000", "http://127.0.0.1", "http://evil.example:8080", "http://127.0.0.1:3000#token"} {
		if _, err := BackendURL(raw, true); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := BackendURL("https://example.test", false); err != nil {
		t.Fatal(err)
	}
}
