package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/persistence"
)

type inspectorStore struct {
	persistence.LLMRequestStore
	request persistence.LLMRequest
}

func (s inspectorStore) GetLLMRequest(ctx context.Context, user *int64, id string) (persistence.LLMRequest, error) {
	if user == nil || *user != 7 || id != s.request.ID {
		return persistence.LLMRequest{}, persistence.ErrNotFound
	}
	return s.request, ctx.Err()
}
func (s inspectorStore) ListLLMRequestsForMessage(ctx context.Context, user *int64, session, message string) ([]persistence.LLMRequest, error) {
	if session != "chat" || message != "turn" || user == nil || *user != 7 {
		return nil, persistence.ErrNotFound
	}
	return []persistence.LLMRequest{s.request}, ctx.Err()
}
func TestInspectorProjection(t *testing.T) {
	t.Parallel()
	user := int64(7)
	deps := LLMRequestDeps{Store: inspectorStore{request: persistence.LLMRequest{ID: "call", Model: "fixture", Payload: json.RawMessage(`{"extra":{"api_key":"fixture-secret"},"messages":["test"]}`)}},
		Access:    func(http.ResponseWriter, *http.Request) (*int64, bool) { return &user, true },
		WriteJSON: func(w http.ResponseWriter, v any) { require.NoError(t, json.NewEncoder(w).Encode(v)) },
		StoreError: func(w http.ResponseWriter, r *http.Request, err error, _, _ string) {
			require.ErrorIs(t, err, persistence.ErrNotFound)
			http.NotFound(w, r)
		}}
	for _, tc := range []struct {
		method, id string
		status     int
	}{{"GET", "call", 200}, {"GET", "unknown", 404}, {"GET", "", 404}, {"OPTIONS", "call", 204}, {"POST", "call", 405}} {
		w := httptest.NewRecorder()
		LLMRequestContextHandler(deps)(w, httptest.NewRequest(tc.method, "/api/llm-requests/"+tc.id+"/context", nil))
		require.Equal(t, tc.status, w.Code)
		require.NotContains(t, w.Body.String(), "fixture-secret")
		if tc.status == 200 {
			require.Contains(t, w.Body.String(), "[REDACTED]")
			require.Contains(t, w.Body.String(), "messages")
		}
	}
	for _, tc := range []struct {
		method, id string
		status     int
	}{{"GET", "turn", 200}, {"GET", "unknown", 404}, {"GET", "", 404}, {"DELETE", "turn", 405}} {
		w := httptest.NewRecorder()
		HandleChatLLMRequests(w, httptest.NewRequest(tc.method, "/", nil), deps, &user, "chat", tc.id)
		require.Equal(t, tc.status, w.Code)
		require.NotContains(t, w.Body.String(), "payload")
		if tc.status == 200 {
			require.Contains(t, w.Body.String(), `"id":"call"`)
		}
	}
}
func TestMemoryRoutes(t *testing.T) {
	t.Parallel()
	route := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Selected", name) }
	}
	deps := MemoryHandlerDeps{Authorize: func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Denied") != "" {
			w.WriteHeader(403)
			return false
		}
		return true
	},
		Overview: route("overview"), Graph: route("graph"), Timeline: route("timeline"), ReviewEdges: route("review-edges"), Explain: route("retrieval/explain"), Prune: route("actions/prune"), ApproveEdge: route("actions/approve-edge"), RetractEdge: route("actions/retract-edge"), DeleteNode: route("actions/delete-node"), DrainConsolidation: route("actions/drain-consolidation"), RebuildEmbeddings: route("actions/rebuild-embeddings")}
	handler := MemoryHandler(deps)
	for _, path := range []string{"overview", "graph", "timeline", "review-edges", "retrieval/explain", "actions/prune", "actions/approve-edge", "actions/retract-edge", "actions/delete-node", "actions/drain-consolidation", "actions/rebuild-embeddings"} {
		req := httptest.NewRequest("POST", "/api/observability/memory/"+path, nil)
		w := httptest.NewRecorder()
		handler(w, req)
		require.Equal(t, path, w.Header().Get("Selected"))
		req.Header.Set("Denied", "1")
		w = httptest.NewRecorder()
		handler(w, req)
		require.Equal(t, 403, w.Code)
		require.Empty(t, w.Header().Get("Selected"))
	}
	w := httptest.NewRecorder()
	handler(w, httptest.NewRequest("OPTIONS", "/api/observability/memory", nil))
	require.Equal(t, 204, w.Code)
	w = httptest.NewRecorder()
	handler(w, httptest.NewRequest("POST", "/api/observability/memory/actions/unknown", nil))
	require.Equal(t, 404, w.Code)
}
