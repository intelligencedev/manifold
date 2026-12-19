package agentd

import (
	"fmt"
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
	// SystemPromptChars and UserTurnContextChars let the settings view show what
	// the composition costs. Every turn pays for the system prompt once and the
	// user-turn context once per message, and the tool catalog inside the former
	// grows with each connected MCP server, so the size is the number an
	// operator actually needs when deciding what to trim.
	SystemPromptChars    int `json:"systemPromptChars"`
	UserTurnContextChars int `json:"userTurnContextChars"`
	// DiscoverableTools counts the tools published by name for tool_search.
	// Loaded tools do not appear in the prompt at all: their full definitions
	// travel in the request's tool array.
	DiscoverableTools int `json:"discoverableTools"`
}

// promptPreviewHandler renders the composed orchestrator prompt. Operators edit
// five separate override boxes whose blocks are conditional and order-dependent;
// without this they cannot see what the model actually receives.
func (a *app) promptPreviewHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusOK, a.composePromptPreview())
	}
}

// previewToolRegistry is the tool view a new orchestrator run would start with.
func (a *app) previewToolRegistry(enableTools bool) tools.Registry {
	if a.baseToolRegistry == nil {
		return nil
	}
	return a.chatToolRegistry(enableTools, a.cfg.ToolAllowList, nil)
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
		ToolCatalog:  a.baseToolRegistry,
		ActiveTools:  a.previewToolRegistry(enableTools),
		AllowTools:   a.cfg.ToolAllowList,
	}
	discoveryActive := enableTools && autoDiscover

	systemPrompt := chat.ComposeSystemPrompt(a.cfg, a.composeSystemPrompt(), layers)
	userTurnContext := chat.ComposeUserPromptContext(a.cfg, "", layers)
	discoverable := len(tools.DiscoveryCatalogNames(systemPrompt))
	preview := promptPreview{
		SystemPrompt:         systemPrompt,
		UserTurnContext:      userTurnContext,
		SystemPromptChars:    len(systemPrompt),
		UserTurnContextChars: len(strings.TrimSpace(userTurnContext)),
		DiscoverableTools:    discoverable,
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
			ID:        "skillCatalog",
			Label:     "Available Skills",
			Placement: "system",
			Included:  false,
			Note: "Generated per run from the checked-out project's SKILL.md files: name, one-line description, and " +
				"skill_id per skill — the descriptions are what trigger a skill, and skill_read loads the body on " +
				"demand. Placed before [available_tools] so the session-stable catalog stays in the cached prefix. " +
				"Not overridable and not shown in this preview.",
		},
		{
			ID:        "requestInfo",
			Label:     "Request Info",
			Placement: "system",
			Included:  enableTools && requestInfo,
			Note:      strings.TrimSpace(gateNote(enableTools && requestInfo, "Included only while tools and request_info are both on.") + " Not overridable."),
		},
		{
			ID:        "toolCatalog",
			Label:     "Available Tools",
			Placement: "system",
			Included:  discoveryActive && discoverable > 0,
			Note:      toolCatalogNote(discoveryActive, discoverable),
		},
	}
	return preview
}

// toolCatalogNote explains the catalog rather than gating it, because it is the
// one block whose contents an operator cannot see in any override box: it is
// generated from the live registry, not from configured text.
func toolCatalogNote(discoveryActive bool, discoverable int) string {
	const suffix = " Kept at the end of the prompt in its own cache segment, so a changing tool population never invalidates the instructions before it. Generated from the tool registry, not overridable."
	if !discoveryActive {
		return "Names of the tools reachable through tool_search. Included whenever tools are enabled." + suffix
	}
	if discoverable == 0 {
		return "Every registered tool is already loaded, so there is nothing left to publish for tool_search." + suffix
	}
	return fmt.Sprintf("%d tool name(s) published for tool_search, which returns each one's description and schema on demand.", discoverable) + suffix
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
