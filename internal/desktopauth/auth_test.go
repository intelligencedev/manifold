package desktopauth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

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
