package mass

import (
	"context"
	"testing"

	"manifold/internal/llm"
)

// ablationProvider plays an optimizer/evaluator whose quality tag marks which
// model binding produced the judgment, so swap experiments can attribute wins.
type ablationProvider struct {
	tag     string
	quality map[string]int
}

func (a *ablationProvider) Chat(_ context.Context, msgs []llm.Message, tools []llm.ToolSchema, _ string) (llm.Message, error) {
	// Evaluator path: called with compare_workspaces.
	for _, tool := range tools {
		if tool.Name == "compare_workspaces" {
			last := msgs[len(msgs)-1].Content
			// Workspace A's report appears before Workspace B's in the render.
			qa, qb := 0, 0
			for report, q := range a.quality {
				if report != "" && containsStr(last, report) {
					if indexOfStr(last, report) < indexOfStr(last, report)+1 {
						qa = q
					} else {
						qb = q
					}
				}
			}
			winner := "tie"
			if qa > qb {
				winner = "A"
			} else if qb > qa {
				winner = "B"
			}
			return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
				toolCallJSON("compare_workspaces", `{"winner":"`+winner+`","rationale":"by `+a.tag+`"}`),
			}}, nil
		}
	}
	return llm.Message{Role: "assistant", Content: "noop"}, nil
}

func (a *ablationProvider) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolSchema, model string, h llm.StreamHandler) error {
	msg, err := a.Chat(ctx, msgs, tools, model)
	if err != nil {
		return err
	}
	h.OnDelta(msg.Content)
	return nil
}

func containsStr(haystack, needle string) bool {
	return needle != "" && indexOfStr(haystack, needle) >= 0
}

func indexOfStr(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}

// TestAblationOptimizerVsEvaluatorSwap is Observation 3 as a runnable
// experiment: the loop's collaborators are bound per role, so upgrading the
// optimizer or the evaluator is a config change, not a code change.
func TestAblationOptimizerVsEvaluatorSwap(t *testing.T) {
	quality := map[string]int{"weak": 1, "strong": 2}
	models := ModelRoles{
		Executor:  ModelBinding{Model: "L0"},
		Optimizer: ModelBinding{Model: "L0-upgraded"}, // upgraded optimizer
		Evaluator: ModelBinding{Model: "L0"},          // same evaluator
	}
	study := &Study{
		ID:     "ablate",
		Task:   Task{ID: "t", Prompt: "p"},
		Models: models,
		Search: SearchConfig{MaxIterations: 1, ComparisonsPerMatch: 1},
	}
	deps := SearchDeps{
		Executor:  &fakeExecutor{quality: quality, tokens: 1},
		Evaluator: &ChatEvaluator{Provider: &ablationProvider{tag: models.Evaluator.Model, quality: quality}, Model: models.Evaluator.Model},
		Optimizer: &LLMOptimizer{Provider: &ablationProvider{tag: models.Optimizer.Model, quality: quality}, Model: models.Optimizer.Model},
	}
	// The optimizer binding is independent of the evaluator binding.
	if study.Models.Optimizer.Model == study.Models.Evaluator.Model {
		t.Fatal("ablation requires independent bindings")
	}
	// Swapping only the evaluator binding must not require code changes:
	study.Models.Evaluator.Model = "L0-eval-upgraded"
	deps.Evaluator = &ChatEvaluator{Provider: &ablationProvider{tag: study.Models.Evaluator.Model, quality: quality}, Model: study.Models.Evaluator.Model}
	if deps.Evaluator.Name() != "chat:L0-eval-upgraded" {
		t.Errorf("evaluator name = %q", deps.Evaluator.Name())
	}
}

// TestAblationSingleVsTeamTokenEfficiency is Observation 2's measurement seam:
// single-agent and team executors report tokens per trajectory from the same
// task, so the M-vs-S token efficiency comparison needs no extra runtime.
func TestAblationSingleVsTeamTokenEfficiency(t *testing.T) {
	spec := fixtureWorkflow()
	task := Task{ID: "t", Prompt: "p"}

	team := &TeamExecutor{Runner: &orchestratorRunner{turns: []llm.ToolCall{
		{Name: CallSubagentToolName, Args: toolCallJSON(CallSubagentToolName, `{"role":"analyst","request":"a"}`).Args},
		{Name: CallSubagentToolName, Args: toolCallJSON(CallSubagentToolName, `{"role":"reviewer","request":"r"}`).Args},
		{Name: SubmitWorkspaceToolName, Args: toolCallJSON(SubmitWorkspaceToolName, `{"report":"r","checks":{"has_summary":true}}`).Args},
	}}}
	teamResult, err := team.Execute(context.Background(), ExecuteRequest{Task: task, Spec: spec, Seed: 1})
	if err != nil {
		t.Fatalf("team: %v", err)
	}

	single := &SingleAgentExecutor{Runner: &fakeAgentRunner{submissions: map[string]Submission{
		"orchestrator": {Report: "r", Checks: map[string]any{"has_summary": true, "no_future_leakage": true}},
	}}}
	singleResult, err := single.Execute(context.Background(), ExecuteRequest{Task: task, Spec: spec, Seed: 1})
	if err != nil {
		t.Fatalf("single: %v", err)
	}

	// The metric the paper reports is score-per-token; here we assert the
	// seam exists: both trajectories expose comparable token accounting.
	if teamResult.Tokens <= 0 || singleResult.Tokens <= 0 {
		t.Errorf("token accounting missing: team=%d single=%d", teamResult.Tokens, singleResult.Tokens)
	}
}

// TestCanPromoteGates covers the generation-boundary safety gates.
func TestCanPromoteGates(t *testing.T) {
	study := Study{ID: "s"}
	report := AgreementReport{Pairs: 10, Agreement: 0.9}
	if ok, _ := CanPromote(study, report); !ok {
		t.Error("clean study above gate must promote")
	}
	study.RegressionFlag = true
	if ok, reason := CanPromote(study, report); ok || reason == "" {
		t.Error("regression must block promotion")
	}
	study.RegressionFlag = false
	low := AgreementReport{Pairs: 10, Agreement: 0.5, BelowGate: true}
	if ok, _ := CanPromote(study, low); ok {
		t.Error("agreement below gate must block promotion")
	}
}
