// Package agentcatalog exposes the set of active agents as a tool
// call rather than as prompt text.
//
// The catalog used to be injected into every run's user turn, so a deployment
// with many agents paid for the full name/description list on every
// message whether or not delegation was ever considered. Behind a tool the
// same information costs one schema entry until an agent actually decides to
// delegate.
//
// The package deliberately defines its own Agent type and Lister
// interface instead of importing the agents package: the agents
// registry attaches this tool to each agent's registry view, so a dependency
// in that direction would close an import cycle.
package agentcatalog

import (
	"context"
	"encoding/json"
)

// ToolName is the registry name exposed to agents.
const ToolName = "list_active_agents"

// Agent is one entry of the catalog.
type Agent struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Team is one team entry exposed for delegate_to_team discovery.
type Team struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Lister supplies the agents currently active for the calling agent. The
// scope is the lister's concern: a per-user registry lists that user's
// agents, a team registry lists only that team's members.
type Lister interface {
	ActiveAgents() []Agent
}

// TeamLister supplies the teams available for delegate_to_team.
type TeamLister interface {
	ActiveTeams(ctx context.Context) []Team
}

// Tool reports the active agents (and optional teams) an agent may delegate to.
type Tool struct {
	lister     Lister
	teamLister TeamLister
}

// New constructs a list_active_agents tool over the provided lister.
func New(lister Lister) *Tool {
	return &Tool{lister: lister}
}

// WithTeamLister attaches a team lister so delegate_to_team targets are returned alongside agents.
func (t *Tool) WithTeamLister(lister TeamLister) *Tool {
	if t != nil {
		t.teamLister = lister
	}
	return t
}

func (t *Tool) Name() string { return ToolName }

func (t *Tool) JSONSchema() map[string]any {
	description := "List the agent agents currently available to delegate to, with their descriptions. Call this before agent_call or ask_agent when you need to know which agents exist or fit a task. Takes no arguments."
	if t.teamLister != nil {
		description = "List the agent agents and teams currently available to delegate to, with their descriptions. Call this before agent_call, ask_agent, or delegate_to_team when you need to know which targets exist or fit a task. Takes no arguments."
	}
	return map[string]any{
		"name":        t.Name(),
		"description": description,
		"parameters": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

// Call ignores its arguments: the tool takes none, and models routinely send
// an empty object, `null`, or nothing at all for such tools.
func (t *Tool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var list []Agent
	if t.lister != nil {
		list = t.lister.ActiveAgents()
	}
	if list == nil {
		list = []Agent{}
	}
	resp := map[string]any{
		"ok":     true,
		"count":  len(list),
		"agents": list,
	}
	if t.teamLister != nil {
		teams := t.teamLister.ActiveTeams(ctx)
		if teams == nil {
			teams = []Team{}
		}
		resp["teams"] = teams
		resp["team_count"] = len(teams)
	}
	return resp, nil
}
