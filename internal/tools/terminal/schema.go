package terminal

import "manifold/internal/sandbox"

// sandboxSchemaCommandHint reports command-arg path phrasing for the resolved
// process sandbox mode so the terminal schema stays truthful in every mode.
func sandboxSchemaCommandHint() string {
	return sandbox.SchemaCommandHint()
}

func startSchema(manager *Manager) map[string]any {
	commandHint := "Bare binary name, or a command with inline args. No shell is inserted automatically."
	if !sandbox.ProcessSandboxMode().PathConfinementEnabled() {
		commandHint = "Binary name or path to an executable, with optional inline args. Absolute and outside paths are allowed; absolute executables require an explicit command rule. No shell is inserted automatically."
	}
	maxRuntime := defaultTerminalRuntimeSeconds
	if manager != nil && manager.cfg.MaxTerminalRuntimeSeconds > 0 {
		maxRuntime = manager.cfg.MaxTerminalRuntimeSeconds
	}
	return map[string]any{
		"name":        "terminal_start",
		"description": "Start a policy-controlled PTY-backed terminal in the current project workspace. " + sandboxSchemaCommandHint() + " For a long-running build or test, keep the command in the foreground and set wait_for_exit=true. Check running, timed_out and exit_code before reporting success.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"wait_for_exit": map[string]any{"type": "boolean", "description": "Return the final output and process exit status once the command exits. Defaults to false for interactive terminals."},
				"command": map[string]any{
					"type":        "string",
					"description": commandHint,
				},
				"args": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Additional command arguments. " + sandboxSchemaCommandHint(),
				},
				"stdin": map[string]any{
					"type":        "string",
					"description": "Optional initial input to write immediately after the terminal starts.",
				},
				"timeout_seconds": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"maximum":     maxRuntime,
					"description": "Maximum runtime for this terminal. Defaults to the configured maximum.",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "Optional human-friendly terminal label.",
				},
				"cols": map[string]any{
					"type":        "integer",
					"minimum":     20,
					"maximum":     300,
					"description": "PTY column count. Defaults to 80.",
				},
				"rows": map[string]any{
					"type":        "integer",
					"minimum":     5,
					"maximum":     120,
					"description": "PTY row count. Defaults to 24.",
				},
			},
			"required": []string{"command"},
		},
	}
}

func readSchema(manager *Manager) map[string]any {
	maxBytes := defaultTerminalOutputBufferBytes
	if manager != nil && manager.cfg.TerminalOutputBufferBytes > 0 {
		maxBytes = manager.cfg.TerminalOutputBufferBytes
	}
	return map[string]any{
		"name":        "terminal_read",
		"description": "Read buffered output from a terminal session. For a long-running foreground command set wait_for_exit=true and pass the previous next_seq as since_seq. The runtime waits until exit or the call deadline. Check running and exit_code for the command outcome.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"terminal_id": map[string]any{
					"type":        "string",
					"description": "Terminal session ID returned by terminal_start or terminal_list.",
				},
				"wait_for_exit": map[string]any{"type": "boolean", "description": "Wait for process completion before reading. Defaults to false."},
				"since_seq": map[string]any{
					"type":        "integer",
					"minimum":     0,
					"description": "Return output chunks with seq greater than this value.",
				},
				"max_bytes": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"maximum":     maxBytes,
					"description": "Maximum output bytes to return.",
				},
				"wait_ms": map[string]any{
					"type":        "integer",
					"minimum":     0,
					"maximum":     maxReadWaitMS,
					"description": "Optional milliseconds to wait for new output or process exit when no new chunks are available yet.",
				},
			},
			"required": []string{"terminal_id"},
		},
	}
}

func writeSchema() map[string]any {
	return map[string]any{
		"name":        "terminal_write",
		"description": "Write input to a running PTY-backed terminal session.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"terminal_id": map[string]any{"type": "string", "description": "Terminal session ID."},
				"input":       map[string]any{"type": "string", "description": "Bytes/text to write to terminal stdin."},
			},
			"required": []string{"terminal_id", "input"},
		},
	}
}

func stopSchema() map[string]any {
	return map[string]any{
		"name":        "terminal_stop",
		"description": "Stop a running terminal session. Sends a graceful signal first, then force-kills after a short grace period.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"terminal_id": map[string]any{"type": "string", "description": "Terminal session ID."},
				"signal": map[string]any{
					"type":        "string",
					"enum":        []string{"interrupt", "term", "kill"},
					"description": "Optional signal style. Defaults to interrupt.",
				},
			},
			"required": []string{"terminal_id"},
		},
	}
}

func listSchema() map[string]any {
	return map[string]any{
		"name":        "terminal_list",
		"description": "List terminal sessions visible to the current chat session and project workspace.",
		"parameters": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}
