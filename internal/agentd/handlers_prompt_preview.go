package agentd

import (
	"net/http"
	"strings"

	"manifold/internal/agentd/chat"
	"manifold/internal/config"
	"manifold/internal/tools"
)

// promptPreviewBlock describes one instruction block's contribution to a run, so
// operators editing overrides can see which blocks are live and which are their
// own text rather than the built-in.
type promptPreviewBlock struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Placement  string `json:"placement"`
	Included   bool   `json:"included"`
	Overridden bool   `json:"overridden"`
	// Note explains why a block is absent, or what gates it.
	Note string `json:"note,omitempty"`
}

type promptPreview struct {
	// SystemPrompt is the assembled system prompt for the orchestrator, with
	// overrides applied and the same layering an actual run performs.
	SystemPrompt string `json:"systemPrompt"`
	// UserTurnContext is the block appended to each user turn.
	UserTurnContext string               `json:"userTurnContext"`
	Blocks          []promptPreviewBlock `json:"blocks"`
}

// promptPreviewHandler renders the composed orchestrator prompt. Operators edit
// five separate override boxes whose blocks are conditional and order-dependent;
// without this they cannot see what the model actually receives.
func (a *app) promptPreviewHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.cfg.Auth.Enabled {
			if _, err := a.requireUserID(r); err != nil {
				w.Header().Set("WWW-Authenticate", "Bearer realm=\"sio\"")
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusOK, a.composePromptPreview())
	}
}

func (a *app) composePromptPreview() promptPreview {
	overrides := a.cfg.PromptOverrides
	memoryEnabled := a.cfg.Memory.Enabled
	enableTools := a.cfg.EnableTools
	autoDiscover := enableTools
	requestInfo := config.RequestInfoEnabled(a.cfg.RequestInfoEnabled)

	layers := chat.PromptLayers{
		Memory:       memoryEnabled,
		EnableTools:  enableTools,
		AutoDiscover: autoDiscover,
		RequestInfo:  requestInfo,
	}
	discoveryActive := enableTools && autoDiscover

	systemPrompt := chat.ComposeSystemPrompt(a.cfg, a.composeSystemPrompt(), layers)
	if discoveryActive {
		systemPrompt = tools.AppendDiscoveryCatalog(systemPrompt, a.baseToolRegistry, a.cfg.ToolAllowList)
	}
	preview := promptPreview{
		SystemPrompt:    systemPrompt,
		UserTurnContext: chat.ComposeUserPromptContext(a.cfg, "", layers),
	}

	preview.Blocks = []promptPreviewBlock{
		{
			ID:         "baseSystem",
			Label:      "Base System",
			Placement:  "system",
			Included:   true,
			Overridden: overridden(overrides.BaseSystem),
		},
		{
			ID:         "memoryInstructions",
			Label:      "Memory Instructions",
			Placement:  "system",
			Included:   memoryEnabled,
			Overridden: overridden(overrides.MemoryInstructions),
			Note:       gateNote(memoryEnabled, "Included only while memory is enabled."),
		},
		{
			ID:         "toolDiscoveryInstructions",
			Label:      "Tool Discovery Instructions",
			Placement:  "system",
			Included:   discoveryActive,
			Overridden: overridden(overrides.ToolDiscoveryInstructions),
			Note:       gateNote(discoveryActive, "Included whenever tools are enabled."),
		},
		{
			ID:         "toolDiscoveryDirective",
			Label:      "Tool Discovery Directive",
			Placement:  "user",
			Included:   discoveryActive,
			Overridden: overridden(overrides.ToolDiscoveryDirective),
			Note:       gateNote(discoveryActive, "Included whenever tools are enabled."),
		},
		{
			ID:         "skillDiscoveryInstructions",
			Label:      "Skill Discovery Instructions",
			Placement:  "system",
			Included:   false,
			Overridden: overridden(overrides.SkillDiscoveryInstructions),
			Note:       "Added per run when a checked-out project contains skills, so it is not shown in this preview.",
		},
		{
			ID:        "requestInfo",
			Label:     "Request Info",
			Placement: "system",
			Included:  enableTools && requestInfo,
			Note:      strings.TrimSpace(gateNote(enableTools && requestInfo, "Included only while tools and request_info are both on.") + " Not overridable."),
		},
	}
	return preview
}

func overridden(value string) bool {
	return strings.TrimSpace(value) != ""
}

// gateNote returns the gating explanation only when the block is absent; an
// included block needs no justification.
func gateNote(included bool, note string) string {
	if included {
		return ""
	}
	return note
}
