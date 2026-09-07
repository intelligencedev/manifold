package agentd

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/rs/zerolog/log"

	"manifold/internal/agent/prompts"
	"manifold/internal/skills"
	"manifold/internal/workspaces"
)

// skillSummary is one row of the skills catalog exposed to the UI.
type skillSummary struct {
	SkillID     string `json:"skill_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	// ExecutionMode is "state" for skills that run through the SKILL.state
	// loop, and empty for ordinary instruction skills.
	ExecutionMode string `json:"execution_mode,omitempty"`
	// StateFields lists the declared execution-state fields, so a picker can
	// show what a state-mode skill tracks without opening the file.
	StateFields []string `json:"state_fields,omitempty"`
}

// skillsHandler lists the skills available to a project. It exists so the chat
// composer can offer a skill to run; skills are otherwise discovered by the
// model through the prompt catalog rather than by the UI.
func (a *app) skillsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.projectsCORS(w, r, "GET, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		userID, ok, err := a.resolveProjectsUser(r)
		if !ok || err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
		if projectID == "" {
			writeSkillsResponse(w, nil)
			return
		}

		// Checkout is read-only in legacy mode: it validates the id and
		// resolves the directory, including mounted roots.
		ws, err := a.workspaceManager.Checkout(r.Context(), userID, projectID, "")
		if err != nil {
			if errors.Is(err, workspaces.ErrInvalidProjectID) || errors.Is(err, workspaces.ErrProjectNotFound) {
				http.Error(w, "project not found", http.StatusNotFound)
				return
			}
			log.Error().Err(err).Str("project_id", projectID).Msg("skills_workspace_checkout_failed")
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}

		cached, err := prompts.CachedSkillsForProject(ws.BaseDir)
		if err != nil || cached == nil {
			writeSkillsResponse(w, nil)
			return
		}

		out := make([]skillSummary, 0, len(cached.Skills))
		for _, md := range cached.Skills {
			out = append(out, skillSummaryRow(md))
		}
		writeSkillsResponse(w, out)
	}
}

func skillSummaryRow(md skills.Metadata) skillSummary {
	row := skillSummary{
		SkillID:     md.SkillID,
		Name:        md.Name,
		Description: md.ShortDescription,
		Source:      string(md.Source),
	}
	if row.Description == "" {
		row.Description = md.Description
	}
	if md.Execution.IsState() {
		row.ExecutionMode = string(skills.ExecutionModeState)
		row.StateFields = md.Execution.Schema.Fields()
	}
	return row
}

func writeSkillsResponse(w http.ResponseWriter, rows []skillSummary) {
	if rows == nil {
		rows = []skillSummary{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"skills": rows})
}
