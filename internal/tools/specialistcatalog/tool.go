// Package specialistcatalog exposes the set of active specialists as a tool
// call rather than as prompt text.
//
// The catalog used to be injected into every run's user turn, so a deployment
// with many specialists paid for the full name/description list on every
// message whether or not delegation was ever considered. Behind a tool the
// same information costs one schema entry until an agent actually decides to
// delegate.
//
// The package deliberately defines its own Specialist type and Lister
// interface instead of importing the specialists package: the specialists
// registry attaches this tool to each agent's registry view, so a dependency
// in that direction would close an import cycle.
package specialistcatalog

import (
	"context"
	"encoding/json"
)

// ToolName is the registry name exposed to agents.
const ToolName = "list_active_specialists"

// Specialist is one entry of the catalog.
type Specialist struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Lister supplies the specialists currently active for the calling agent. The
// scope is the lister's concern: a per-user registry lists that user's
// specialists, a team registry lists only that team's members.
type Lister interface {
	ActiveSpecialists() []Specialist
}

// Tool reports the active specialists an agent may delegate to.
type Tool struct {
	lister Lister
}

// New constructs a list_active_specialists tool over the provided lister.
func New(lister Lister) *Tool {
	return &Tool{lister: lister}
}

func (t *Tool) Name() string { return ToolName }

func (t *Tool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "List the specialist agents currently available to delegate to, with their descriptions. Call this before agent_call, ask_agent, or delegate_to_team when you need to know which specialists exist or which one fits a task. Takes no arguments.",
		"parameters": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

// Call ignores its arguments: the tool takes none, and models routinely send
// an empty object, `null`, or nothing at all for such tools.
func (t *Tool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	if t.lister == nil {
		return map[string]any{"ok": true, "count": 0, "specialists": []Specialist{}}, nil
	}
	list := t.lister.ActiveSpecialists()
	if list == nil {
		list = []Specialist{}
	}
	return map[string]any{
		"ok":          true,
		"count":       len(list),
		"specialists": list,
	}, nil
}
