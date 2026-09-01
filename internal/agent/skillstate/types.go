// Package skillstate implements the SKILL.state execution model: an agent loop
// that replaces an append-only conversation transcript with an explicit,
// runtime-owned execution state.
//
// Each step renders a fixed-size prompt from three inputs -- the immutable skill
// specification, the current state, and the latest observation -- and asks the
// model for a reasoning trace, a state patch, and an action. The runtime
// validates the patch before merging it, so malformed model output can never
// corrupt the state, and the reasoning trace is discarded once the patch is
// applied. Prompt size is therefore bounded by the state schema rather than by
// execution length.
package skillstate

import (
	"encoding/json"
	"strings"

	"manifold/internal/llm"
)

// StepToolName is the single synthetic tool the model calls each step. Real
// environment tools are described in the specification and dispatched by the
// runtime from Action; they are never exposed to the model as schemas.
const StepToolName = "skill_step"

const (
	defaultMaxSteps            = 50
	defaultMaxRetriesPerStep   = 3
	defaultMaxStateBytes       = 64 << 10
	defaultMaxPatchBytes       = 32 << 10
	defaultMaxObservationBytes = 16 << 10
	// defaultResendRatio is the share of a patch's keys that may repeat the
	// current state verbatim before the patch is flagged as a full-state resend.
	defaultResendRatio = 0.9
	// minResendKeys keeps the resend heuristic away from small, ordinary patches.
	minResendKeys = 3
)

// RunConfig holds the runtime controls for a single state-mode run.
type RunConfig struct {
	Enabled             bool
	MaxSteps            int
	MaxRetriesPerStep   int
	MaxStateBytes       int
	MaxPatchBytes       int
	MaxObservationBytes int
	// Strict escalates advisory patch diagnostics -- full-state resends and
	// container replacements -- from warnings to errors, forcing a retry.
	Strict bool
	// ResendRatio is the share of a patch's top-level keys that may repeat the
	// current state unchanged before the runtime flags a full-state resend.
	ResendRatio float64
}

// DefaultRunConfig returns the disabled-by-default configuration; opting in
// stays explicit, matching the harness precedent.
func DefaultRunConfig() RunConfig {
	return normalizeRunConfig(RunConfig{})
}

func normalizeRunConfig(cfg RunConfig) RunConfig {
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = defaultMaxSteps
	}
	if cfg.MaxRetriesPerStep < 0 {
		cfg.MaxRetriesPerStep = 0
	}
	if cfg.MaxRetriesPerStep == 0 {
		cfg.MaxRetriesPerStep = defaultMaxRetriesPerStep
	}
	if cfg.MaxStateBytes <= 0 {
		cfg.MaxStateBytes = defaultMaxStateBytes
	}
	if cfg.MaxPatchBytes <= 0 {
		cfg.MaxPatchBytes = defaultMaxPatchBytes
	}
	if cfg.MaxObservationBytes <= 0 {
		cfg.MaxObservationBytes = defaultMaxObservationBytes
	}
	if cfg.ResendRatio <= 0 || cfg.ResendRatio > 1 {
		cfg.ResendRatio = defaultResendRatio
	}
	return cfg
}

// Spec is the immutable procedural specification P: everything about the skill
// that does not change between steps.
type Spec struct {
	SkillID      string
	Name         string
	Instructions string
	// Schema declares the top-level shape of the execution state. It may be
	// empty, in which case validation falls back to size limits and the
	// advisory patch checks.
	Schema Schema
	// InitialState seeds the state at step zero.
	InitialState map[string]any
	// Actions are the environment tools the model may name in Action.Tool. They
	// are rendered into the specification text rather than sent as schemas.
	Actions []llm.ToolSchema
}

// Action is the environment call the model selects for the current step.
type Action struct {
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Step is one decoded model response: transient reasoning, the durable state
// delta, and the next action.
type Step struct {
	// Reasoning is discarded from every subsequent prompt once the patch is
	// applied. Callers may still log it out of band.
	Reasoning string  `json:"reasoning"`
	Patch     Patch   `json:"state_patch"`
	Action    *Action `json:"action,omitempty"`
	// Done ends the run; Result carries the final answer.
	Done   bool   `json:"done,omitempty"`
	Result string `json:"result,omitempty"`
}

// StepToolSchema builds the synthetic per-step tool schema. The patch and
// action arguments are open objects by necessity, so providers that coerce
// schemas to strict mode need the relaxation handled at the provider seam.
func StepToolSchema(spec Spec) llm.ToolSchema {
	toolProperty := map[string]any{
		"type":        "string",
		"description": "Name of the tool to execute.",
	}
	if names := actionNames(spec.Actions); len(names) > 0 {
		toolProperty["enum"] = names
	}
	return llm.ToolSchema{
		Name:        StepToolName,
		Title:       "Skill step",
		Description: "Record the state patch for this step and choose the next action.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"reasoning": map[string]any{
					"type":        "string",
					"description": "Step-by-step thinking. Discarded after this step; anything durable must go into state_patch.",
				},
				"state_patch": map[string]any{
					"type":                 "object",
					"additionalProperties": true,
					"description":          "Only the keys that change. Omitted keys keep their value, null deletes a key, nested objects merge recursively.",
				},
				"action": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"description":          "The next tool to run. Omit when done is true.",
					"properties": map[string]any{
						"tool": toolProperty,
						"args": map[string]any{
							"type":                 "object",
							"additionalProperties": true,
							"description":          "Arguments for the tool.",
						},
					},
					"required": []any{"tool"},
				},
				"done": map[string]any{
					"type":        "boolean",
					"description": "True when the task is complete and no further action is needed.",
				},
				"result": map[string]any{
					"type":        "string",
					"description": "Final answer, set only when done is true.",
				},
			},
			"required": []any{"reasoning", "state_patch"},
		},
	}
}

func actionNames(actions []llm.ToolSchema) []any {
	out := make([]any, 0, len(actions))
	seen := make(map[string]struct{}, len(actions))
	for _, action := range actions {
		name := strings.TrimSpace(action.Name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}
