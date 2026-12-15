package agentd

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/rs/zerolog/log"

	"manifold/internal/desktopauth"
)

// The owner-zero SQLite row is already the desktop preference, including
// after an upgrade. Never copy a different account's selection or accept an
// owner from the caller. Empty means that the user cleared the selection.
func (a *app) localProject(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.singleUser || !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return
	}
	if a.userPrefsStore == nil || a.projectsService == nil {
		http.Error(w, "Project preferences unavailable", 503)
		return
	}

	var input struct {
		ID *string `json:"activeProjectId"`
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.ID == nil || strings.TrimSpace(*input.ID) != *input.ID {
			http.Error(w, "Invalid project selection", 400)
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	id, status := a.selectLocalProject(r, input.ID)
	if status != 200 {
		http.Error(w, http.StatusText(status), status)
		return
	}
	if input.ID != nil {
		a.prepareProjectSession(r, systemUserID, id)
	}
	writeJSON(w, 200, map[string]string{"activeProjectId": id})
}

// Serialize the registry check and write with unmount. A temporarily
// disconnected drive should not erase the last persisted selection.
func (a *app) selectLocalProject(r *http.Request, selection *string) (string, int) {
	a.projectSelectionMu.Lock()
	defer a.projectSelectionMu.Unlock()
	ctx := r.Context()
	if selection == nil {
		prefs, err := a.userPrefsStore.Get(ctx, systemUserID)
		if err != nil {
			return "", 500
		}
		if prefs.ActiveProjectID != "" {
			if _, err := a.projectsService.ContentRoot(ctx, systemUserID, prefs.ActiveProjectID); err != nil {
				return "", 200
			}
		}
		return prefs.ActiveProjectID, 200
	}
	if *selection != "" {
		if _, err := a.projectsService.ContentRoot(ctx, systemUserID, *selection); err != nil {
			return "", 404
		}
	}
	if err := a.userPrefsStore.SetActiveProject(ctx, systemUserID, *selection); err != nil {
		return "", 500
	}
	return *selection, 200
}

func (a *app) prepareProjectSession(r *http.Request, userID int64, projectID string) {
	// Set up per-user MCP sessions for the new project when required
	if a.workspaceManager != nil && a.mcpPool != nil && a.mcpPool.RequiresPerUserMCP() && projectID != "" {
		ws, err := a.workspaceManager.Checkout(r.Context(), userID, projectID, "")
		if err != nil {
			log.Warn().Err(err).Int64("userId", userID).Str(workspaceRefFieldCamel(), projectID).Msg("workspace_checkout_for_mcp_failed")
		} else if ws.BaseDir != "" {
			if err := a.mcpPool.EnsureUserSession(r.Context(), a.baseToolRegistry, userID, projectID, ws.BaseDir); err != nil {
				log.Warn().Err(err).Int64("userId", userID).Str(workspaceRefFieldCamel(), projectID).Msg("mcp_session_setup_failed")
			}
		}
	}
}
