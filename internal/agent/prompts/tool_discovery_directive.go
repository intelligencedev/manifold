package prompts

import "strings"

// toolDiscoveryDirectiveMarker delimits the per-turn directive so it can be
// detected (for idempotency) and recognized by context minifiers.
const toolDiscoveryDirectiveMarker = "[tool_discovery_directive]"

// toolDiscoveryDirective is appended to the current user turn whenever deferred
// tool discovery is active. It lives in the user message rather than the system
// prompt for two reasons: the stable system prefix stays byte-identical so
// provider prompt caches keep hitting, and instructions adjacent to the request
// are followed far more reliably than the same text buried in a long preamble.
//
// The two blocks divide by kind, not by topic. The system-side [tool_discovery]
// block holds the standing rules and mechanics of tool_search: prefer visible
// tools, do not re-confirm one you can already see, how to search, and that a
// loaded tool stays callable for the rest of the run. This block holds only the
// per-turn procedure, which is what needed to sit next to the live request.
//
// Keep it that way when editing. Restating a standing rule here does not
// reinforce it; it just means a future edit to one copy silently contradicts the
// other, and both reach the model on the same request.
const toolDiscoveryDirective = `
[tool_discovery_directive]
- Before answering, identify the capabilities this request needs (for example: web or news search, reading files, running code, fetching a URL).
- For every needed capability that no currently visible tool clearly provides, call tool_search first.
- Do not answer from memory, refuse, or claim a capability is unavailable until tool_search has returned no suitable tool.
[/tool_discovery_directive]`

// ToolDiscoveryUserDirective returns the per-turn tool-discovery directive,
// honoring an operator override when one is configured.
func ToolDiscoveryUserDirective(overrides ...InstructionOverrides) string {
	return strings.TrimSpace(instructionBlock(firstOverride(overrides).ToolDiscoveryDirective, toolDiscoveryDirective))
}

// EnsureToolDiscoveryDirective appends the directive to existing user-prompt
// context, leaving it untouched when the block is already present.
func EnsureToolDiscoveryDirective(userPromptContext string, overrides ...InstructionOverrides) string {
	if strings.Contains(userPromptContext, toolDiscoveryDirectiveMarker) {
		return userPromptContext
	}
	directive := ToolDiscoveryUserDirective(overrides...)
	if strings.TrimSpace(userPromptContext) == "" {
		return directive
	}
	return strings.TrimSpace(userPromptContext) + "\n\n" + directive
}
