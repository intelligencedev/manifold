package mcpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	"manifold/internal/persistence"
)

// ServerHandlerDeps contains persistence and manager callbacks for the MCP
// server CRUD endpoints. MCP client lifecycle remains owned by the caller.
type ServerHandlerDeps struct {
	Store             persistence.MCPStore
	ConfigServers     func() []config.MCPServerConfig
	Authorize         func(http.ResponseWriter, *http.Request) (int64, bool)
	RefreshAndConvert func(context.Context, persistence.MCPServer) (config.MCPServerConfig, bool, error)
	Register          func(context.Context, config.MCPServerConfig) error
	Remove            func(string)
	RefreshTools      func()
	// Failures reports servers whose most recent registration failed,
	// keyed by name. Their status is "error" instead of "connected".
	Failures func() map[string]string
	// ValidateServer optionally enforces additional policy checks (e.g. anti-self-recursion).
	ValidateServer func(persistence.MCPServer) error
}

// ServerResponse is the redacted API representation of a configured MCP
// server. Secrets are intentionally omitted from this response.
type ServerResponse struct {
	ID               int64             `json:"id"`
	Name             string            `json:"name"`
	Command          string            `json:"command"`
	Args             []string          `json:"args"`
	Env              map[string]string `json:"env"`
	EnvSecretKeys    []string          `json:"envSecretKeys"`
	URL              string            `json:"url"`
	Headers          map[string]string `json:"headers"`
	HeaderSecretKeys []string          `json:"headerSecretKeys"`
	Origin           string            `json:"origin"`
	ProtocolVersion  string            `json:"protocolVersion"`
	KeepAliveSeconds int               `json:"keepAliveSeconds"`
	Disabled         bool              `json:"disabled"`
	OAuthClientID    string            `json:"oauthClientId,omitempty"`
	OAuthConfigured  bool              `json:"oauthConfigured"`
	Source           string            `json:"source"`
	Status           string            `json:"status"`
	HasToken         bool              `json:"hasToken"`
}

// ServersHandler returns the collection handler for MCP server records.
func ServersHandler(deps ServerHandlerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r, deps)
		if !ok {
			return
		}
		switch r.Method {
		case http.MethodGet:
			listServers(w, r, deps, userID)
		case http.MethodPost:
			saveServer(w, r, deps, userID, "")
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

// ServerDetailHandler returns the update/delete handler for one MCP server.
func ServerDetailHandler(deps ServerHandlerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r, deps)
		if !ok {
			return
		}
		name := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/mcp/servers/"))
		if name == "" {
			http.NotFound(w, r)
			return
		}
		// "validate" is a sibling action route, never a server name.
		if name == "validate" {
			http.NotFound(w, r)
			return
		}
		// Path may still be percent-encoded depending on the client/proxy.
		if decoded, err := url.PathUnescape(name); err == nil {
			name = strings.TrimSpace(decoded)
		}
		switch r.Method {
		case http.MethodPut:
			saveServer(w, r, deps, userID, name)
		case http.MethodDelete:
			deleteServer(w, r, deps, userID, name)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

func requireUser(w http.ResponseWriter, r *http.Request, deps ServerHandlerDeps) (int64, bool) {
	if deps.Authorize == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return 0, false
	}
	return deps.Authorize(w, r)
}

func listServers(w http.ResponseWriter, r *http.Request, deps ServerHandlerDeps, userID int64) {
	if deps.Store == nil {
		http.Error(w, "MCP store unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	dbServers, err := deps.Store.List(r.Context(), userID)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	configServers := []config.MCPServerConfig(nil)
	if deps.ConfigServers != nil {
		configServers = deps.ConfigServers()
	}
	dbNames := make(map[string]bool, len(dbServers))
	for _, server := range dbServers {
		dbNames[server.Name] = true
	}
	failures := registrationFailures(deps)
	out := make([]ServerResponse, 0, len(configServers)+len(dbServers))
	for _, server := range configServers {
		if dbNames[server.Name] {
			continue
		}
		out = append(out, redactServer(persistence.MCPServer{
			Name:             server.Name,
			Command:          server.Command,
			Args:             server.Args,
			Env:              server.Env,
			URL:              server.URL,
			Headers:          server.Headers,
			BearerToken:      server.BearerToken,
			Origin:           server.Origin,
			ProtocolVersion:  server.ProtocolVersion,
			KeepAliveSeconds: server.KeepAliveSeconds,
		}, "config", liveStatus(server.Name, failures)))
	}
	for _, server := range dbServers {
		status := liveStatus(server.Name, failures)
		if server.Disabled {
			status = "disabled"
		} else if server.URL != "" && server.OAuthAccessToken != "" && !server.OAuthExpiresAt.IsZero() && server.OAuthExpiresAt.Before(time.Now()) && server.OAuthRefreshToken == "" {
			status = "needs_auth"
		}
		out = append(out, redactServer(server, "db", status))
	}
	writeJSON(w, http.StatusOK, out)
}

// A PUT takes its name from the route. A POST takes it from the document.
// Both must restore stored secrets before replacing a redacted record.
func saveServer(w http.ResponseWriter, r *http.Request, deps ServerHandlerDeps, userID int64, name string) {
	if deps.Store == nil {
		http.Error(w, "MCP store unavailable", http.StatusServiceUnavailable)
		return
	}
	var server persistence.MCPServer
	if err := json.NewDecoder(r.Body).Decode(&server); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	update := r.Method == http.MethodPut
	status := http.StatusCreated
	if update {
		server.Name = name
		status = http.StatusOK
	} else {
		server.Name = strings.TrimSpace(server.Name)
		if server.Name == "" {
			http.Error(w, "name required", http.StatusBadRequest)
			return
		}
	}
	if !prepareServer(w, r, deps, userID, &server, false) {
		return
	}
	if deps.ValidateServer != nil {
		if err := deps.ValidateServer(server); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	saved, err := deps.Store.Upsert(r.Context(), userID, server)
	if err != nil {
		http.Error(w, "MCP storage unavailable", http.StatusInternalServerError)
		return
	}
	registerServer(r, deps, saved)
	writeJSON(w, status, redactServer(saved, "db", savedServerStatus(saved, registrationFailures(deps))))
}

func deleteServer(w http.ResponseWriter, r *http.Request, deps ServerHandlerDeps, userID int64, name string) {
	if deps.Store == nil {
		http.Error(w, "MCP store unavailable", http.StatusServiceUnavailable)
		return
	}
	_, found, err := deps.Store.GetByName(r.Context(), userID, name)
	if err != nil {
		http.Error(w, "MCP storage unavailable", http.StatusInternalServerError)
		return
	}
	if !found {
		// Config-backed servers appear in the list but have no DB row to delete.
		if isConfigMCPServer(deps, name) {
			http.Error(w, "server is defined in config and cannot be deleted from the UI", http.StatusBadRequest)
			return
		}
		http.Error(w, "server not found", http.StatusNotFound)
		return
	}
	if err := deps.Store.Delete(r.Context(), userID, name); err != nil {
		http.Error(w, "MCP storage unavailable", http.StatusInternalServerError)
		return
	}
	// Persistence already committed. Live unregister/tool-index refresh must
	// not turn a successful delete into a 5xx — that made clients roll the
	// row back in the UI while the DB row was already gone.
	unregisterServer(deps, name)
	w.WriteHeader(http.StatusNoContent)
}

func unregisterServer(deps ServerHandlerDeps, name string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Warn().Str("event", "mcp.cleanup.failed").Msg("MCP server cleanup failed.")
		}
	}()
	if deps.Remove != nil {
		deps.Remove(name)
	}
	if deps.RefreshTools != nil {
		deps.RefreshTools()
	}
}

func isConfigMCPServer(deps ServerHandlerDeps, name string) bool {
	if deps.ConfigServers == nil {
		return false
	}
	for _, server := range deps.ConfigServers() {
		if server.Name == name {
			return true
		}
	}
	return false
}

// AwaitsOAuth reports whether a remote server is configured to authenticate
// with OAuth but has not obtained a token yet, so connecting now could only
// fail with a 401.
//
// The question is deliberately "is OAuth expected here?" rather than "is a
// credential present?". Plenty of remote MCP servers need no credential at all
// — a server on a private network or behind a tunnel, reached over plain HTTP —
// and treating a missing token as proof that OAuth is pending skipped those
// permanently: registration never ran, so their tools never entered the tool
// registry and never appeared in the agent tool picker, while the separate
// probe behind "Test connection" (ValidateHandler) connected fine and reported
// the tool count. That gap made a working server look configured and inert.
//
// An OAuth provider or client id is the operator SAYING this endpoint uses
// OAuth, which is the signal worth deferring on. Anything else is registered,
// so a server that really does demand credentials fails visibly with the
// remote's own 401 instead of being silently passed over.
func AwaitsOAuth(server persistence.MCPServer) bool {
	if server.URL == "" {
		return false
	}
	if server.OAuthAccessToken != "" || server.BearerToken != "" {
		return false
	}
	return strings.TrimSpace(server.OAuthProvider) != "" ||
		strings.TrimSpace(server.OAuthClientID) != ""
}

// savedServerStatus reports how a just-written server should appear to the
// client. Reporting the literal "connected" made a disabled server — one the
// API had deliberately declined to connect — come back as connected.
func savedServerStatus(server persistence.MCPServer, failures map[string]string) string {
	if server.Disabled {
		return "disabled"
	}
	return liveStatus(server.Name, failures)
}

func registrationFailures(deps ServerHandlerDeps) map[string]string {
	if deps.Failures == nil {
		return nil
	}
	return deps.Failures()
}

func liveStatus(name string, failures map[string]string) string {
	if _, failed := failures[name]; failed {
		return "error"
	}
	return "connected"
}

func registerServer(r *http.Request, deps ServerHandlerDeps, server persistence.MCPServer) {
	// Disabling is the whole point of the toggle: never dial a server the
	// operator switched off, and drop any session that predates the switch, or
	// its tools stay registered until the next restart.
	if server.Disabled {
		unregisterServer(deps, server.Name)
		return
	}
	if AwaitsOAuth(server) {
		log.Warn().Str("event", "mcp.auth.required").Msg("Sign in to connect the MCP server.")
		return
	}
	if deps.RefreshAndConvert == nil || deps.Register == nil {
		return
	}
	cfg, needsAuth, err := deps.RefreshAndConvert(r.Context(), server)
	if err != nil {
		log.Warn().Str("event", "mcp.refresh.failed").Msg("MCP credential refresh failed.")
	}
	if needsAuth {
		log.Warn().Str("event", "mcp.auth.required").Msg("Sign in to connect the MCP server.")
		return
	}
	if err := deps.Register(r.Context(), cfg); err != nil {
		// Registration replaced the previous tools, so the index still
		// needs refreshing.
		log.Warn().Str("event", "mcp.register.failed").Msg("MCP server registration failed.")
	}
	if deps.RefreshTools != nil {
		deps.RefreshTools()
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
