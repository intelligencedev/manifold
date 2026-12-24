package agentd

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	oauthex "github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"

	"manifold/internal/agentd/mcpapi"
	"manifold/internal/config"
	"manifold/internal/externalaccess"
	"manifold/internal/persistence"
)

type mcpOAuthStartRequest = mcpapi.OAuthStartRequest

const (
	mcpOAuthCookiePath        = "/api/mcp/oauth"
	mcpOAuthStateCookiePrefix = "mcp_oauth_state_"
	mcpOAuthPKCECookiePrefix  = "mcp_oauth_pkce_"
)

func mcpOAuthCookieName(prefix, state string) string {
	return mcpapi.OAuthCookieName(prefix, state)
}

func mcpOAuthUsesSecureCookies(r *http.Request) bool {
	return mcpapi.UsesSecureCookies(r)
}

func setMCPOAuthTempCookie(w http.ResponseWriter, name, value string, expires time.Time, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     mcpOAuthCookiePath,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
	})
}

func clearMCPOAuthTempCookie(w http.ResponseWriter, name string, secure bool) {
	setMCPOAuthTempCookie(w, name, "", time.Unix(0, 0), secure)
}

func (a *app) prepareMCPOAuthRedirect(w http.ResponseWriter, r *http.Request, userID int64, req mcpOAuthStartRequest) (string, int, error) {
	target, status, err := a.mcpOAuthRedirectTarget(r.Context(), userID, req)
	if err != nil {
		return "", status, err
	}
	prm, asm, status, err := a.mcpOAuthRedirectMetadata(r.Context(), target.url)
	if err != nil {
		return "", status, err
	}
	client, status, err := a.resolveMCPOAuthRedirectClient(r.Context(), userID, target.server, prm.ScopesSupported, asm)
	if err != nil {
		return "", status, err
	}
	resourceParam := mcpOAuthResourceParam(prm, target.url)
	verifier, challenge, err := generatePKCE()
	if err != nil {
		return "", http.StatusInternalServerError, fmt.Errorf("failed to generate PKCE")
	}
	state := uuid.New().String()
	a.setMCPOAuthRedirectCookies(w, r, state, target.url, resourceParam, userID, req.ServerID, verifier)
	a.storePendingMCPOAuthState(mcpOAuthCallbackState{
		state:           state,
		stateCookieName: mcpOAuthCookieName(mcpOAuthStateCookiePrefix, state),
		pkceCookieName:  mcpOAuthCookieName(mcpOAuthPKCECookiePrefix, state),
		pkceVerifier:    verifier,
		targetURL:       target.url,
		resource:        resourceParam,
		userID:          userID,
		serverID:        req.ServerID,
	})
	authOpts := []oauth2.AuthCodeOption{
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("resource", resourceParam),
		oauth2.SetAuthURLParam("code_challenge", challenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
	}
	authURL := client.configFor(a.mcpOAuthRedirectURL(), asm).AuthCodeURL(state, authOpts...)
	return authURL, http.StatusOK, nil
}

type mcpOAuthRedirectTarget struct {
	url    string
	server *persistence.MCPServer
}

type mcpOAuthRedirectClient struct {
	id     string
	secret string
	scopes []string
}

func (c mcpOAuthRedirectClient) configFor(redirectURL string, asm *authServerMeta) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     c.id,
		ClientSecret: c.secret,
		Endpoint: oauth2.Endpoint{
			AuthURL:   asm.AuthorizationEndpoint,
			TokenURL:  asm.TokenEndpoint,
			AuthStyle: mcpOAuthTokenAuthStyle(asm, c.secret),
		},
		RedirectURL: redirectURL,
		Scopes:      c.scopes,
	}
}

func (a *app) mcpOAuthRedirectURL() string {
	if a != nil && a.singleUser && strings.TrimSpace(a.publicURL) != "" {
		return strings.TrimRight(a.publicURL, "/") + "/api/mcp/oauth/callback"
	}
	if a != nil && strings.TrimSpace(a.cfg.MCP.OAuthRedirectURL) != "" {
		return strings.TrimSpace(a.cfg.MCP.OAuthRedirectURL)
	}
	return "http://localhost:32180/api/mcp/oauth/callback"
}

func (a *app) mcpOAuthRedirectTarget(ctx context.Context, userID int64, req mcpOAuthStartRequest) (mcpOAuthRedirectTarget, int, error) {
	targetURL := req.URL
	var server *persistence.MCPServer
	if req.ServerID != 0 {
		list, _ := a.mcpStore.List(ctx, userID)
		for _, s := range list {
			if s.ID == req.ServerID {
				targetURL = s.URL
				serverCopy := s
				server = &serverCopy
				break
			}
		}
	}
	if status, err := validateMCPOAuthTargetURL(targetURL); err != nil {
		return mcpOAuthRedirectTarget{}, status, err
	}
	return mcpOAuthRedirectTarget{url: targetURL, server: server}, http.StatusOK, nil
}

func validateMCPOAuthTargetURL(targetURL string) (int, error) {
	return mcpapi.ValidateOAuthTargetURL(targetURL)
}

func (a *app) mcpOAuthRedirectMetadata(ctx context.Context, targetURL string) (*oauthex.ProtectedResourceMetadata, *authServerMeta, int, error) {
	prm, err := a.discoverResourceMetadata(ctx, targetURL)
	if err != nil {
		return nil, nil, http.StatusBadGateway, fmt.Errorf("failed to discover resource metadata: %v", err)
	}
	if len(prm.AuthorizationServers) == 0 {
		return nil, nil, http.StatusBadGateway, fmt.Errorf("no authorization servers found for resource")
	}
	asm, err := a.discoverAuthServerMeta(ctx, prm.AuthorizationServers[0])
	if err != nil {
		return nil, nil, http.StatusBadGateway, fmt.Errorf("failed to discover auth server metadata: %v", err)
	}
	return prm, asm, http.StatusOK, nil
}

func (a *app) resolveMCPOAuthRedirectClient(
	ctx context.Context,
	userID int64,
	server *persistence.MCPServer,
	scopes []string,
	asm *authServerMeta,
) (mcpOAuthRedirectClient, int, error) {
	client := mcpOAuthRedirectClient{scopes: mcpOAuthScopes(scopes, server)}
	if server != nil {
		client.id = strings.TrimSpace(server.OAuthClientID)
		client.secret = strings.TrimSpace(server.OAuthClientSecret)
	}
	if client.id == "" {
		client.id = strings.TrimSpace(os.Getenv("MCP_OAUTH_CLIENT_ID"))
		client.secret = strings.TrimSpace(os.Getenv("MCP_OAUTH_CLIENT_SECRET"))
	}
	if a.shouldRegisterMCPOAuthRedirectClient(server, asm, client.id) {
		var status int
		var err error
		client, status, err = a.registerMCPOAuthRedirectClient(ctx, userID, server, client.scopes, asm)
		if err != nil {
			return mcpOAuthRedirectClient{}, status, err
		}
	}
	if client.id == "" {
		return mcpOAuthRedirectClient{}, http.StatusBadRequest, fmt.Errorf("mcp oauth client id not configured for this server")
	}
	return client, http.StatusOK, nil
}

func (a *app) shouldRegisterMCPOAuthRedirectClient(server *persistence.MCPServer, asm *authServerMeta, resolvedClientID string) bool {
	if server == nil || asm == nil || strings.TrimSpace(asm.RegistrationEndpoint) == "" {
		return false
	}
	if strings.TrimSpace(server.OAuthClientID) == "" {
		return strings.TrimSpace(resolvedClientID) == ""
	}
	if strings.EqualFold(strings.TrimSpace(server.OAuthProvider), "dynamic") && server.OAuthAccessToken == "" {
		return true
	}
	if a.isConfigMCPServer(server.Name) && server.OAuthAccessToken == "" && server.OAuthClientSecret == "" && server.OAuthProvider == "" {
		return true
	}
	return false
}

func (a *app) isConfigMCPServer(name string) bool {
	for _, server := range a.cfg.MCP.Servers {
		if server.Name == name {
			return true
		}
	}
	return false
}

func mcpOAuthScopes(scopes []string, server *persistence.MCPServer) []string {
	return mcpapi.OAuthScopes(scopes, server)
}

func (a *app) registerMCPOAuthRedirectClient(
	ctx context.Context,
	userID int64,
	server *persistence.MCPServer,
	scopes []string,
	asm *authServerMeta,
) (mcpOAuthRedirectClient, int, error) {
	redirectURI := a.mcpOAuthRedirectURL()
	clientID, clientSecret, err := a.registerOAuthClient(ctx, asm.RegistrationEndpoint, server.Name, redirectURI, scopes, mcpOAuthRegistrationGrantTypes(asm))
	if err != nil {
		return mcpOAuthRedirectClient{}, http.StatusBadGateway, fmt.Errorf("dynamic registration failed: %v", err)
	}
	server.OAuthProvider = "dynamic"
	server.OAuthClientID = clientID
	server.OAuthClientSecret = clientSecret
	if saved, upErr := a.mcpStore.Upsert(ctx, userID, *server); upErr == nil {
		*server = saved
	}
	return mcpOAuthRedirectClient{id: clientID, secret: clientSecret, scopes: scopes}, http.StatusOK, nil
}

func (a *app) setMCPOAuthRedirectCookies(
	w http.ResponseWriter,
	r *http.Request,
	state string,
	targetURL string,
	resourceParam string,
	userID int64,
	serverID int64,
	verifier string,
) {
	expiresAt := time.Now().Add(10 * time.Minute)
	secureCookies := mcpOAuthUsesSecureCookies(r)
	setMCPOAuthTempCookie(
		w,
		mcpOAuthCookieName(mcpOAuthStateCookiePrefix, state),
		fmt.Sprintf("%s|%s|%d|%d|%s", state, targetURL, userID, serverID, resourceParam),
		expiresAt,
		secureCookies,
	)
	setMCPOAuthTempCookie(
		w,
		mcpOAuthCookieName(mcpOAuthPKCECookiePrefix, state),
		verifier,
		expiresAt,
		secureCookies,
	)
}

func (a *app) mcpServersHandler() http.HandlerFunc {
	return mcpapi.ServersHandler(a.mcpServerHandlerDeps())
}

func (a *app) mcpServerDetailHandler() http.HandlerFunc {
	return mcpapi.ServerDetailHandler(a.mcpServerHandlerDeps())
}

func (a *app) mcpValidateHandler() http.HandlerFunc {
	return mcpapi.ValidateHandler(a.mcpServerHandlerDeps())
}

func (a *app) mcpServerHandlerDeps() mcpapi.ServerHandlerDeps {
	return mcpapi.ServerHandlerDeps{
		Store:             a.mcpStore,
		ConfigServers:     func() []config.MCPServerConfig { return a.cfg.MCP.Servers },
		Authorize:         a.authorizeOwner,
		RefreshAndConvert: a.refreshAndConvertToConfig,
		Register: func(ctx context.Context, server config.MCPServerConfig) error {
			if a.mcpManager == nil {
				return fmt.Errorf("MCP manager unavailable")
			}
			return a.mcpManager.RegisterOne(ctx, a.baseToolRegistry, server)
		},
		Remove: func(name string) {
			if a.mcpManager != nil {
				a.mcpManager.RemoveOne(name, a.baseToolRegistry)
			}
		},
		RefreshTools: a.refreshToolDiscoveryIndex,
		Failures:     a.mcpRegistrationFailures,
		ValidateServer: func(s persistence.MCPServer) error {
			port := externalaccess.DefaultPort
			if a.externalGateway != nil {
				if st := a.externalGateway.Status(context.Background()); st.Port > 0 {
					port = st.Port
				}
			}
			return externalaccess.ValidateNotSelfMCP(s.URL, s.Command, s.Args, port)
		},
	}
}

// mcpRegistrationFailures merges stored and configured server failures.
func (a *app) mcpRegistrationFailures() map[string]string {
	out := a.mcpManager.Failures()
	if a.mcpPool != nil {
		for name, msg := range a.mcpPool.Failures() {
			if _, ok := out[name]; !ok {
				out[name] = msg
			}
		}
	}
	return out
}

func convertToConfig(s persistence.MCPServer) config.MCPServerConfig {
	return mcpapi.ConvertToConfig(s)
}

// refreshAndConvertToConfig refreshes expired OAuth tokens if needed and converts
// the server to a config object. Returns the config, whether re-auth is needed,
// and any error encountered during refresh.
func (a *app) refreshAndConvertToConfig(ctx context.Context, s persistence.MCPServer) (config.MCPServerConfig, bool, error) {
	// Attempt to refresh token if needed
	refreshed, needsAuth, err := a.refreshOAuthTokenIfNeeded(ctx, s)
	if err != nil {
		log.Warn().Str("event", "mcp.refresh.failed").Msg("MCP credential refresh failed.")
	}
	return convertToConfig(refreshed), needsAuth, nil
}

// RefreshMCPServersOnStartup refreshes OAuth tokens for all stored MCP servers
// that have expired tokens, and registers them with the MCP manager. This should
// be called after the app is initialized to restore OAuth-authenticated remote
// MCP servers on restart.
func (a *app) RefreshMCPServersOnStartup(ctx context.Context, userID int64) ([]int64, error) {
	if a.mcpStore == nil {
		return nil, nil
	}

	servers, err := a.mcpStore.List(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list MCP servers: %w", err)
	}
	pendingAuthIDs := make([]int64, 0)
	toolRegistryChanged := false

	for _, s := range servers {
		if s.Disabled {
			continue
		}

		if s.URL == "" {
			toolRegistryChanged = true
			if err := a.mcpManager.RegisterOne(ctx, a.baseToolRegistry, convertToConfig(s)); err != nil {
				log.Warn().Str("event", "mcp.register.failed").Msg("MCP server registration failed.")
			}
			continue
		}

		// Only defer servers the operator configured FOR OAuth: a remote
		// endpoint that needs no credential at all is ordinary, and treating
		// its missing token as pending authorization left it unregistered
		// across every restart. See mcpapi.AwaitsOAuth.
		if mcpapi.AwaitsOAuth(s) {
			log.Warn().Str("event", "mcp.auth.required").Msg("Sign in to connect the MCP server.")
			pendingAuthIDs = append(pendingAuthIDs, s.ID)
			continue
		}

		// Refresh token if needed and register
		cfgSrv, needsAuth, err := a.refreshAndConvertToConfig(ctx, s)
		if err != nil {
			log.Warn().Str("event", "mcp.refresh.failed").Msg("MCP credential refresh failed.")
			continue
		}

		if needsAuth {
			log.Warn().Str("event", "mcp.auth.required").Msg("Sign in to connect the MCP server.")
			pendingAuthIDs = append(pendingAuthIDs, s.ID)
			continue
		}

		// Token is valid (or was just refreshed), register the server
		toolRegistryChanged = true
		if err := a.mcpManager.RegisterOne(ctx, a.baseToolRegistry, cfgSrv); err != nil {
			log.Warn().Str("event", "mcp.register.failed").Msg("MCP server registration failed.")
		} else {
			log.Info().Str("event", "mcp.registered").Msg("MCP server registered.")
		}
	}
	if toolRegistryChanged {
		a.refreshToolDiscoveryIndex()
	}

	return pendingAuthIDs, nil
}
