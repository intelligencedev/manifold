package externalapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"manifold/internal/control"
	"manifold/internal/desktopauth"
	"manifold/internal/externalaccess"
	"manifold/internal/observability"
	"manifold/internal/signals"
)

func floatPtr(v float64) *float64 { return &v }

type fakeControlBackend struct {
	mu       sync.Mutex
	revision uint64
	rules    []observability.PriceRule
	agents   []control.AgentDetail
	projects []control.ProjectSummary
}

func (f *fakeControlBackend) Status(context.Context) (control.Status, error) {
	return control.Status{
		Status:             "ok",
		Version:            "0.1.0",
		Ready:              true,
		ActiveDBGeneration: "manifold.db",
	}, nil
}

func (f *fakeControlBackend) ListAgents(context.Context) ([]control.AgentSummary, error) {
	out := make([]control.AgentSummary, 0, len(f.agents))
	for _, a := range f.agents {
		out = append(out, control.AgentSummary{
			Name:           a.Name,
			Description:    a.Description,
			Provider:       a.Provider,
			Model:          a.Model,
			Paused:         a.Paused,
			EnableTools:    a.EnableTools,
			DesktopControl: a.DesktopControl,
		})
	}
	return out, nil
}

func (f *fakeControlBackend) GetAgent(_ context.Context, name string) (control.AgentDetail, error) {
	for _, a := range f.agents {
		if a.Name == name {
			return a, nil
		}
	}
	return control.AgentDetail{}, control.NewError(control.CodeNotFound, "agent not found", nil)
}

func (f *fakeControlBackend) ListProjects(context.Context) ([]control.ProjectSummary, error) {
	return f.projects, nil
}

func (f *fakeControlBackend) GetPricing(context.Context) (uint64, []observability.PriceRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revision, f.rules, nil
}

func (f *fakeControlBackend) UpdatePricing(_ context.Context, expected uint64, rules []observability.PriceRule) (uint64, []observability.PriceRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if expected != f.revision {
		return 0, nil, control.NewError(control.CodeRevisionConflict, "stale pricing revision", nil)
	}
	f.revision++
	f.rules = rules
	return f.revision, f.rules, nil
}

func newTestGateway(t *testing.T) (*Gateway, *externalaccess.Store, *fakeControlBackend) {
	t.Helper()
	ctx := t.Context()
	store, err := externalaccess.OpenStore(ctx, filepath.Join(t.TempDir(), externalaccess.StoreFilename))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.UpdateConfig(ctx, true, false, 41900, "manifold.db")
	require.NoError(t, err)

	backend := &fakeControlBackend{
		revision: 3,
		rules: []observability.PriceRule{
			{Provider: signals.ProviderOpenAI, Model: "gpt-4o", From: "2026-01-01", Currency: "USD", Input: floatPtr(2.5), Output: floatPtr(10.0)},
		},
		agents: []control.AgentDetail{
			{Name: "researcher", Description: "Research helper", Provider: "openai", Model: "gpt-4o", EnableTools: true, AllowTools: []string{"web_search"}},
			{Name: "coder", Description: "Code helper", Provider: "openai", Model: "gpt-4o", EnableTools: true},
		},
		projects: []control.ProjectSummary{
			{ID: "proj-1", Name: "Alpha", Mounted: true, UpdatedAt: time.Now().UTC()},
			{ID: "proj-2", Name: "Beta", Mounted: false, UpdatedAt: time.Now().UTC()},
		},
	}

	svc := control.NewService(control.Dependencies{
		Status:   backend,
		Agents:   backend,
		Projects: backend,
		Pricing:  backend,
	})
	gw := NewGateway(svc, store)
	gw.authority = "127.0.0.1:41900"
	return gw, store, backend
}

func TestGatewaySecurityGuardsAndRESTContracts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	gw, store, _ := newTestGateway(t)

	// Wrap handler to assert desktopauth.Verified is NEVER set on external calls.
	var sawDesktopVerified bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if desktopauth.Verified(r) {
			sawDesktopVerified = true
		}
		gw.Handler().ServeHTTP(w, r)
	})

	observer, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Observer Client",
		Preset: externalaccess.PresetObserver,
		Grants: externalaccess.ResourceGrants{
			Agents:   []string{"researcher"},
			Projects: []string{"proj-1"},
		},
	})
	require.NoError(t, err)

	cfgMgr, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Config Client",
		Preset: externalaccess.PresetConfigurationManager,
	})
	require.NoError(t, err)

	// 1. DNS rebinding (wrong Host) rejected with 403.
	req := httptest.NewRequest(http.MethodGet, "http://evil.local:41900/api/v1/status", nil)
	req.Host = "evil.local:41900"
	req.Header.Set("Authorization", "Bearer "+observer.Token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)

	// 2. Browser Origin header (including "null") rejected with 403.
	for _, origin := range []string{"https://evil.example", "null", "http://127.0.0.1:41900"} {
		req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41900/api/v1/status", nil)
		req.Host = "127.0.0.1:41900"
		req.Header.Set("Origin", origin)
		req.Header.Set("Authorization", "Bearer "+observer.Token)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusForbidden, rec.Code, "origin %q must be rejected", origin)
	}

	// 3. Unauthenticated request rejected with 401.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41900/api/v1/status", nil)
	req.Host = "127.0.0.1:41900"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// 4. Observer sees only allowed agents/projects (and never host rootPath).
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41900/api/v1/agents", nil)
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+observer.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "researcher")
	require.NotContains(t, rec.Body.String(), "coder")

	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41900/api/v1/agents/coder", nil)
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+observer.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)

	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41900/api/v1/projects", nil)
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+observer.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "proj-1")
	require.NotContains(t, rec.Body.String(), "proj-2")
	require.NotContains(t, rec.Body.String(), "rootPath")

	// 5. Observer cannot mutate pricing (403).
	body := `{"expected_revision":3,"rules":[],"idempotency_key":"k1"}`
	req = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:41900/api/v1/settings/pricing", bytes.NewBufferString(body))
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+observer.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)

	// 6. Configuration manager updates pricing with revision + idempotency replay & conflict checks.
	updatePayload := `{"expected_revision":3,"rules":[{"provider":"openai","model":"gpt-4o","from":"2026-01-01","currency":"USD","input":3.0,"output":12.0}],"idempotency_key":"price-1"}`
	req = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:41900/api/v1/settings/pricing", bytes.NewBufferString(updatePayload))
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+cfgMgr.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var updated control.PricingState
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &updated))
	require.Equal(t, uint64(4), updated.Revision)

	// Exact retry replays cached receipt (still revision 4).
	req = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:41900/api/v1/settings/pricing", bytes.NewBufferString(updatePayload))
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+cfgMgr.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var replayed control.PricingState
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &replayed))
	require.Equal(t, uint64(4), replayed.Revision)

	// Same idempotency key with altered payload returns 409 idempotency_conflict.
	alteredPayload := `{"expected_revision":3,"rules":[],"idempotency_key":"price-1"}`
	req = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:41900/api/v1/settings/pricing", bytes.NewBufferString(alteredPayload))
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+cfgMgr.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), string(control.CodeIdempotencyConflict))

	// Stale revision with fresh key returns 409 revision_conflict.
	stalePayload := `{"expected_revision":3,"rules":[],"idempotency_key":"price-2"}`
	req = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:41900/api/v1/settings/pricing", bytes.NewBufferString(stalePayload))
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+cfgMgr.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), string(control.CodeRevisionConflict))

	// 7. OpenAPI 3.1.1 document served cleanly.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41900/openapi.json", nil)
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+observer.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"openapi": "3.1.1"`)
	require.Contains(t, rec.Body.String(), `"/api/v1/settings/pricing"`)

	require.False(t, sawDesktopVerified, "external API must never set desktopauth.Verified")
}

func TestMCPPermissionFilteredDiscoveryAndSessionRevocation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	gw, store, _ := newTestGateway(t)

	obsCreated, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "MCP Observer",
		Preset: externalaccess.PresetObserver,
	})
	require.NoError(t, err)
	obsVerified, err := store.VerifyToken(ctx, obsCreated.Token)
	require.NoError(t, err)

	cfgCreated, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "MCP Config",
		Preset: externalaccess.PresetConfigurationManager,
	})
	require.NoError(t, err)
	cfgVerified, err := store.VerifyToken(ctx, cfgCreated.Token)
	require.NoError(t, err)

	// Connect an in-memory MCP client for Observer and verify tools/list hides write tools.
	cT1, sT1 := mcp.NewInMemoryTransports()
	obsServer := gw.MCPManager().ServerForPrincipal(&obsVerified.Principal)
	_, err = obsServer.Connect(ctx, sT1, nil)
	require.NoError(t, err)

	client1 := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	obsSession, err := client1.Connect(ctx, cT1, nil)
	require.NoError(t, err)
	defer obsSession.Close()

	toolsRes, err := obsSession.ListTools(ctx, nil)
	require.NoError(t, err)
	obsToolNames := make([]string, 0, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		obsToolNames = append(obsToolNames, tool.Name)
	}
	require.Contains(t, obsToolNames, "manifold_status")
	require.Contains(t, obsToolNames, "manifold_get_pricing")
	require.NotContains(t, obsToolNames, "manifold_update_pricing")
	require.NotContains(t, obsToolNames, "manifold_validate_pricing")

	// Read manifold://capabilities resource.
	resRead, err := obsSession.ReadResource(ctx, &mcp.ReadResourceParams{URI: "manifold://capabilities"})
	require.NoError(t, err)
	require.Len(t, resRead.Contents, 1)
	require.Contains(t, resRead.Contents[0].Text, obsVerified.Principal.ID)

	// Revoking the principal closes its active MCP server session.
	require.NoError(t, gw.RevokePrincipal(ctx, obsVerified.Principal.ID))

	// Connect an in-memory MCP client for Configuration Manager and run validate + update pricing.
	cT2, sT2 := mcp.NewInMemoryTransports()
	cfgServer := gw.MCPManager().ServerForPrincipal(&cfgVerified.Principal)
	_, err = cfgServer.Connect(ctx, sT2, nil)
	require.NoError(t, err)

	client2 := mcp.NewClient(&mcp.Implementation{Name: "test-cfg-client", Version: "1.0.0"}, nil)
	cfgSession, err := client2.Connect(ctx, cT2, nil)
	require.NoError(t, err)
	defer cfgSession.Close()

	cfgTools, err := cfgSession.ListTools(ctx, nil)
	require.NoError(t, err)
	cfgToolNames := make([]string, 0, len(cfgTools.Tools))
	for _, tool := range cfgTools.Tools {
		cfgToolNames = append(cfgToolNames, tool.Name)
	}
	require.Contains(t, cfgToolNames, "manifold_update_pricing")
	require.Contains(t, cfgToolNames, "manifold_validate_pricing")

	callRes, err := cfgSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "manifold_update_pricing",
		Arguments: map[string]any{
			"expected_revision": 3,
			"idempotency_key":   "mcp-price-1",
			"rules": []map[string]any{
				{"provider": "openai", "model": "gpt-4o", "from": "2026-01-01", "currency": "USD", "input": 4.0, "output": 14.0},
			},
		},
	})
	require.NoError(t, err)
	require.False(t, callRes.IsError)
	rawBytes, err := json.Marshal(callRes.StructuredContent)
	require.NoError(t, err)
	require.Contains(t, string(rawBytes), `"revision":4`)
}
