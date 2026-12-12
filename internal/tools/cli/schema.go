package cli

import "manifold/internal/config"

// buildSchema constructs the OpenAI-compatible JSON schema for run_cli.
func buildSchema(t *tool) map[string]any {
	max := 30 // default; the ExecutorImpl enforces its own max timeout too
	mode := config.SandboxModeEnforced
	if impl, ok := t.exec.(*ExecutorImpl); ok {
		if impl.cfg.MaxCommandSeconds > 0 {
			max = impl.cfg.MaxCommandSeconds
		}
		mode = sandboxModeForTool(impl.cfg)
	}
	description := "Execute a policy-controlled CLI command in the current project workspace. No shell is inserted automatically. Supply args for commands that need them. For osascript provide a script via args or stdin. timeout_seconds only sets a deadline."
	commandDesc := "Bare binary name (e.g., ls, git, go)."
	argsDesc := "Arguments as a JSON array with one element per argument, e.g. [\"commit\", \"-m\", \"fix bug\"]. No shell: pipes, redirects and variable expansion are not available."
	if !mode.OSSandboxEnabled() {
		description = "Execute a policy-controlled CLI command. No shell is inserted automatically. Supply args for commands that need them. For osascript provide a script via args or stdin. timeout_seconds only sets a deadline. There is no OS command sandbox in this launch mode."
	}
	if !mode.PathConfinementEnabled() {
		description += " Commands inherit the full parent environment and may access paths outside the project."
		commandDesc = "Binary name (e.g., ls, git, go) or a path to an executable. In this launch mode absolute paths and paths outside the project are allowed."
		argsDesc = "Arguments as a JSON array with one element per argument, e.g. [\"commit\", \"-m\", \"fix bug\"]. No shell: pipes, redirects and variable expansion are not available. Absolute paths and paths outside the project are allowed."
	}
	return map[string]any{
		"name":        "run_cli",
		"description": description,
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":         map[string]any{"type": "string", "description": commandDesc},
				"args":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": argsDesc},
				"timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": max},
				"stdin":           map[string]any{"type": "string"},
			},
			"required": []string{"command"},
		},
	}
}

// sandboxModeForTool reports the effective launch mode for tool schema text.
// The process mode is set once at launch; the configured value is the same
// thing after canonicalization, and Effective() fails closed to enforced for
// anything unexpected.
func sandboxModeForTool(cfg config.ExecConfig) config.SandboxMode {
	return cfg.Sandbox.EffectiveMode().Effective()
}
