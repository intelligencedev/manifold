package agentd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/control"
	"manifold/internal/desktopauth"
	"manifold/internal/externalaccess"
	"manifold/internal/externalapi"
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
	require.NotEmpty(t, created.Principal.ID)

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

	// Secret bindings list shows approved origin.
	req = httptest.NewRequest(http.MethodGet, "/api/settings/external-access/secret-bindings", nil)
	req.Header.Set(desktopauth.HeaderName, desktopToken)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "https://api.openai.com")
}
