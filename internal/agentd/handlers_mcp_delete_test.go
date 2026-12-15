package agentd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
)

func TestMCPDeleteThroughRouter(t *testing.T) {
	store := databases.NewMemoryMCPStore()
	client := newTestHTTPClient(func(r *http.Request) *http.Response {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
	})
	a := buildTestApp(t, client, store)
	mux := http.NewServeMux()
	registerMCPRoutes(mux, a)

	createBody := strings.NewReader(`{"name":"demo","command":"echo"}`)
	createReq := httptest.NewRequest(http.MethodPost, "/api/mcp/servers", createBody)
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", createRec.Code, createRec.Body.String())
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/mcp/servers/demo", nil)
	delRec := httptest.NewRecorder()
	mux.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", delRec.Code, delRec.Body.String())
	}

	list, err := store.List(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		b, _ := json.Marshal(list)
		t.Fatalf("expected empty store after delete, got %s", b)
	}

	// Space-containing names must delete when the path segment is encoded.
	if _, err := store.Upsert(context.Background(), 0, persist.MCPServer{Name: "Remote tools", Command: "echo"}); err != nil {
		t.Fatal(err)
	}
	delReq2 := httptest.NewRequest(http.MethodDelete, "/api/mcp/servers/Remote%20tools", nil)
	delRec2 := httptest.NewRecorder()
	mux.ServeHTTP(delRec2, delReq2)
	if delRec2.Code != http.StatusNoContent {
		t.Fatalf("encoded delete status=%d body=%s", delRec2.Code, delRec2.Body.String())
	}
	list, err = store.List(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("expected empty after encoded name delete, got %+v", list)
	}

	missingReq := httptest.NewRequest(http.MethodDelete, "/api/mcp/servers/missing", nil)
	missingRec := httptest.NewRecorder()
	mux.ServeHTTP(missingRec, missingReq)
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("missing delete status=%d body=%s", missingRec.Code, missingRec.Body.String())
	}

	a.cfg.MCP.Servers = []config.MCPServerConfig{{Name: "from-config", Command: "echo"}}
	configReq := httptest.NewRequest(http.MethodDelete, "/api/mcp/servers/from-config", nil)
	configRec := httptest.NewRecorder()
	mux.ServeHTTP(configRec, configReq)
	if configRec.Code != http.StatusBadRequest {
		t.Fatalf("config delete status=%d body=%s", configRec.Code, configRec.Body.String())
	}
}
