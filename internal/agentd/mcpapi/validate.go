package mcpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"manifold/internal/mcpclient"
	"manifold/internal/persistence"
	"manifold/internal/tools"
)

// validateProbeTimeout bounds a connection test so a hung server cannot block
// the UI indefinitely.
const validateProbeTimeout = 20 * time.Second

type validateResult struct {
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	ToolCount int    `json:"toolCount"`
}

// ValidateHandler probes a candidate MCP server configuration without saving it,
// so the UI can report a missing command, unavailable runtime, or rejected
// credential immediately instead of surfacing it later as a failing agent tool.
func ValidateHandler(deps ServerHandlerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r, deps)
		if !ok {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var candidate persistence.MCPServer
		if err := json.NewDecoder(r.Body).Decode(&candidate); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		candidate.Name = strings.TrimSpace(candidate.Name)
		if candidate.Name == "" {
			http.Error(w, "name required", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(candidate.Command) == "" && strings.TrimSpace(candidate.URL) == "" {
			http.Error(w, "command or url required", http.StatusBadRequest)
			return
		}
		// The client never receives secret values, so restore stored ones to let
		// an unmodified configuration authenticate during the probe.
		if deps.Store != nil {
			if existing, found, err := deps.Store.GetByName(r.Context(), userID, candidate.Name); err == nil && found {
				candidate = mergeStoredSecrets(existing, candidate)
			}
		}

		ctx, cancel := context.WithTimeout(r.Context(), validateProbeTimeout)
		defer cancel()

		// Probe through a throwaway manager and registry so a failed validation
		// never mutates the live tool registry or session set.
		probe := mcpclient.NewManager()
		defer probe.Close()
		registry := tools.NewRegistry()
		if err := probe.RegisterOne(ctx, registry, ConvertToConfig(candidate)); err != nil {
			writeJSON(w, http.StatusOK, validateResult{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, validateResult{OK: true, ToolCount: len(registry.Schemas())})
	}
}
