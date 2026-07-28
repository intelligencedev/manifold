package agentd

// NOTE: These tests exercise MCP server CRUD + OAuth flows including dynamic client
// registration, PKCE, resource indicator, and token persistence. They avoid global
// auth by leaving cfg.Auth.Enabled=false so requireUserID returns systemUserID.
//
import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	oauthex "github.com/modelcontextprotocol/go-sdk/oauthex"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/mcpclient"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/tools"
)

// stubRegistry is a minimal tools.Registry implementation for tests.
type stubRegistry struct{}

func (stubRegistry) Schemas() []llm.ToolSchema { return nil }
func (stubRegistry) Dispatch(ctx context.Context, name string, raw json.RawMessage) ([]byte, error) {
	return []byte(`{}`), nil
}
func (stubRegistry) Register(t tools.Tool)  {}
func (stubRegistry) Unregister(name string) {}

// roundTripFunc allows customizing HTTP responses.
type roundTripFunc func(*http.Request) *http.Response

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

// newTestHTTPClient builds an http.Client with a custom transport.
func newTestHTTPClient(fn roundTripFunc) *http.Client { return &http.Client{Transport: fn} }

// buildTestApp constructs a minimal *app suitable for handler tests.
func buildTestApp(t *testing.T, httpClient *http.Client, store persist.MCPStore) *app {
	t.Helper()
	cfg := &config.Config{}
	cfg.Auth.RedirectURL = "http://localhost:32180/auth/callback" // simulate configured auth redirect path
	// Auth.Enabled=false so requireUserID returns system user
	a := &app{
		cfg:          cfg,
		httpClient:   httpClient,
		mcpStore:     store,
		toolRegistry: stubRegistry{},
		mcpManager:   mcpclient.NewManager(),
	}
	return a
}

func TestMCPOAuthRedirectURL(t *testing.T) {
	t.Parallel()
	t.Run("configured MCP callback is independent from user auth", func(t *testing.T) {
		a := &app{cfg: &config.Config{}}
		a.cfg.Auth.RedirectURL = "https://accounts.example/auth/callback"
		a.cfg.MCP.OAuthRedirectURL = "https://manifold.example/api/mcp/oauth/callback"
		if got := a.mcpOAuthRedirectURL(); got != a.cfg.MCP.OAuthRedirectURL {
			t.Fatalf("mcpOAuthRedirectURL() = %q", got)
		}
	})
	t.Run("single user desktop uses actual loopback listener", func(t *testing.T) {
		a := &app{cfg: &config.Config{}, singleUser: true, publicURL: "http://127.0.0.1:45678"}
		if got, want := a.mcpOAuthRedirectURL(), "http://127.0.0.1:45678/api/mcp/oauth/callback"; got != want {
			t.Fatalf("mcpOAuthRedirectURL() = %q, want %q", got, want)
		}
	})
}

func cookiesByName(rec *httptest.ResponseRecorder) map[string]*http.Cookie {
	out := make(map[string]*http.Cookie)
	for _, cookie := range rec.Result().Cookies() {
		out[cookie.Name] = cookie
	}
	return out
}

func jsonArrayContainsString(values []any, want string) bool {
	for _, value := range values {
		if got, ok := value.(string); ok && got == want {
			return true
		}
	}
	return false
}

// TestMCPCreateAndList verifies basic create + list behaviour.
func TestMCPCreateAndList(t *testing.T) {
	store := databases.NewMCPStore(nil) // in-memory
	// Pre-init not required for mem store
	client := newTestHTTPClient(func(r *http.Request) *http.Response {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
	})
	a := buildTestApp(t, client, store)

	// Create server
	createHandler := a.mcpServersHandler()
	body := strings.NewReader(`{"name":"test","url":"https://resource.example/data"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/servers", body)
	rec := httptest.NewRecorder()
	createHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}
	var saved persist.MCPServer
	json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.Name != "test" {
		t.Fatalf("wrong name %s", saved.Name)
	}

	// List servers should include the DB server
	listReq := httptest.NewRequest(http.MethodGet, "/api/mcp/servers", nil)
	listRec := httptest.NewRecorder()
	createHandler.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 list, got %d", listRec.Code)
	}
	var out []map[string]any
	json.Unmarshal(listRec.Body.Bytes(), &out)
	found := false
	for _, m := range out {
		if m["name"] == "test" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("created server not found in list response")
	}
}

// TestMCPOAuthStartDynamicRegistration exercises the start handler performing dynamic registration.
func TestMCPOAuthStartDynamicRegistration(t *testing.T) {
	store := databases.NewMCPStore(nil)
	// Insert server without client id
	srv, err := store.Upsert(context.Background(), 0, persist.MCPServer{Name: "dyn", URL: "https://resource.example/data"})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}

	var registrationBody map[string]any

	// Transport script: respond to resource metadata, auth metadata, registration endpoint.
	transport := func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/.well-known/oauth-protected-resource"):
			meta := oauthex.ProtectedResourceMetadata{Resource: "https://resource.example/data", AuthorizationServers: []string{"https://auth.example"}, ScopesSupported: []string{"openid", "profile"}}
			b, _ := json.Marshal(meta)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}
		case strings.Contains(r.URL.Host, "auth.example") && strings.Contains(r.URL.Path, "/.well-known/oauth-authorization-server"):
			// Authorization server metadata including registration endpoint
			b := `{"issuer":"https://auth.example","authorization_endpoint":"https://auth.example/authorize","token_endpoint":"https://auth.example/token","registration_endpoint":"https://auth.example/register","grant_types_supported":["authorization_code","refresh_token"],"token_endpoint_auth_methods_supported":["none"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case r.Method == http.MethodPost && r.URL.String() == "https://auth.example/register":
			if err := json.NewDecoder(r.Body).Decode(&registrationBody); err != nil {
				t.Fatalf("decode registration body: %v", err)
			}
			b := `{"client_id":"cid123","token_endpoint_auth_method":"none"}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}
	}
	client := newTestHTTPClient(transport)
	a := buildTestApp(t, client, store)
	h := a.mcpOAuthStartHandler()

	body := strings.NewReader(fmt.Sprintf(`{"serverId":%d}`, srv.ID))
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/oauth/start", body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var resp map[string]string
	json.Unmarshal(rec.Body.Bytes(), &resp)
	redirect := resp["redirectUrl"]
	if !strings.Contains(redirect, "client_id=cid123") {
		t.Fatalf("redirect URL missing client_id: %s", redirect)
	}
	if strings.Contains(redirect, "/auth/callback/api/mcp/oauth/callback") {
		t.Fatalf("redirect URL not trimmed: %s", redirect)
	}
	// Check that redirect_uri parameter contains our callback path (URL encoded)
	if !strings.Contains(redirect, url.QueryEscape("/api/mcp/oauth/callback")) {
		t.Fatalf("redirect URL missing callback path: %s", redirect)
	}
	if got := registrationBody["client_uri"]; got != "https://github.com/intelligencedev/manifold" {
		t.Fatalf("registration client_uri = %v", got)
	}
	if got := registrationBody["application_type"]; got != "native" {
		t.Fatalf("registration application_type = %v, want native", got)
	}
	grantTypes, ok := registrationBody["grant_types"].([]any)
	if !ok {
		t.Fatalf("registration grant_types has unexpected type %T", registrationBody["grant_types"])
	}
	if !jsonArrayContainsString(grantTypes, "authorization_code") || !jsonArrayContainsString(grantTypes, "refresh_token") {
		t.Fatalf("registration grant_types = %v, want authorization_code and refresh_token", grantTypes)
	}
	// Verify store updated
	updated, ok, _ := store.GetByName(context.Background(), 0, "dyn")
	if !ok || updated.OAuthClientID != "cid123" || updated.OAuthProvider != "dynamic" {
		t.Fatalf("dynamic registration not persisted")
	}
}

func TestMCPOAuthStartReregistersConfigDynamicClient(t *testing.T) {
	store := databases.NewMCPStore(nil)
	srv, err := store.Upsert(context.Background(), 0, persist.MCPServer{Name: "recfut", URL: "https://resource.example/data", OAuthClientID: "old-client"})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}

	registrationCalls := 0
	transport := func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/.well-known/oauth-protected-resource"):
			b := `{"resource":"https://resource.example/data","authorization_servers":["https://auth.example"],"scopes_supported":["openid","offline_access"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case strings.Contains(r.URL.Host, "auth.example") && strings.Contains(r.URL.Path, "/.well-known/oauth-authorization-server"):
			b := `{"issuer":"https://auth.example","authorization_endpoint":"https://auth.example/authorize","token_endpoint":"https://auth.example/token","registration_endpoint":"https://auth.example/register","grant_types_supported":["authorization_code","refresh_token"],"token_endpoint_auth_methods_supported":["none"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case r.Method == http.MethodPost && r.URL.String() == "https://auth.example/register":
			registrationCalls++
			b := `{"client_id":"new-client","token_endpoint_auth_method":"none"}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}
	}

	a := buildTestApp(t, newTestHTTPClient(transport), store)
	a.cfg.MCP.Servers = []config.MCPServerConfig{{Name: "recfut", URL: "https://resource.example/data"}}
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/oauth/start", strings.NewReader(fmt.Sprintf(`{"serverId":%d}`, srv.ID)))
	rec := httptest.NewRecorder()
	a.mcpOAuthStartHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if registrationCalls != 1 {
		t.Fatalf("registration calls = %d, want 1", registrationCalls)
	}
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal start response: %v", err)
	}
	if !strings.Contains(resp["redirectUrl"], "client_id=new-client") {
		t.Fatalf("redirect URL reused old client: %s", resp["redirectUrl"])
	}
	updated, ok, _ := store.GetByName(context.Background(), 0, "recfut")
	if !ok || updated.OAuthClientID != "new-client" || updated.OAuthProvider != "dynamic" {
		t.Fatalf("updated server = %+v, want new dynamic client", updated)
	}
}

func TestMCPOAuthBootstrapRedirectsForStartup(t *testing.T) {
	store := databases.NewMCPStore(nil)
	srv, err := store.Upsert(context.Background(), 0, persist.MCPServer{Name: "boot", URL: "https://resource.example/data", OAuthClientID: "cid123"})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}

	transport := func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/.well-known/oauth-protected-resource"):
			meta := oauthex.ProtectedResourceMetadata{Resource: "https://resource.example/data", AuthorizationServers: []string{"https://auth.example"}, ScopesSupported: []string{"openid"}}
			b, _ := json.Marshal(meta)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}
		case strings.Contains(r.URL.Host, "auth.example") && strings.Contains(r.URL.Path, "/.well-known/oauth-authorization-server"):
			b := `{"issuer":"https://auth.example","authorization_endpoint":"https://auth.example/authorize","token_endpoint":"https://auth.example/token","token_endpoint_auth_methods_supported":["none"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}
	}

	a := buildTestApp(t, newTestHTTPClient(transport), store)
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/mcp/oauth/bootstrap?serverId=%d", srv.ID), nil)
	rec := httptest.NewRecorder()
	a.mcpOAuthBootstrapHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 bootstrap redirect, got %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	if !strings.Contains(location, "https://auth.example/authorize") {
		t.Fatalf("unexpected bootstrap redirect location: %s", location)
	}
	if len(cookiesByName(rec)) == 0 {
		t.Fatal("expected bootstrap flow to set oauth cookies")
	}
}

func TestMCPOAuthStartIgnoresResourceServerIdentifierAudience(t *testing.T) {
	store := databases.NewMCPStore(nil)
	srv, err := store.Upsert(context.Background(), 0, persist.MCPServer{Name: "auth0", URL: "https://resource.example/data/", OAuthClientID: "cid123"})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}

	transport := func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/.well-known/oauth-protected-resource"):
			b := `{"resource":"https://resource.example/data","resource_server_identifier":"service:example-mcp","authorization_servers":["https://auth.example"],"scopes_supported":["openid"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case strings.Contains(r.URL.Host, "auth.example") && strings.Contains(r.URL.Path, "/.well-known/oauth-authorization-server"):
			b := `{"issuer":"https://auth.example","authorization_endpoint":"https://auth.example/authorize","token_endpoint":"https://auth.example/token","token_endpoint_auth_methods_supported":["none"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}
	}

	a := buildTestApp(t, newTestHTTPClient(transport), store)
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/oauth/start", strings.NewReader(fmt.Sprintf(`{"serverId":%d}`, srv.ID)))
	rec := httptest.NewRecorder()
	a.mcpOAuthStartHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 start, got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal start response: %v", err)
	}
	redirectURL, err := url.Parse(resp["redirectUrl"])
	if err != nil {
		t.Fatalf("parse redirect URL: %v", err)
	}
	if got := redirectURL.Query().Get("resource"); got != "https://resource.example/data" {
		t.Fatalf("redirect resource = %q, want canonical resource", got)
	}
	if got := redirectURL.Query().Get("audience"); got != "" {
		t.Fatalf("redirect audience = %q, want empty", got)
	}
}

// TestMCPOAuthCallbackTokenExchange simulates completing OAuth code flow.
func TestMCPOAuthCallbackTokenExchange(t *testing.T) {
	store := databases.NewMCPStore(nil)
	// Persist server with client id from prior registration
	srv, _ := store.Upsert(context.Background(), 0, persist.MCPServer{Name: "cb", URL: "https://resource.example/data", OAuthClientID: "cid123"})

	// Dynamic responses for metadata + token endpoint.
	transport := func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/.well-known/oauth-protected-resource"):
			meta := oauthex.ProtectedResourceMetadata{Resource: "https://resource.example/data", AuthorizationServers: []string{"https://auth.example"}, ScopesSupported: []string{"openid"}}
			b, _ := json.Marshal(meta)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}
		case strings.Contains(r.URL.Host, "auth.example") && strings.Contains(r.URL.Path, "/.well-known/oauth-authorization-server"):
			b := `{"issuer":"https://auth.example","authorization_endpoint":"https://auth.example/authorize","token_endpoint":"https://auth.example/token","token_endpoint_auth_methods_supported":["none"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case r.Method == http.MethodPost && r.URL.String() == "https://auth.example/token":
			if got := r.Header.Get("Authorization"); got != "" {
				t.Fatalf("token exchange should not use authorization header for public client, got %q", got)
			}
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse token exchange form: %v", err)
			}
			if got := r.Form.Get("client_id"); got != "cid123" {
				t.Fatalf("token exchange client_id = %q, want cid123", got)
			}
			if got := r.Form.Get("resource"); got != "https://resource.example/data" {
				t.Fatalf("token exchange resource = %q, want target URL", got)
			}
			if got := r.Form.Get("audience"); got != "" {
				t.Fatalf("token exchange audience = %q, want empty", got)
			}
			b := `{"access_token":"atk123","refresh_token":"rtk456","expires_in": 3600,"token_type":"Bearer"}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}
	}
	client := newTestHTTPClient(transport)
	a := buildTestApp(t, client, store)
	a.singleUser = true
	a.publicURL = "http://127.0.0.1:43123"
	var completedServerID int64
	a.mcpOAuthCompleted = func(serverID int64) {
		completedServerID = serverID
	}

	startReq := httptest.NewRequest(
		http.MethodPost,
		"/api/mcp/oauth/start",
		strings.NewReader(fmt.Sprintf(`{"serverId":%d}`, srv.ID)),
	)
	startRec := httptest.NewRecorder()
	a.mcpOAuthStartHandler().ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusOK {
		t.Fatalf("expected 200 start, got %d body=%s", startRec.Code, startRec.Body.String())
	}
	var startResponse map[string]string
	if err := json.Unmarshal(startRec.Body.Bytes(), &startResponse); err != nil {
		t.Fatalf("unmarshal start response: %v", err)
	}
	redirectURL, err := url.Parse(startResponse["redirectUrl"])
	if err != nil {
		t.Fatalf("parse redirect URL: %v", err)
	}
	state := redirectURL.Query().Get("state")
	if state == "" {
		t.Fatal("start response did not include OAuth state")
	}

	// The system browser has a separate cookie jar from the Wails webview. The
	// single-user callback therefore validates and consumes the backend's
	// short-lived state record without relying on webview cookies.
	callbackURL := a.mcpOAuthRedirectURL() + "?state=" + url.QueryEscape(state) + "&code=authcode123"
	req := httptest.NewRequest(http.MethodGet, callbackURL, nil)
	rec := httptest.NewRecorder()
	a.mcpOAuthCallbackHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 callback, got %d", rec.Code)
	}
	// Validate persistence
	updated, ok, _ := store.GetByName(context.Background(), 0, "cb")
	if !ok || updated.OAuthAccessToken != "atk123" || updated.OAuthRefreshToken != "rtk456" {
		t.Fatalf("token fields not persisted: %+v", updated)
	}
	if time.Until(updated.OAuthExpiresAt) <= 0 {
		t.Fatalf("expiry not set")
	}
	if completedServerID != srv.ID {
		t.Fatalf("completion server ID = %d, want %d", completedServerID, srv.ID)
	}
	if strings.Contains(rec.Body.String(), "atk123") || strings.Contains(rec.Body.String(), "rtk456") {
		t.Fatal("callback response exposed an OAuth token")
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("callback Cache-Control = %q, want no-store", got)
	}

	replayRec := httptest.NewRecorder()
	a.mcpOAuthCallbackHandler().ServeHTTP(replayRec, httptest.NewRequest(http.MethodGet, callbackURL, nil))
	if replayRec.Code != http.StatusBadRequest {
		t.Fatalf("expected consumed state replay to fail, got %d", replayRec.Code)
	}
}

func TestMCPOAuthCallbackUsesResourceFromStateCookie(t *testing.T) {
	store := databases.NewMCPStore(nil)
	t.Setenv("MCP_OAUTH_CLIENT_ID", "cid123")

	transport := func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/.well-known/oauth-protected-resource"):
			b := `{"resource":"https://resource.example/data","resource_server_identifier":"service:example-mcp","authorization_servers":["https://auth.example"],"scopes_supported":["openid"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case strings.Contains(r.URL.Host, "auth.example") && strings.Contains(r.URL.Path, "/.well-known/oauth-authorization-server"):
			b := `{"issuer":"https://auth.example","authorization_endpoint":"https://auth.example/authorize","token_endpoint":"https://auth.example/token","token_endpoint_auth_methods_supported":["none"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case r.Method == http.MethodPost && r.URL.String() == "https://auth.example/token":
			if got := r.Header.Get("Authorization"); got != "" {
				t.Fatalf("token exchange should not use authorization header for public client, got %q", got)
			}
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse token exchange form: %v", err)
			}
			if got := r.Form.Get("client_id"); got != "cid123" {
				t.Fatalf("token exchange client_id = %q, want cid123", got)
			}
			if got := r.Form.Get("resource"); got != "https://resource.example/data" {
				t.Fatalf("token exchange resource = %q, want canonical resource", got)
			}
			if got := r.Form.Get("audience"); got != "" {
				t.Fatalf("token exchange audience = %q, want empty", got)
			}
			b := `{"access_token":"atk123","refresh_token":"rtk456","expires_in":3600,"token_type":"Bearer"}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}
	}
	a := buildTestApp(t, newTestHTTPClient(transport), store)

	state := "state-auth0"
	stateVal := strings.Join([]string{state, "https://resource.example/data/", "0", "0", "https://resource.example/data"}, "|")
	callbackURL := "http://localhost/api/mcp/oauth/callback?state=" + url.QueryEscape(state) + "&code=authcode123"
	req := httptest.NewRequest(http.MethodGet, callbackURL, nil)
	req.AddCookie(&http.Cookie{Name: mcpOAuthCookieName(mcpOAuthStateCookiePrefix, state), Value: stateVal})
	req.AddCookie(&http.Cookie{Name: mcpOAuthCookieName(mcpOAuthPKCECookiePrefix, state), Value: "verifier123"})
	rec := httptest.NewRecorder()
	a.mcpOAuthCallbackHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 callback, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMCPOAuthOverlappingStartsDoNotOverwriteState(t *testing.T) {
	store := databases.NewMCPStore(nil)
	srv, _ := store.Upsert(context.Background(), 0, persist.MCPServer{Name: "cb", URL: "https://resource.example/data", OAuthClientID: "cid123"})

	transport := func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/.well-known/oauth-protected-resource"):
			meta := oauthex.ProtectedResourceMetadata{Resource: "https://resource.example/data", AuthorizationServers: []string{"https://auth.example"}, ScopesSupported: []string{"openid"}}
			b, _ := json.Marshal(meta)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}
		case strings.Contains(r.URL.Host, "auth.example") && strings.Contains(r.URL.Path, "/.well-known/oauth-authorization-server"):
			b := `{"issuer":"https://auth.example","authorization_endpoint":"https://auth.example/authorize","token_endpoint":"https://auth.example/token","token_endpoint_auth_methods_supported":["none"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case r.Method == http.MethodPost && r.URL.String() == "https://auth.example/token":
			b := `{"access_token":"atk123","refresh_token":"rtk456","expires_in":3600,"token_type":"Bearer"}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}
	}

	a := buildTestApp(t, newTestHTTPClient(transport), store)
	start := a.mcpOAuthStartHandler()

	startFlow := func() (*httptest.ResponseRecorder, string) {
		body := strings.NewReader(fmt.Sprintf(`{"serverId":%d}`, srv.ID))
		req := httptest.NewRequest(http.MethodPost, "/api/mcp/oauth/start", body)
		rec := httptest.NewRecorder()
		start.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 start, got %d", rec.Code)
		}
		var resp map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal start response: %v", err)
		}
		redirectURL := resp["redirectUrl"]
		parsed, err := url.Parse(redirectURL)
		if err != nil {
			t.Fatalf("parse redirect url: %v", err)
		}
		return rec, parsed.Query().Get("state")
	}

	firstRec, firstState := startFlow()
	secondRec, _ := startFlow()

	jar := cookiesByName(firstRec)
	maps.Copy(jar, cookiesByName(secondRec))

	callbackURL := "http://localhost/api/mcp/oauth/callback?state=" + url.QueryEscape(firstState) + "&code=authcode123"
	callbackReq := httptest.NewRequest(http.MethodGet, callbackURL, nil)
	for _, cookie := range jar {
		callbackReq.AddCookie(cookie)
	}
	callbackRec := httptest.NewRecorder()
	a.mcpOAuthCallbackHandler().ServeHTTP(callbackRec, callbackReq)
	if callbackRec.Code != http.StatusOK {
		t.Fatalf("expected 200 callback for original state, got %d body=%s", callbackRec.Code, callbackRec.Body.String())
	}
}

// TestMCPOAuthTokenRefresh tests the token refresh functionality when tokens are expired.
func TestMCPOAuthTokenRefresh(t *testing.T) {
	store := databases.NewMCPStore(nil)
	// Create server with expired token and refresh token
	expiredTime := time.Now().Add(-1 * time.Hour) // Expired 1 hour ago
	srv, _ := store.Upsert(context.Background(), 0, persist.MCPServer{
		Name:              "refresh-test",
		URL:               "https://resource.example/data",
		OAuthClientID:     "cid123",
		OAuthClientSecret: "sec123",
		OAuthAccessToken:  "old-token",
		OAuthRefreshToken: "refresh-token",
		OAuthExpiresAt:    expiredTime,
	})

	// Transport that handles metadata discovery and token refresh
	transport := func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/.well-known/oauth-protected-resource"):
			meta := oauthex.ProtectedResourceMetadata{
				Resource:             "https://resource.example/data",
				AuthorizationServers: []string{"https://auth.example"},
				ScopesSupported:      []string{"openid"},
			}
			b, _ := json.Marshal(meta)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}
		case strings.Contains(r.URL.Host, "auth.example") && strings.Contains(r.URL.Path, "/.well-known/oauth-authorization-server"):
			b := `{"issuer":"https://auth.example","authorization_endpoint":"https://auth.example/authorize","token_endpoint":"https://auth.example/token","token_endpoint_auth_methods_supported":["none"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case r.Method == http.MethodPost && r.URL.String() == "https://auth.example/token":
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse refresh form: %v", err)
			}
			if got := r.Form.Get("resource"); got != "" {
				t.Fatalf("refresh resource = %q, want empty", got)
			}
			if got := r.Form.Get("audience"); got != "" {
				t.Fatalf("refresh audience = %q, want empty", got)
			}
			// Token refresh endpoint - return new tokens
			b := `{"access_token":"new-access-token","refresh_token":"new-refresh-token","expires_in":3600,"token_type":"Bearer"}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}
	}
	client := newTestHTTPClient(transport)
	a := buildTestApp(t, client, store)

	// Load the server and refresh
	refreshed, needsAuth, err := a.refreshOAuthTokenIfNeeded(context.Background(), srv)
	if err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	if needsAuth {
		t.Fatalf("should not need re-auth when refresh token is available")
	}
	if refreshed.OAuthAccessToken != "new-access-token" {
		t.Fatalf("expected new access token, got %s", refreshed.OAuthAccessToken)
	}
	if refreshed.OAuthRefreshToken != "new-refresh-token" {
		t.Fatalf("expected new refresh token, got %s", refreshed.OAuthRefreshToken)
	}
	if refreshed.OAuthExpiresAt.Before(time.Now()) {
		t.Fatalf("new expiry should be in the future")
	}

	// Verify persistence
	stored, ok, _ := store.GetByName(context.Background(), 0, "refresh-test")
	if !ok {
		t.Fatal("server not found in store")
	}
	if stored.OAuthAccessToken != "new-access-token" {
		t.Fatalf("token not persisted, got %s", stored.OAuthAccessToken)
	}
}

// TestMCPOAuthTokenRefreshNoRefreshToken tests that re-auth is required when no refresh token exists.
func TestMCPOAuthTokenRefreshNoRefreshToken(t *testing.T) {
	store := databases.NewMCPStore(nil)
	// Create server with expired token but NO refresh token
	expiredTime := time.Now().Add(-1 * time.Hour)
	srv, _ := store.Upsert(context.Background(), 0, persist.MCPServer{
		Name:             "no-refresh-test",
		URL:              "https://resource.example/data",
		OAuthClientID:    "cid123",
		OAuthAccessToken: "old-token",
		OAuthExpiresAt:   expiredTime,
		// No OAuthRefreshToken
	})

	client := newTestHTTPClient(func(r *http.Request) *http.Response {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
	})
	a := buildTestApp(t, client, store)

	refreshed, needsAuth, _ := a.refreshOAuthTokenIfNeeded(context.Background(), srv)
	if !needsAuth {
		t.Fatal("should require re-auth when no refresh token available")
	}
	if refreshed.OAuthAccessToken != "" {
		t.Fatalf("access token should be cleared, got %s", refreshed.OAuthAccessToken)
	}
}

// TestMCPOAuthTokenValidNotExpired tests that valid tokens are not refreshed.
func TestMCPOAuthTokenValidNotExpired(t *testing.T) {
	store := databases.NewMCPStore(nil)
	// Create server with valid token (expires in 1 hour)
	validExpiry := time.Now().Add(1 * time.Hour)
	srv, _ := store.Upsert(context.Background(), 0, persist.MCPServer{
		Name:              "valid-test",
		URL:               "https://resource.example/data",
		OAuthClientID:     "cid123",
		OAuthAccessToken:  "valid-token",
		OAuthRefreshToken: "refresh-token",
		OAuthExpiresAt:    validExpiry,
	})

	// Transport should NOT be called for valid tokens
	callCount := 0
	client := newTestHTTPClient(func(r *http.Request) *http.Response {
		callCount++
		return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("should not be called"))}
	})
	a := buildTestApp(t, client, store)

	refreshed, needsAuth, err := a.refreshOAuthTokenIfNeeded(context.Background(), srv)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if needsAuth {
		t.Fatal("should not need re-auth for valid token")
	}
	if callCount > 0 {
		t.Fatal("HTTP client should not have been called for valid token")
	}
	if refreshed.OAuthAccessToken != "valid-token" {
		t.Fatalf("token should be unchanged, got %s", refreshed.OAuthAccessToken)
	}
}

// TestMCPOAuthTokenRefreshFails tests behavior when refresh request fails.
func TestMCPOAuthTokenRefreshFails(t *testing.T) {
	store := databases.NewMCPStore(nil)
	expiredTime := time.Now().Add(-1 * time.Hour)
	srv, _ := store.Upsert(context.Background(), 0, persist.MCPServer{
		Name:              "refresh-fail-test",
		URL:               "https://resource.example/data",
		OAuthClientID:     "cid123",
		OAuthAccessToken:  "old-token",
		OAuthRefreshToken: "refresh-token",
		OAuthExpiresAt:    expiredTime,
	})

	// Transport that returns error on token refresh
	transport := func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/.well-known/oauth-protected-resource"):
			meta := oauthex.ProtectedResourceMetadata{
				Resource:             "https://resource.example/data",
				AuthorizationServers: []string{"https://auth.example"},
				ScopesSupported:      []string{"openid"},
			}
			b, _ := json.Marshal(meta)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}
		case strings.Contains(r.URL.Host, "auth.example") && strings.Contains(r.URL.Path, "/.well-known/oauth-authorization-server"):
			b := `{"issuer":"https://auth.example","authorization_endpoint":"https://auth.example/authorize","token_endpoint":"https://auth.example/token","token_endpoint_auth_methods_supported":["none"]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}
		case r.Method == http.MethodPost && r.URL.String() == "https://auth.example/token":
			// Simulate refresh token revoked/invalid
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"error":"invalid_grant"}`))}
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}
	}
	client := newTestHTTPClient(transport)
	a := buildTestApp(t, client, store)

	refreshed, needsAuth, err := a.refreshOAuthTokenIfNeeded(context.Background(), srv)
	if err == nil {
		t.Fatal("expected error when refresh fails")
	}
	if !needsAuth {
		t.Fatal("should require re-auth when refresh fails")
	}
	if refreshed.OAuthAccessToken != "" {
		t.Fatal("tokens should be cleared on refresh failure")
	}
	if refreshed.OAuthRefreshToken != "" {
		t.Fatal("refresh token should be cleared on refresh failure")
	}

	// Verify tokens are cleared in store
	stored, ok, _ := store.GetByName(context.Background(), 0, "refresh-fail-test")
	if !ok {
		t.Fatal("server not found")
	}
	if stored.OAuthAccessToken != "" || stored.OAuthRefreshToken != "" {
		t.Fatal("tokens should be cleared in store after refresh failure")
	}
}
