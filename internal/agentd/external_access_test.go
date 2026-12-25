package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"manifold/internal/control"
	"manifold/internal/desktopauth"
	"manifold/internal/externalaccess"
	"manifold/internal/externalapi"
	"manifold/internal/mcpbridge"
)

func TestExternalAccessAdminHandlersRequireDesktopAuth(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	store, err := externalaccess.OpenStore(ctx, filepath.Join(t.TempDir(), externalaccess.StoreFilename))
	require.NoError(t, err)
	defer store.Close()

	a := &app{
		singleUser:    true,
		externalStore: store,
	}
	svc := control.NewService(control.Dependencies{
		Status: appControlAdapter{app: a},
	})
	a.externalGateway = externalapi.NewGateway(svc, store)
	defer a.closeExternalAccess()

	const desktopToken = "desktop-secret-token"
	mux := http.NewServeMux()
	mux.HandleFunc("/api/settings/external-access", a.externalAccessSettingsHandler)
	mux.HandleFunc("/api/settings/external-access/tokens", a.externalAccessTokensHandler)
	mux.HandleFunc("/api/settings/external-access/tokens/", a.externalAccessTokenDetailHandler)
	mux.HandleFunc("/api/settings/external-access/audit", a.externalAccessAuditHandler)
	protected := desktopauth.Middleware(desktopToken, mux)

	// 1. Missing desktop token -> 401.
	req := httptest.NewRequest(http.MethodGet, "/api/settings/external-access", nil)
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// 2. Cross-site desktop request -> 403.
	req = httptest.NewRequest(http.MethodGet, "/api/settings/external-access", nil)
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)

	// 3. Valid desktop request reads default disabled status.
	req = httptest.NewRequest(http.MethodGet, "/api/settings/external-access", nil)
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"enabled":false`)

	// 4. Create token via desktop admin endpoint, then list and revoke it.
	createBody := `{"label":"Codex Local","preset":"observer","ttl_days":30}`
	req = httptest.NewRequest(http.MethodPost, "/api/settings/external-access/tokens", bytes.NewBufferString(createBody))
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code)

	var created externalaccess.CreatedToken
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	require.NotEmpty(t, created.Token)
	require.NotEqual(t, "[REDACTED]", created.Token)
	require.Contains(t, created.Token, "mf1.")
	require.NotEmpty(t, created.Principal.ID)

	// The one-time revealed token must actually authenticate against the store.
	_, err = store.UpdateConfig(ctx, true, false, externalaccess.DefaultPort, "manifold.db")
	require.NoError(t, err)
	verified, err := store.VerifyToken(ctx, created.Token)
	require.NoError(t, err)
	require.Equal(t, created.Principal.ID, verified.Principal.ID)

	// List tokens never returns plaintext secret.
	req = httptest.NewRequest(http.MethodGet, "/api/settings/external-access/tokens", nil)
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "Codex Local")
	require.NotContains(t, rec.Body.String(), created.Token)

	// Revoke token.
	req = httptest.NewRequest(http.MethodDelete, "/api/settings/external-access/tokens/"+created.Principal.ID, nil)
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// Audit log includes create & revoke events.
	req = httptest.NewRequest(http.MethodGet, "/api/settings/external-access/audit?limit=10", nil)
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "admin.token.create")
	require.Contains(t, rec.Body.String(), "admin.token.revoke")
}

func TestExternalAccessDesktopApprovalAndSecretBindingAdminHandlers(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	store, err := externalaccess.OpenStore(ctx, filepath.Join(t.TempDir(), externalaccess.StoreFilename))
	require.NoError(t, err)
	defer store.Close()

	_, err = store.UpdateConfig(ctx, true, false, externalaccess.DefaultPort, "manifold.db")
	require.NoError(t, err)

	tok, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Automation Client",
		Preset: externalaccess.PresetFullAutomation,
	})
	require.NoError(t, err)

	a := &app{
		singleUser:    true,
		externalStore: store,
	}
	svc := control.NewService(control.Dependencies{
		Status: appControlAdapter{app: a},
	})
	a.externalGateway = externalapi.NewGateway(svc, store)
	defer a.closeExternalAccess()

	verified, err := store.VerifyToken(ctx, tok.Token)
	require.NoError(t, err)

	// Queue a secret-bind approval containing sensitive payload JSON.
	queued, err := a.externalGateway.QueueApproval(ctx, verified.Principal, "secrets.bind", "secret", "API_KEY", "Bind API_KEY to https://api.openai.com", 0, externalapi.SecretBindApprovalPayload{
		SecretName:    "API_KEY",
		Purpose:       "decisions",
		AllowedOrigin: "https://api.openai.com",
	})
	require.NoError(t, err)

	const desktopToken = "desktop-secret-token"
	mux := http.NewServeMux()
	mux.HandleFunc("/api/settings/external-access/approvals", a.externalAccessApprovalsHandler)
	mux.HandleFunc("/api/settings/external-access/approvals/", a.externalAccessApprovalDetailHandler)
	mux.HandleFunc("/api/settings/external-access/secret-bindings", a.externalAccessSecretBindingsHandler)
	protected := desktopauth.Middleware(desktopToken, mux)

	// Unauthenticated request rejected.
	req := httptest.NewRequest(http.MethodGet, "/api/settings/external-access/approvals", nil)
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// Desktop lists pending approval without raw payload_json.
	req = httptest.NewRequest(http.MethodGet, "/api/settings/external-access/approvals?status=pending", nil)
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), queued.ApprovalID)
	require.NotContains(t, rec.Body.String(), `"payload"`)

	// Desktop approves the binding.
	req = httptest.NewRequest(http.MethodPost, "/api/settings/external-access/approvals/"+queued.ApprovalID+"/approve", nil)
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"committed"`)

	// Secret bindings list shows approved origin and actual secret_name label (not "[REDACTED]").
	req = httptest.NewRequest(http.MethodGet, "/api/settings/external-access/secret-bindings", nil)
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "https://api.openai.com")
	require.Contains(t, rec.Body.String(), `"secret_name":"API_KEY"`)
	require.NotContains(t, rec.Body.String(), "[REDACTED]")
}

func TestExternalAccessInitializedOnSingleUserDesktopStartup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := t.Context()
	const desktopToken = "desktop-startup-token"

	a, _, shutdown, err := initializeServerApp(ctx, ServerOptions{
		SingleUser:   true,
		LoopbackOnly: true,
		AccessToken:  desktopToken,
	})
	require.NoError(t, err)
	defer func() {
		a.close()
		if shutdown != nil {
			_ = shutdown(ctx)
		}
	}()

	require.NotNil(t, a.externalStore, "single-user desktop startup must initialize externalStore")
	require.NotNil(t, a.externalGateway, "single-user desktop startup must initialize externalGateway")
	require.False(t, a.externalGateway.Status(ctx).Listening, "external gateway must remain disabled by default")

	handler := desktopAccessHandler(desktopToken, false, newRouter(a))

	// Every endpoint loaded by Settings > External Access must return 200 OK for verified desktop requests.
	for _, path := range []string{
		"/api/settings/external-access",
		"/api/settings/external-access/tokens",
		"/api/settings/external-access/audit?limit=50",
		"/api/settings/external-access/approvals",
		"/api/settings/external-access/secret-bindings",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set(desktopauth.HeaderName, desktopToken)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, "path %s body=%s", path, rec.Body.String())
	}

	// Authorization boundaries remain strictly enforced.
	reqNoAuth := httptest.NewRequest(http.MethodGet, "/api/settings/external-access", nil)
	recNoAuth := httptest.NewRecorder()
	handler.ServeHTTP(recNoAuth, reqNoAuth)
	require.Equal(t, http.StatusUnauthorized, recNoAuth.Code)

	reqCrossSite := httptest.NewRequest(http.MethodGet, "/api/settings/external-access", nil)
	reqCrossSite.Header.Set(desktopauth.HeaderName, desktopToken)
	reqCrossSite.Header.Set("Sec-Fetch-Site", "cross-site")
	recCrossSite := httptest.NewRecorder()
	handler.ServeHTTP(recCrossSite, reqCrossSite)
	require.Equal(t, http.StatusForbidden, recCrossSite.Code)
}

func TestExternalAccessUnavailableDoesNotMisreportAs403ForDesktop(t *testing.T) {
	t.Parallel()
	const desktopToken = "desktop-secret-token"
	a := &app{singleUser: true} // externalStore & externalGateway intentionally nil
	mux := http.NewServeMux()
	mux.HandleFunc("/api/settings/external-access", a.externalAccessSettingsHandler)
	protected := desktopauth.Middleware(desktopToken, mux)

	// Cross-site request is still rejected with 403 before checking store availability.
	reqCross := httptest.NewRequest(http.MethodGet, "/api/settings/external-access", nil)
	reqCross.Header.Set(desktopauth.HeaderName, desktopToken)
	reqCross.Header.Set("Sec-Fetch-Site", "cross-site")
	recCross := httptest.NewRecorder()
	protected.ServeHTTP(recCross, reqCross)
	require.Equal(t, http.StatusForbidden, recCross.Code)

	// Verified desktop request gets 503 Service Unavailable rather than a misleading 403.
	reqOK := httptest.NewRequest(http.MethodGet, "/api/settings/external-access", nil)
	reqOK.Header.Set(desktopauth.HeaderName, desktopToken)
	reqOK.Header.Set("Sec-Fetch-Site", "same-origin")
	recOK := httptest.NewRecorder()
	protected.ServeHTTP(recOK, reqOK)
	require.Equal(t, http.StatusServiceUnavailable, recOK.Code)
}

func TestExternalAccessLeastPrivilegeMCPBridgeEndToEnd(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	const desktopToken = "desktop-e2e-token"

	a, _, shutdown, err := initializeServerApp(ctx, ServerOptions{
		SingleUser:   true,
		LoopbackOnly: true,
		AccessToken:  desktopToken,
	})
	require.NoError(t, err)
	defer func() {
		a.close()
		if shutdown != nil {
			_ = shutdown(ctx)
		}
	}()

	// Pick an unused loopback port so we never collide with any running app.
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	port := probe.Addr().(*net.TCPAddr).Port
	require.NoError(t, probe.Close())

	st, err := a.externalGateway.ApplyConfig(ctx, true, false, port)
	require.NoError(t, err)
	require.True(t, st.Listening)

	created, err := a.externalStore.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Antigravity Least-Priv Smoke Test",
		Preset: externalaccess.PresetCustom,
		Permissions: []externalaccess.Permission{
			externalaccess.PermStatusRead,
			externalaccess.PermAgentsRead,
			externalaccess.PermProjectsRead,
		},
		TTLDays: 1,
	})
	require.NoError(t, err)

	clientToBridgeR, clientToBridgeW := io.Pipe()
	bridgeToClientR, bridgeToClientW := io.Pipe()
	bridgeDone := make(chan error, 1)
	go func() {
		bridgeDone <- mcpbridge.Serve(ctx, mcpbridge.Config{
			Endpoint: st.MCPEndpoint,
			Token:    created.Token,
			Timeout:  5 * time.Second,
		}, clientToBridgeR, bridgeToClientW)
		_ = bridgeToClientW.Close()
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "antigravity-smoke", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{
		Reader: bridgeToClientR,
		Writer: clientToBridgeW,
	}, nil)
	require.NoError(t, err)

	toolsRes, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		names = append(names, tool.Name)
	}
	require.ElementsMatch(t, []string{
		"manifold_get_approval",
		"manifold_status",
		"manifold_list_agents",
		"manifold_get_agent",
		"manifold_list_projects",
	}, names)

	// Invoke every authorized read-only tool against the real agentd adapters.
	for _, toolName := range []string{"manifold_status", "manifold_list_agents", "manifold_list_projects"} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: map[string]any{}})
		require.NoError(t, err, "tool %s", toolName)
		require.False(t, res.IsError, "tool %s returned error: %+v", toolName, res.Content)
	}

	// Verify resources work and reflect only the 3 granted scopes.
	capRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "manifold://capabilities"})
	require.NoError(t, err)
	require.Len(t, capRes.Contents, 1)
	require.Contains(t, capRes.Contents[0].Text, `"status:read"`)
	require.NotContains(t, capRes.Contents[0].Text, `"runs:create"`)

	statusRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "manifold://status"})
	require.NoError(t, err)
	require.Len(t, statusRes.Contents, 1)
	require.Contains(t, statusRes.Contents[0].Text, `"ready":true`)

	// Verify revoking the token immediately kills access.
	require.NoError(t, a.externalGateway.RevokePrincipal(ctx, created.Principal.ID))
	_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "manifold_status"})
	require.Error(t, err)

	require.NoError(t, session.Close())
	_ = clientToBridgeW.Close()
	require.NoError(t, <-bridgeDone)
}
