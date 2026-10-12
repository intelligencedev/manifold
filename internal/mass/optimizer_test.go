package mass

import (
	"context"
	"errors"
	"strings"
	"testing"

	"manifold/internal/llm"
)

func TestLLMOptimizerReviseAcceptsValidWorkflow(t *testing.T) {
	provider := newScriptedProvider(scriptedCall{toolCalls: []llm.ToolCall{
		toolCallJSON("revise_workflow", `{
			"workflow": {
				"roles": [{"name": "analyst", "instruction": "do it", "contracts": [{"name": "c1", "kind": "bool", "required": true}]}],
				"hops": [{"from": "orchestrator", "to": "analyst"}, {"from": "analyst", "to": "orchestrator"}]
			},
			"rationale": "more contracts",
			"diff_summary": "added c1"
		}`),
	}})
	opt := &LLMOptimizer{Provider: provider, Model: "test"}
	spec, diags, err := opt.Revise(context.Background(), OptimizerRequest{
		Task:     Task{Prompt: "p"},
		Spec:     fixtureWorkflow(),
		Sampling: Sampling{Temperature: 0.9},
	})
	if err != nil {
		t.Fatal(err)
	}
	if HasErrors(diags) {
		t.Errorf("diags = %v", diags)
	}
	if len(spec.Roles) != 1 || spec.Roles[0].Name != "analyst" {
		t.Errorf("spec = %+v", spec)
	}
	if spec.Version != fixtureWorkflow().Version+1 {
		t.Errorf("version = %d, want incumbent version + 1", spec.Version)
	}
}

func TestLLMOptimizerRetriesOnInvalidWorkflow(t *testing.T) {
	// First proposal: empty roles (invalid). Second: valid.
	provider := newScriptedProvider(
		scriptedCall{toolCalls: []llm.ToolCall{
			toolCallJSON("revise_workflow", `{"workflow": {"roles": []}, "rationale": "x"}`),
		}},
		scriptedCall{toolCalls: []llm.ToolCall{
			toolCallJSON("revise_workflow", `{"workflow": {"roles": [{"name": "r", "instruction": "i"}]}, "rationale": "y"}`),
		}},
	)
	opt := &LLMOptimizer{Provider: provider, Model: "test"}
	spec, _, err := opt.Revise(context.Background(), OptimizerRequest{
		Task:     Task{Prompt: "p"},
		Spec:     fixtureWorkflow(),
		Sampling: Sampling{Temperature: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(spec.Roles) != 1 {
		t.Errorf("spec = %+v", spec)
	}
	// The retry prompt must carry the rejection diagnostics.
	found := false
	for _, msgs := range provider.received {
		for _, msg := range msgs {
			if msg.Role == "user" && strings.Contains(msg.Content, "REJECTED") {
				found = true
			}
		}
	}
	if !found {
		t.Error("retry prompt missing rejection notice")
	}
}

func TestLLMOptimizerExhaustsRetries(t *testing.T) {
	provider := newScriptedProvider(
		scriptedCall{toolCalls: []llm.ToolCall{toolCallJSON("revise_workflow", `{"workflow": {"roles": []}, "rationale": "x"}`)}},
		scriptedCall{toolCalls: []llm.ToolCall{toolCallJSON("revise_workflow", `{"workflow": {"roles": []}, "rationale": "x"}`)}},
	)
	opt := &LLMOptimizer{Provider: provider, Model: "test", Retries: 1}
	_, _, err := opt.Revise(context.Background(), OptimizerRequest{
		Task:     Task{Prompt: "p"},
		Spec:     fixtureWorkflow(),
		Sampling: Sampling{Temperature: 1},
	})
	if !errors.Is(err, ErrMalformedRevision) {
		t.Errorf("err = %v, want ErrMalformedRevision after retries", err)
	}
}
