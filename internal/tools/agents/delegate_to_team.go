package agents

// DelegateToTeamTool describes delegate_to_team. The desktop runtime serves
// calls in process through its local delegation.
type DelegateToTeamTool struct{}

func (t *DelegateToTeamTool) Name() string { return "delegate_to_team" }

func (t *DelegateToTeamTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Delegate a task to a team's orchestrator and wait for the response.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"team": map[string]any{
					"type":        "string",
					"description": "Team name to route to (invokes the team's orchestrator).",
				},
				"prompt": map[string]any{
					"type":        "string",
					"description": "Prompt to send to the team's orchestrator.",
				},
				"history":         historySchema(),
				"timeout_ms":      timeoutSchema(),
				"timeout_seconds": timeoutSecondsSchema(),
			},
			"required": []string{"team", "prompt"},
		},
	}
}
