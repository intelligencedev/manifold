package agentd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"

	"manifold/internal/config"
	"manifold/internal/llm"
)

// Decode one complete, typed panel into fresh storage. Decoding a map over
// the previous document would retain deleted entries and mutate rollback.
func runtimeEdit(current config.RuntimePreferences, patch map[string]any) (config.RuntimePreferences, bool) {
	if len(patch) != 1 {
		return current, false
	}
	for group, value := range patch {
		fields, ok := value.(map[string]any)
		if !ok || len(fields) == 0 {
			return current, false
		}
		var target any
		switch group {
		case "toolDefaults":
			current.Tools = new(config.ToolDefaults)
			target = current.Tools
		case "codeQA":
			current.CodeQA = new(config.CodeQAConfig)
			target = current.CodeQA
		case "imageTool":
			current.ImageTool = new(config.ImageToolConfig)
			target = current.ImageTool
		case "models":
			current.Models = new(config.ModelsConfig)
			target = current.Models
		case "skillState":
			current.SkillState = new(config.SkillStateConfig)
			target = current.SkillState
		case "harness":
			current.Harness = new(config.HarnessConfig)
			target = current.Harness
		case "archaeology":
			current.Archaeology = new(config.ArchaeologyConfig)
			target = current.Archaeology
		default:
			return current, false
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			return current, false
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(target); err != nil {
			return current, false
		}
	}
	return current, validRuntime(current)
}

var credentialNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.@-]{0,127}$`)

func validRuntime(current config.RuntimePreferences) bool {
	if v := current.ImageTool; v != nil {
		if !validCredentialDestination(v.BaseURL, v.APIKeySecret) || v.APIKeySecret != "" && !credentialNamePattern.MatchString(v.APIKeySecret) {
			return false
		}
	}
	var cfg config.Config
	return cfg.ApplyRuntime(current) == nil
}

func (a *app) saveRuntimePanel(w http.ResponseWriter, patch map[string]any, revision uint64) {
	next, ok := runtimeEdit(a.desktopSettings.current.Runtime, patch)
	if !ok {
		writeError(w, http.StatusBadRequest, errSetupInvalid)
		return
	}
	if !a.commitDesktopEdit(w, revision, func(doc *settingsDocument) { doc.Runtime = next }) {
		return
	}
	if _, models := patch["models"]; models {
		llm.SetContextWindowOverrides(next.Models.ContextWindows, next.Models.DefaultContextWindowTokens)
	} else {
		w.Header().Set("X-Needs-Restart", "true")
	}
	writeJSON(w, http.StatusOK, a.currentAgentdSettings())
}
