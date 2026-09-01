package skillstate

import (
	"fmt"
	"strings"

	"manifold/internal/llm"
)

// stateDiscipline tells the model the rules the runtime actually enforces: it
// has no transcript, its reasoning is discarded, and the patch is a delta.
const stateDiscipline = `## Execution mode

You are running in state mode. There is no conversation history. At every step
you see only this specification, the current execution state, and the single
most recent observation. Everything else has been discarded.

Anything you will need later must be written into the execution state now.
Your reasoning for this step is thrown away as soon as your patch is applied,
so a conclusion that only exists in your reasoning is lost.

Call the ` + "`" + StepToolName + "`" + ` tool exactly once. In it:

- state_patch: include ONLY the keys that change. The runtime merges your patch
  into the state: a key you omit keeps its current value, a key you set is
  overwritten, a key set to null is deleted, and nested objects merge key by
  key. Never resend the whole state.
- action: the next tool to run, with its arguments.
- done: set true, with a result, when the task is finished. Then omit action.

The runtime validates your patch before applying it. If it is rejected, the
state is left untouched and you are told why.`

// Render builds the per-step prompt from the specification, the current state,
// and the latest observation. The result is always two messages, and its size
// is bounded by the specification and state schema rather than by how many
// steps have already run.
func Render(spec Spec, state State, observation string, cfg RunConfig) []llm.Message {
	cfg = normalizeRunConfig(cfg)

	var system strings.Builder
	if instructions := strings.TrimSpace(spec.Instructions); instructions != "" {
		system.WriteString(instructions)
		system.WriteString("\n\n")
	}
	system.WriteString(stateDiscipline)
	if schema := renderSchema(spec.Schema); schema != "" {
		system.WriteString("\n\n")
		system.WriteString(schema)
	}
	if actions := renderActions(spec.Actions); actions != "" {
		system.WriteString("\n\n")
		system.WriteString(actions)
	}

	var user strings.Builder
	user.WriteString("Skill Execution State:\n```json\n")
	user.Write(state.Bytes())
	user.WriteString("\n```\n\nLatest Observation:\n")
	user.WriteString(truncate(observation, cfg.MaxObservationBytes))

	return []llm.Message{
		{Role: "system", Content: system.String()},
		{Role: "user", Content: user.String()},
	}
}

func renderSchema(schema Schema) string {
	if len(schema) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("## State schema\n\nThe execution state holds exactly these fields:\n")
	for _, name := range schema.Fields() {
		spec := schema[name]
		out.WriteString("\n- `")
		out.WriteString(name)
		out.WriteString("`")
		if len(spec.Types) > 0 {
			fmt.Fprintf(&out, " (%s", strings.Join(spec.Types, " | "))
			if spec.Required {
				out.WriteString(", required")
			}
			out.WriteString(")")
		} else if spec.Required {
			out.WriteString(" (required)")
		}
		if spec.Description != "" {
			out.WriteString(" -- ")
			out.WriteString(spec.Description)
		}
	}
	return out.String()
}

func renderActions(actions []llm.ToolSchema) string {
	if len(actions) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("## Available actions\n\nSet action.tool to one of these names:\n")
	for _, action := range actions {
		name := strings.TrimSpace(action.Name)
		if name == "" {
			continue
		}
		out.WriteString("\n- `")
		out.WriteString(name)
		out.WriteString("`")
		if description := strings.TrimSpace(action.Description); description != "" {
			out.WriteString(" -- ")
			out.WriteString(description)
		}
	}
	return out.String()
}

// truncate keeps an observation inside its budget. Observations are replaced
// every step, so anything worth keeping belongs in the state instead.
func truncate(text string, limit int) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	const notice = "\n\n[observation truncated: write what you need into the state now, it will not be shown again]"
	if limit <= len(notice) {
		return text[:limit]
	}
	return text[:limit-len(notice)] + notice
}
