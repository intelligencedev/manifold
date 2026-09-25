package cli

// buildSchema constructs the OpenAI-compatible JSON schema for run_cli.
func buildSchema(t *tool) map[string]any {
	max := 30 // default; the ExecutorImpl enforces its own max timeout too
	if impl, ok := t.exec.(*ExecutorImpl); ok {
		if impl.cfg.MaxCommandSeconds > 0 {
			max = impl.cfg.MaxCommandSeconds
		}
	}
	return map[string]any{
		"name":        "run_cli",
		"description": "Execute a policy-controlled and sandboxed CLI command in the current project workspace. No shell is inserted automatically.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":         map[string]any{"type": "string", "description": "Bare binary name (e.g., ls, git, go)."},
				"args":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Arguments as a JSON array with one element per argument, e.g. [\"commit\", \"-m\", \"fix bug\"]. No shell: pipes, redirects and variable expansion are not available."},
				"timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": max},
				"stdin":           map[string]any{"type": "string"},
			},
			"required": []string{"command"},
		},
	}
}
