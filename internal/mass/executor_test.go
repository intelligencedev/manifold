package mass

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"manifold/internal/llm"
)

// fakeAgentRunner answers each agent with a scripted submission payload. It
// records call order and prompts so tests can assert on hops and overlays.
type fakeAgentRunner struct {
	submissions map[string]Submission
	// omitSubmit makes the named agent answer without calling submit.
	omitSubmit map[string]bool
	// reports is the free-text the agent emits before submitting.
	reports map[string]string
	calls   []string
	prompts map[string]string
}

func (f *fakeAgentRunner) RunAgent(_ context.Context, req AgentRequest) (AgentResult, error) {
	f.calls = append(f.calls, req.Name)
	if f.prompts == nil {
		f.prompts = map[string]string{}
	}
	f.prompts[req.Name] = req.Prompt
	messages := []llm.Message{
		{Role: "system", Content: req.System},
		{Role: "user", Content: req.Prompt},
	}
	if f.omitSubmit[req.Name] {
		messages = append(messages, llm.Message{Role: "assistant", Content: "done, nothing to submit"})
		return AgentResult{Conversation: Conversation{Agent: req.Name, Messages: messages, Tokens: 100}}, nil
	}
	sub := f.submissions[req.Name]
	toolName := SubmitToolName
	if req.Name == "orchestrator" {
		toolName = SubmitWorkspaceToolName
	}
	args, _ := json.Marshal(sub)
	call := llm.ToolCall{Name: toolName, Args: args, ID: "s1"}
	result := "recorded"
	if handler, ok := req.Handlers[toolName]; ok {
		out, err := handler(context.Background(), call)
		if err != nil {
			return AgentResult{}, err
		}
		result = out
	}
	messages = append(messages,
		llm.Message{Role: "assistant", Content: f.reports[req.Name], ToolCalls: []llm.ToolCall{call}},
		llm.Message{Role: "tool", ToolID: "s1", Content: result},
	)
	return AgentResult{Conversation: Conversation{Agent: req.Name, Messages: messages, Tokens: 100}}, nil
}

// orchestratorRunner plays the orchestrator with scripted tool-call turns,
// driving the real TeamExecutor handlers.
type orchestratorRunner struct {
	turns   []llm.ToolCall
	prompts map[string]string
}

func (o *orchestratorRunner) RunAgent(_ context.Context, req AgentRequest) (AgentResult, error) {
	messages := []llm.Message{{Role: "system", Content: req.System}, {Role: "user", Content: req.Prompt}}
	if o.prompts == nil {
		o.prompts = map[string]string{}
	}
	o.prompts[req.Name] = req.Prompt
	if req.Name == "orchestrator" {
		for i, turn := range o.turns {
			messages = append(messages, llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: turn.Name, Args: turn.Args, ID: fmt.Sprintf("t%d", i)}}})
			if handler, ok := req.Handlers[turn.Name]; ok {
				result, err := handler(context.Background(), llm.ToolCall{Name: turn.Name, Args: turn.Args, ID: fmt.Sprintf("t%d", i)})
				if err != nil {
					return AgentResult{}, err
				}
				messages = append(messages, llm.Message{Role: "tool", ToolID: fmt.Sprintf("t%d", i), Content: result})
			}
		}
		return AgentResult{Conversation: Conversation{Agent: req.Name, Messages: messages, Tokens: 50}}, nil
	}
	// Subagent: submit the expected contracts through the harness handler.
	args, _ := json.Marshal(submissionForRole(req.Name))
	call := llm.ToolCall{Name: SubmitToolName, Args: args, ID: "s1"}
	result := "submission recorded"
	if handler, ok := req.Handlers[SubmitToolName]; ok {
		out, err := handler(context.Background(), call)
		if err != nil {
			return AgentResult{}, err
		}
		result = out
	}
	messages = append(messages,
		llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{call}},
		llm.Message{Role: "tool", ToolID: "s1", Content: result},
	)
	return AgentResult{Conversation: Conversation{Agent: req.Name, Messages: messages, Tokens: 50}}, nil
}

func submissionForRole(name string) Submission {
	switch name {
	case "analyst":
		return Submission{Checks: map[string]any{"has_summary": true}, Artifacts: []string{"summary.md"}}
	case "reviewer":
		return Submission{Checks: map[string]any{"no_future_leakage": true}}
	default:
		return Submission{Checks: map[string]any{}}
	}
}

func TestTeamExecutorHappyPath(t *testing.T) {
	spec := fixtureWorkflow()
	runner := &orchestratorRunner{turns: []llm.ToolCall{
		{Name: CallSubagentToolName, Args: json.RawMessage(`{"role":"analyst","request":"analyze"}`)},
		{Name: CallSubagentToolName, Args: json.RawMessage(`{"role":"reviewer","request":"review"}`)},
		{Name: SubmitWorkspaceToolName, Args: json.RawMessage(`{"report":"final report","artifacts":["summary.md"],"checks":{"has_summary":true}}`)},
	}}
	executor := &TeamExecutor{Runner: runner}
	result, err := executor.Execute(context.Background(), ExecuteRequest{
		Task: Task{ID: "t1", Prompt: "analyze the widget data"},
		Spec: spec,
		Seed: 42,
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Workspace.Report != "final report" {
		t.Errorf("report = %q", result.Workspace.Report)
	}
	if got := result.CallOrder; len(got) != 2 || got[0] != "analyst" || got[1] != "reviewer" {
		t.Errorf("call order = %v", got)
	}
	if len(result.ContractFailures) != 0 {
		t.Errorf("contract failures = %v", result.ContractFailures)
	}
	if len(result.Trajectory.Conversations) != 3 {
		t.Errorf("conversations = %d, want 3 (orchestrator + 2 subagents)", len(result.Trajectory.Conversations))
	}
	// The orchestrator's prompt must carry the workflow appendix.
	if !strings.Contains(runner.prompts["orchestrator"], WorkflowBeginMarker) {
		t.Error("orchestrator prompt missing workflow appendix")
	}
}

func TestTeamExecutorContractEnforcementBlocksRun(t *testing.T) {
	spec := fixtureWorkflow()
	// Analyst omits its required contract.
	runner := &orchestratorRunner{turns: []llm.ToolCall{
		{Name: CallSubagentToolName, Args: json.RawMessage(`{"role":"analyst","request":"analyze"}`)},
		{Name: SubmitWorkspaceToolName, Args: json.RawMessage(`{"report":"r","checks":{}}`)},
	}}
	executor := &TeamExecutor{Runner: &contractViolatingRunner{inner: runner, violate: "analyst"}}
	_, err := executor.Execute(context.Background(), ExecuteRequest{
		Task: Task{ID: "t1", Prompt: "p"}, Spec: spec,
	})
	if err == nil {
		t.Fatal("expected contract violation error")
	}
	if !strings.Contains(err.Error(), "has_summary") {
		t.Errorf("error %q should name the failed contract", err)
	}
}

// contractViolatingRunner lets one role fail its contract.
type contractViolatingRunner struct {
	inner   *orchestratorRunner
	violate string
}

func (c *contractViolatingRunner) RunAgent(ctx context.Context, req AgentRequest) (AgentResult, error) {
	if req.Name == c.violate {
		inner := &fakeAgentRunner{submissions: map[string]Submission{req.Name: {Checks: map[string]any{"has_summary": false}}}}
		return inner.RunAgent(ctx, req)
	}
	return c.inner.RunAgent(ctx, req)
}

func TestTeamExecutorHopViolationNudgeVsHardFail(t *testing.T) {
	spec := fixtureWorkflow()
	// Wrong hop order: reviewer before analyst.
	turns := []llm.ToolCall{
		{Name: CallSubagentToolName, Args: json.RawMessage(`{"role":"reviewer","request":"review"}`)},
		{Name: CallSubagentToolName, Args: json.RawMessage(`{"role":"analyst","request":"analyze"}`)},
		{Name: SubmitWorkspaceToolName, Args: json.RawMessage(`{"report":"r","checks":{"has_summary":true}}`)},
	}

	nudge := &TeamExecutor{Runner: &orchestratorRunner{turns: turns}, HopPolicy: "nudge"}
	result, err := nudge.Execute(context.Background(), ExecuteRequest{Task: Task{ID: "t", Prompt: "p"}, Spec: spec})
	if err != nil {
		t.Fatalf("nudge policy should not fail the run: %v", err)
	}
	if len(result.Violations) == 0 {
		t.Error("nudge policy should record hop violations")
	}

	hard := &TeamExecutor{Runner: &orchestratorRunner{turns: turns}, HopPolicy: "hard_fail"}
	_, err = hard.Execute(context.Background(), ExecuteRequest{Task: Task{ID: "t", Prompt: "p"}, Spec: spec})
	if err == nil {
		t.Fatal("hard_fail policy should reject hop violation")
	}
}

func TestSingleAgentExecutorBaseline(t *testing.T) {
	spec := fixtureWorkflow()
	runner := &fakeAgentRunner{submissions: map[string]Submission{
		"orchestrator": {Report: "solo report", Checks: map[string]any{"has_summary": true, "no_future_leakage": true}},
	}}
	executor := &SingleAgentExecutor{Runner: runner}
	result, err := executor.Execute(context.Background(), ExecuteRequest{Task: Task{ID: "t", Prompt: "p"}, Spec: spec})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Workspace.Report != "solo report" {
		t.Errorf("report = %q", result.Workspace.Report)
	}
	if len(result.Trajectory.Conversations) != 1 {
		t.Errorf("single-agent trajectory should hold 1 conversation, got %d", len(result.Trajectory.Conversations))
	}
}

func TestEvaluateSubmissionKinds(t *testing.T) {
	checks := []ContractCheck{
		{Name: "flag", Kind: ContractBool, Required: true},
		{Name: "doc", Kind: ContractJSON, Required: true},
		{Name: "out.csv", Kind: ContractFile, Required: true},
	}
	sub := Submission{
		Checks:    map[string]any{"flag": true, "doc": "contents"},
		Artifacts: []string{"out.csv"},
	}
	results := EvaluateSubmission(checks, sub)
	if failures := RequiredFailures(checks, results); len(failures) != 0 {
		t.Errorf("unexpected failures: %v", failures)
	}

	bad := Submission{Checks: map[string]any{"flag": false}}
	results = EvaluateSubmission(checks, bad)
	failures := RequiredFailures(checks, results)
	if len(failures) != 3 {
		t.Errorf("failures = %v, want all 3", failures)
	}
}
