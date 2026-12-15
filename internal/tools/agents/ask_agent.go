package agents

// AskAgentTool describes ask_agent. The desktop runtime serves calls in process
// through its local delegation, which owns scope and identity.
type AskAgentTool struct{}

func (t *AskAgentTool) Name() string { return "ask_agent" }

func (t *AskAgentTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Ask another specialist in the current scope. Use list_active_specialists to discover valid targets.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"to": map[string]any{
					"type":        "string",
					"description": "Specialist name from list_active_specialists.",
				},
				"prompt": map[string]any{
					"type":        "string",
					"description": "Prompt to send to the target agent.",
				},
				"history":    historySchema(),
				"timeout_ms": timeoutSchema(),
			},
			"required": []string{"prompt"},
		},
	}
}

func historySchema() map[string]any {
	return map[string]any{
		"type":        "array",
		"description": "Optional conversation history as [{role, content}]",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"role":    map[string]any{"type": "string"},
				"content": map[string]any{"type": "string"},
			},
			"required": []string{"role", "content"},
		},
	}
}

func timeoutSchema() map[string]any {
	return map[string]any{
		"type":        "integer",
		"description": "Optional timeout in milliseconds.",
	}
}
