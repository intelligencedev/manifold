package mass

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"manifold/internal/llm"
)

// ErrMalformedRevision marks an optimizer reply that could not be decoded.
var ErrMalformedRevision = errors.New("mass: malformed workflow revision")

// OptimizerRequest is one revision step of the inner loop.
type OptimizerRequest struct {
	Task     Task
	Spec     WorkflowSpec
	Feedback []Feedback
	Sampling Sampling
}

// Optimizer proposes the next workflow candidate from feedback history.
type Optimizer interface {
	Revise(ctx context.Context, req OptimizerRequest) (WorkflowSpec, []Diagnostic, error)
}

var reviseToolSchema = llm.ToolSchema{
	Name:        "revise_workflow",
	Title:       "Revise workflow",
	Description: "Propose the next team workflow. Push task information into contracts and hops; keep roles and instructions lean.",
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"workflow": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"roles": map[string]any{"type": "array", "items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"name":           map[string]any{"type": "string"},
							"responsibility": map[string]any{"type": "string"},
							"instruction":    map[string]any{"type": "string"},
							"contracts": map[string]any{"type": "array", "items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"name":        map[string]any{"type": "string"},
									"kind":        map[string]any{"type": "string", "enum": []string{"bool", "json", "file"}},
									"description": map[string]any{"type": "string"},
									"required":    map[string]any{"type": "boolean"},
								},
								"required": []string{"name"},
							}},
						},
						"required": []string{"name", "instruction"},
					}},
					"hops": map[string]any{"type": "array", "items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"from": map[string]any{"type": "string"},
							"to":   map[string]any{"type": "string"},
							"note": map[string]any{"type": "string"},
						},
						"required": []string{"from", "to"},
					}},
					"notes": map[string]any{"type": "string"},
				},
				"required": []string{"roles"},
			},
			"rationale":    map[string]any{"type": "string"},
			"diff_summary": map[string]any{"type": "string"},
		},
		"required": []string{"workflow", "rationale"},
	},
}

// LLMOptimizer revises workflows through the strict revise_workflow schema.
// Invalid proposals are re-prompted with diagnostics, bounded by retries.
type LLMOptimizer struct {
	Provider llm.Provider
	Model    string
	Retries  int
}

// Revise proposes and validates the next candidate workflow.
func (o *LLMOptimizer) Revise(ctx context.Context, req OptimizerRequest) (WorkflowSpec, []Diagnostic, error) {
	if o.Provider == nil {
		return WorkflowSpec{}, nil, errors.New("mass: nil optimizer provider")
	}
	retries := o.Retries
	if retries <= 0 {
		retries = 2
	}
	observation := ""
	var lastDiags []Diagnostic
	for attempt := 0; attempt <= retries; attempt++ {
		messages := []llm.Message{
			{Role: "system", Content: optimizerSystem},
			{Role: "user", Content: renderRevisionRequest(req, observation)},
		}
		msg, err := o.Provider.Chat(ctx, messages, []llm.ToolSchema{reviseToolSchema}, o.Model)
		if err != nil {
			return WorkflowSpec{}, nil, err
		}
		spec, rationale, decodeErr := decodeRevision(msg)
		if decodeErr != nil {
			lastDiags = []Diagnostic{errf("optimizer.malformed", "workflow",
				"%v; call revise_workflow exactly once with a valid workflow", decodeErr)}
		} else {
			diags := ValidateWorkflow(spec)
			if !HasErrors(diags) {
				if spec.Version == 0 {
					spec.Version = req.Spec.Version + 1
				}
				if spec.ID == "" {
					spec.ID = req.Spec.ID
				}
				_ = rationale
				return spec, diags, nil
			}
			lastDiags = diags
		}
		observation = "\n\nYour previous revise_workflow call was REJECTED. Problems:\n"
		for _, diag := range lastDiags {
			if diag.Severity == SeverityError {
				observation += "- " + diagString(diag) + "\n"
			}
		}
	}
	return WorkflowSpec{}, lastDiags, fmt.Errorf("%w: no valid workflow after %d attempts", ErrMalformedRevision, retries+1)
}

const optimizerSystem = `You are the workflow optimizer in a recursive self-improvement loop.
You rewrite the team workflow (roles, instructions, contracts, hops) given the
task and the evaluator feedback history. Emphasize CONTRACTS and HOPS: push
task-specific evidence requirements into contracts (explicit, checkable
artifacts like no_future_leakage: true) and push sequencing knowledge into the
hop schedule. Keep roles and instructions lean. Make minimal, targeted edits to
the incumbent workflow; do not rewrite what is not failing.`

func renderRevisionRequest(req OptimizerRequest, observation string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Task:\n%s\n\nIncumbent workflow:\n%s\n\nFeedback history:\n",
		req.Task.Prompt, mustCanonical(req.Spec))
	if len(req.Feedback) == 0 {
		b.WriteString("(none yet — this is iteration 1)\n")
	}
	for _, fb := range req.Feedback {
		fmt.Fprintf(&b, "- iteration %d (candidate %s): winner=%s", fb.Iteration, shortHash(fb.CandidateHash), fb.Winner)
		if fb.Rationale != "" {
			fmt.Fprintf(&b, "; %s", fb.Rationale)
		}
		if len(fb.FailedContracts) > 0 {
			fmt.Fprintf(&b, "; failed contracts: %s", strings.Join(fb.FailedContracts, ", "))
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nSampling: temperature=%.2f (step decay is active).\n", req.Sampling.Temperature)
	b.WriteString(observation)
	b.WriteString("\nPropose the next workflow now via revise_workflow.")
	return b.String()
}

func decodeRevision(msg llm.Message) (WorkflowSpec, string, error) {
	var raw []byte
	if len(msg.ToolCalls) > 0 {
		raw = msg.ToolCalls[0].Args
	} else if match := fencedJSON.FindStringSubmatch(msg.Content); match != nil {
		raw = []byte(match[1])
	} else {
		return WorkflowSpec{}, "", fmt.Errorf("%w: no revise_workflow call or fenced JSON", ErrMalformedRevision)
	}
	var payload struct {
		Workflow    WorkflowSpec `json:"workflow"`
		Rationale   string       `json:"rationale"`
		DiffSummary string       `json:"diff_summary"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return WorkflowSpec{}, "", fmt.Errorf("%w: %v", ErrMalformedRevision, err)
	}
	return payload.Workflow, payload.Rationale, nil
}

func mustCanonical(spec WorkflowSpec) string {
	raw, err := CanonicalJSON(spec)
	if err != nil {
		return "<unrenderable workflow>"
	}
	return string(raw)
}

func shortHash(hash string) string {
	if len(hash) > 8 {
		return hash[:8]
	}
	return hash
}
