package chat

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSessionsHandlerOptionsSendsNoCORSHeaders(t *testing.T) {
	handler := SessionsHandler(SessionHandlerDeps{})
	req := httptest.NewRequest(http.MethodOptions, "/api/chat/sessions", nil)
	req.Header.Set("Origin", "https://example.invalid")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("Access-Control-Allow-Origin=%q, want none", got)
	}
}

func TestSessionsHandlerReportsUnauthorizedAccess(t *testing.T) {
	handler := SessionsHandler(SessionHandlerDeps{AuthEnabled: true})
	req := httptest.NewRequest(http.MethodGet, "/api/chat/sessions", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want %d", rec.Code, http.StatusUnauthorized)
	}
}
