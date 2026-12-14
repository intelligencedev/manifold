package agentd

import (
	"encoding/json"
	"net/http"
	"strings"

	"manifold/internal/agent/prompts"
	"manifold/internal/config"
)

// An explicit empty block restores the shipped default. An absent profile
// preserves the previous desktop defaults until the first deliberate edit.
type promptPreferences struct {
	Overrides config.PromptOverridesConfig `json:"overrides"`
	Summary   string                       `json:"summary"`
}

func (p promptPreferences) apply(cfg *config.Config) {
	cfg.PromptOverrides = p.Overrides
	cfg.Summary.Instructions = p.Summary
}

func validPromptText(s string) bool { return len(s) <= 64<<10 && !strings.ContainsRune(s, 0) }

func (p promptPreferences) valid() bool {
	o := p.Overrides
	return validPromptText(p.Summary) && validPromptText(o.BaseSystem) && validPromptText(o.MemoryInstructions) &&
		validPromptText(o.ToolDiscoveryInstructions) && validPromptText(o.ToolDiscoveryDirective) && validPromptText(o.SkillDiscoveryInstructions)
}

func promptEdit(raw map[string]json.RawMessage) bool {
	for key := range raw {
		switch normalizedConfigKey(key) {
		case "summaryinstructions", "promptbasesystem", "promptmemoryinstructions", "prompttooldiscoveryinstructions", "prompttooldiscoverydirective", "promptskilldiscoveryinstructions":
			return true
		}
	}
	return false
}

// Editing a second block before restarting must retain the first edit. The
// summary callback reads an atomic value. Other consumers share launch state
// and adopt a consistent set of overrides on restart.
func (a *app) saveDesktopPrompts(w http.ResponseWriter, r *http.Request, raw map[string]json.RawMessage, revision uint64) {
	if !desktopEditAllowed(w, r, a.singleUser, raw, "") {
		return
	}
	next := promptPreferences{Overrides: a.cfg.PromptOverrides, Summary: a.cfg.Summary.Instructions}
	if active := a.desktopSettings.current.Prompts; active != nil {
		next = *active
	}
	builtin := prompts.DefaultInstructionBlocks()
	restart := false
	for name, data := range raw {
		if name == "settingsRevision" {
			continue
		}
		var value *string
		if err := json.Unmarshal(data, &value); err != nil || value == nil || !validPromptText(*value) {
			writeError(w, 400, errSetupInvalid)
			return
		}
		if name != "summaryInstructions" {
			restart = true
		}
		switch name {
		case "summaryInstructions":
			next.Summary = normalizedSummaryInstructions(*value)
		case "promptBaseSystem":
			next.Overrides.BaseSystem = prompts.BasePromptOverride(*value)
		case "promptMemoryInstructions":
			next.Overrides.MemoryInstructions = discardRedundantPromptOverride(*value, builtin.MemoryInstructions)
		case "promptToolDiscoveryInstructions":
			next.Overrides.ToolDiscoveryInstructions = discardRedundantPromptOverride(*value, builtin.ToolDiscoveryInstructions)
		case "promptToolDiscoveryDirective":
			next.Overrides.ToolDiscoveryDirective = discardRedundantPromptOverride(*value, builtin.ToolDiscoveryDirective)
		case "promptSkillDiscoveryInstructions":
			next.Overrides.SkillDiscoveryInstructions = discardRedundantPromptOverride(*value, builtin.SkillDiscoveryInstructions)
		default:
			writeError(w, 400, errSetupInvalid)
			return
		}
	}
	if !next.valid() {
		writeError(w, 400, errSetupInvalid)
		return
	}
	if !a.commitDesktopEdit(w, revision, func(doc *settingsDocument) { doc.Prompts = &next }) {
		return
	}
	a.summaryInstructions.Store(&next.Summary)
	if restart {
		w.Header().Set("X-Needs-Restart", "true")
	}
	writeJSON(w, 200, a.currentAgentdSettings())
}
