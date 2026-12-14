package mcpapi

import (
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"

	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
)

// RedactSecretMap splits a map into its non-secret entries and the sorted names
// of its secret entries. Secret values are never included in the result, so an
// API response can report which secrets exist without disclosing them.
func RedactSecretMap(in map[string]string) (map[string]string, []string) {
	if in == nil {
		return nil, nil
	}
	safe := make(map[string]string, len(in))
	var secretKeys []string
	for key, value := range in {
		if databases.IsSecretMapKey(key) {
			secretKeys = append(secretKeys, key)
			continue
		}
		safe[key] = value
	}
	sort.Strings(secretKeys)
	return safe, secretKeys
}

// MergeSecretMap applies an incoming (redacted) map onto the stored map.
// A key absent from incoming preserves its stored value, so a client that never
// received a secret cannot erase it. A key present with a non-empty value
// replaces the stored value. A key present with an empty value deletes it.
func MergeSecretMap(stored, incoming map[string]string) map[string]string {
	merged := make(map[string]string, len(stored)+len(incoming))
	for key, value := range stored {
		merged[key] = value
	}
	for key, value := range incoming {
		if value == "" {
			delete(merged, key)
			continue
		}
		merged[key] = value
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

// redactServer builds the API representation of a stored server with all secret
// values removed.
func redactServer(server persistence.MCPServer, source, status string) ServerResponse {
	safeEnv, envSecretKeys := RedactSecretMap(server.Env)
	// MCP headers are encrypted as a group. A custom name can carry a credential too.
	headerSecretKeys := slices.Sorted(maps.Keys(server.Headers))
	return ServerResponse{
		ID:               server.ID,
		Name:             server.Name,
		Command:          server.Command,
		Args:             server.Args,
		Env:              safeEnv,
		EnvSecretKeys:    envSecretKeys,
		URL:              server.URL,
		Headers:          nil,
		HeaderSecretKeys: headerSecretKeys,
		Origin:           server.Origin,
		ProtocolVersion:  server.ProtocolVersion,
		KeepAliveSeconds: server.KeepAliveSeconds,
		Disabled:         server.Disabled,
		OAuthClientID:    server.OAuthClientID,
		OAuthConfigured:  strings.TrimSpace(server.OAuthProvider) != "" || strings.TrimSpace(server.OAuthClientID) != "" || server.OAuthAccessToken != "" || server.OAuthRefreshToken != "",
		Source:           source,
		Status:           status,
		HasToken:         server.OAuthAccessToken != "" || server.BearerToken != "",
	}
}

// prepareServer applies the same credential boundary to connection tests
// and saves. A name alone does not authorize a new target to use secrets.
func prepareServer(w http.ResponseWriter, r *http.Request, deps ServerHandlerDeps, userID int64, candidate *persistence.MCPServer, probe bool) bool {
	command, url := strings.TrimSpace(candidate.Command), strings.TrimSpace(candidate.URL)
	if command == "" && url == "" && (probe || !candidate.Disabled) {
		http.Error(w, "command or url required", http.StatusBadRequest)
		return false
	}
	if command != "" && url != "" {
		http.Error(w, "choose only one transport", http.StatusBadRequest)
		return false
	}
	candidate.Command, candidate.URL = command, url
	if deps.Store == nil {
		return true
	}
	existing, found, err := deps.Store.GetByName(r.Context(), userID, candidate.Name)
	if err != nil {
		http.Error(w, "cannot read stored connection", http.StatusServiceUnavailable)
		return false
	}
	if !found {
		return true
	}
	if existing.Command != command || existing.URL != url || !slices.Equal(existing.Args, candidate.Args) || existing.Origin != candidate.Origin || existing.OAuthClientID != candidate.OAuthClientID {
		if hasCredentials(existing) {
			http.Error(w, "use a new connection name for a different target", http.StatusConflict)
			return false
		}
		return true
	}
	*candidate = mergeStoredSecrets(existing, *candidate)
	return true
}

func hasCredentials(s persistence.MCPServer) bool {
	if len(s.Headers) > 0 || s.BearerToken != "" || s.OAuthClientSecret != "" || s.OAuthAccessToken != "" || s.OAuthRefreshToken != "" {
		return true
	}
	for key := range s.Env {
		if databases.IsSecretMapKey(key) {
			return true
		}
	}
	return false
}

// mergeStoredSecrets folds any stored secrets the client could not have seen
// back into an incoming server payload, so a redacted round-trip preserves them.
func mergeStoredSecrets(existing, incoming persistence.MCPServer) persistence.MCPServer {
	out := incoming
	out.Env = MergeSecretMap(existing.Env, incoming.Env)
	out.Headers = MergeSecretMap(existing.Headers, incoming.Headers)
	if out.BearerToken == "" {
		out.BearerToken = existing.BearerToken
	}
	if out.OAuthClientSecret == "" {
		out.OAuthClientSecret = existing.OAuthClientSecret
	}
	if out.OAuthAccessToken == "" {
		out.OAuthAccessToken = existing.OAuthAccessToken
		out.OAuthExpiresAt = existing.OAuthExpiresAt
		out.OAuthScopes = slices.Clone(existing.OAuthScopes)
		out.OAuthProvider = existing.OAuthProvider
	}
	if out.OAuthRefreshToken == "" {
		out.OAuthRefreshToken = existing.OAuthRefreshToken
	}
	return out
}
