package agentd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPrepareChatTransportRefusesPreflight(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodOptions, "/api/prompt", nil)
	req.Header.Set("Origin", "https://example.invalid")
	rr := httptest.NewRecorder()

	_, ok := prepareChatTransport(rr, req, chatTransportOptions{})
	if ok {
		t.Fatal("expected a preflight not to decode a request")
	}
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status 405, got %d", rr.Code)
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected no CORS origin, got %q", got)
	}
}

func TestPrepareChatTransportDecodesAndNormalizesPostBody(t *testing.T) {
	t.Parallel()

	body := bytes.NewBufferString(`{"prompt":"hello","session_id":"   "}`)
	req := httptest.NewRequest(http.MethodPost, "/agent/run", body)
	rr := httptest.NewRecorder()

	decoded, ok := prepareChatTransport(rr, req, chatTransportOptions{})
	if !ok {
		t.Fatalf("expected POST body to decode: %d %s", rr.Code, rr.Body.String())
	}
	if decoded.Prompt != "hello" {
		t.Fatalf("expected prompt to decode, got %q", decoded.Prompt)
	}
	if decoded.SessionID != normalizeClientChatSessionID("default") {
		t.Fatalf("expected normalized default session, got %q", decoded.SessionID)
	}
}

func TestPrepareChatTransportAcceptsLegacyBotIDAlias(t *testing.T) {
	t.Parallel()

	body := bytes.NewBufferString(`{"prompt":"hello","bot_id":"legacy-target"}`)
	req := httptest.NewRequest(http.MethodPost, "/agent/run", body)
	rr := httptest.NewRecorder()

	decoded, ok := prepareChatTransport(rr, req, chatTransportOptions{})
	if !ok {
		t.Fatalf("expected POST body to decode: %d %s", rr.Code, rr.Body.String())
	}
	if decoded.RouteTarget != "legacy-target" {
		t.Fatalf("expected legacy bot_id to map to route target, got %q", decoded.RouteTarget)
	}
}
