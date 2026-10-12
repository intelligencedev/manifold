package mass

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"manifold/internal/llm"
)

// ErrContractViolation marks a run blocked by unmet required contract checks.
var ErrContractViolation = errors.New("mass: required contract violation")

// ErrHopViolation marks a run that deviated from its hop schedule under
// hard-fail policy.
var ErrHopViolation = errors.New("mass: hop schedule violation")

// ContractError lists the required contract checks a run failed.
type ContractError struct {
	Role     string
	Failures []string
}

func (e *ContractError) Error() string {
	return fmt.Sprintf("mass: role %q failed required contracts: %s", e.Role, strings.Join(e.Failures, ", "))
}

func (e *ContractError) Is(target error) bool { return target == ErrContractViolation }

// HopError lists the hop-schedule deviations of a run.
type HopError struct {
	Violations []string
}

func (e *HopError) Error() string {
	return "mass: " + strings.Join(e.Violations, "; ")
}

func (e *HopError) Is(target error) bool { return target == ErrHopViolation }

// ToolHandler executes one tool call and returns the tool result text.
type ToolHandler func(ctx context.Context, call llm.ToolCall) (string, error)

// AgentRequest describes one agent invocation (orchestrator or subagent).
type AgentRequest struct {
	Name     string // "orchestrator" or a role name
	System   string
	Prompt   string
	Tools    []llm.ToolSchema
	Handlers map[string]ToolHandler
	MaxSteps int
}

// AgentResult is one agent's completed conversation.
type AgentResult struct {
	Conversation Conversation
}

// AgentRunner is the executor seam onto the agent runtime. ProviderRunner
// implements it directly over an llm.Provider; production deployments can wrap
// the full Engine behind the same interface.
type AgentRunner interface {
	RunAgent(ctx context.Context, req AgentRequest) (AgentResult, error)
}

// ProviderRunner runs an agent as a bounded tool loop over an llm.Provider.
type ProviderRunner struct {
	Provider llm.Provider
	Model    string
}

// RunAgent drives up to MaxSteps provider turns, dispatching tool calls until
// the model answers without tools.
func (r *ProviderRunner) RunAgent(ctx context.Context, req AgentRequest) (AgentResult, error) {
	if r.Provider == nil {
		return AgentResult{}, errors.New("mass: nil provider")
	}
	maxSteps := req.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 16
	}
	messages := []llm.Message{{Role: "system", Content: req.System}, {Role: "user", Content: req.Prompt}}
	toolCalls := 0
	for step := 0; step < maxSteps; step++ {
		msg, err := r.Provider.Chat(ctx, messages, req.Tools, r.Model)
		if err != nil {
			return AgentResult{}, err
		}
		messages = append(messages, msg)
		if len(msg.ToolCalls) == 0 {
			return AgentResult{Conversation: Conversation{
				Agent:    req.Name,
				Messages: messages,
				Tokens:   countTokens(messages),
			}}, nil
		}
		for _, call := range msg.ToolCalls {
			toolCalls++
			handler, ok := req.Handlers[call.Name]
			if !ok {
				messages = append(messages, llm.Message{Role: "tool", ToolID: call.ID,
					Content: fmt.Sprintf("unknown tool %q", call.Name)})
				continue
			}
			result, err := handler(ctx, call)
			if err != nil {
				result = "tool error: " + err.Error()
			}
			messages = append(messages, llm.Message{Role: "tool", ToolID: call.ID, Content: result})
		}
	}
	return AgentResult{}, fmt.Errorf("mass: agent %q exceeded %d steps", req.Name, maxSteps)
}

// ExecuteRequest is one seed execution of a workflow on a task.
type ExecuteRequest struct {
	Task Task
	Spec WorkflowSpec
	Seed int64
}

// RunResult is one execution's workspace, trajectory, and enforcement
// outcomes.
type RunResult struct {
	Workspace        Workspace
	Trajectory       Trajectory
	Checks           map[string][]CheckResult // per role
	Violations       []string                 // hop violations (nudge policy)
	ContractFailures []string                 // required contract failures
	Tokens           int
	CallOrder        []string
}

// Executor produces a workspace for a task under a workflow.
type Executor interface {
	Execute(ctx context.Context, req ExecuteRequest) (RunResult, error)
	Name() string
}

// TeamExecutor runs the orchestrator + subagents team from a WorkflowSpec.
type TeamExecutor struct {
	Runner AgentRunner
	// HopPolicy is "nudge" (default) or "hard_fail".
	HopPolicy string
	MaxSteps  int
}

func (e *TeamExecutor) Name() string { return "team" }

var submitSchema = llm.ToolSchema{
	Name:        SubmitToolName,
	Description: "Return your artifacts and contract check results. Required checks must be explicitly satisfied.",
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"artifacts": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"checks":    map[string]any{"type": "object"},
			"report":    map[string]any{"type": "string"},
		},
		"required": []string{"checks"},
	},
}

var submitWorkspaceSchema = llm.ToolSchema{
	Name:        SubmitWorkspaceToolName,
	Description: "Finish the task by submitting the workspace: final report, artifacts, and declared contract checks.",
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"report":    map[string]any{"type": "string"},
			"artifacts": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"checks":    map[string]any{"type": "object"},
		},
		"required": []string{"report"},
	},
}

var callSubagentSchema = llm.ToolSchema{
	Name:        CallSubagentToolName,
	Description: "Delegate one unit of work to a workflow role. Returns the subagent's summary and contract check results.",
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"role":    map[string]any{"type": "string"},
			"request": map[string]any{"type": "string"},
		},
		"required": []string{"role", "request"},
	},
}

// Execute runs the team and enforces contracts and hop order.
func (e *TeamExecutor) Execute(ctx context.Context, req ExecuteRequest) (RunResult, error) {
	if diags := ValidateWorkflow(req.Spec); HasErrors(diags) {
		return RunResult{}, fmt.Errorf("mass: invalid workflow: %s", joinDiagnostics(diags))
	}
	roles := map[string]Role{}
	for _, role := range req.Spec.Roles {
		roles[role.Name] = role
	}

	var (
		conversations []Conversation
		callOrder     []string
		submissions   = map[string]Submission{}
		roleResults   = map[string][]CheckResult{}
		failures      []string
		workspace     Workspace
		workspaceSet  bool
	)

	runSubagent := func(ctx context.Context, role Role, request string) (Submission, []CheckResult, error) {
		var captured Submission
		submitted := false
		handlers := map[string]ToolHandler{
			SubmitToolName: func(_ context.Context, call llm.ToolCall) (string, error) {
				var sub Submission
				if err := json.Unmarshal(call.Args, &sub); err != nil {
					return "", fmt.Errorf("malformed submit payload: %w", err)
				}
				captured = sub
				submitted = true
				return "submission recorded", nil
			},
		}
		result, err := e.Runner.RunAgent(ctx, AgentRequest{
			Name:     role.Name,
			System:   subagentSystem(req.Spec, role),
			Prompt:   request,
			Tools:    []llm.ToolSchema{submitSchema},
			Handlers: handlers,
			MaxSteps: e.MaxSteps,
		})
		if err != nil {
			return Submission{}, nil, err
		}
		conversations = append(conversations, result.Conversation)
		if !submitted {
			return Submission{}, nil, &ContractError{Role: role.Name, Failures: []string{"submit"}}
		}
		return captured, EvaluateSubmission(role.Contracts, captured), nil
	}

	handlers := map[string]ToolHandler{
		CallSubagentToolName: func(ctx context.Context, call llm.ToolCall) (string, error) {
			var args struct {
				Role    string `json:"role"`
				Request string `json:"request"`
			}
			if err := json.Unmarshal(call.Args, &args); err != nil {
				return "", fmt.Errorf("malformed call_subagent payload: %w", err)
			}
			role, ok := roles[args.Role]
			if !ok {
				return "", fmt.Errorf("unknown role %q", args.Role)
			}
			callOrder = append(callOrder, args.Role)
			sub, results, err := runSubagent(ctx, role, args.Request)
			if err != nil {
				return "", err
			}
			submissions[args.Role] = sub
			roleResults[args.Role] = results
			var summary strings.Builder
			fmt.Fprintf(&summary, "Role %s submission:\n", role.Name)
			for _, result := range results {
				status := "PASS"
				if !result.Passed {
					status = "FAIL"
					if result.Detail != "" {
						status += " (" + result.Detail + ")"
					}
				}
				fmt.Fprintf(&summary, "- contract %s: %s\n", result.Name, status)
			}
			if required := RequiredFailures(role.Contracts, results); len(required) > 0 {
				failures = append(failures, required...)
				return summary.String() + "REQUIRED CONTRACTS FAILED: " + strings.Join(required, ", "), nil
			}
			return summary.String(), nil
		},
		SubmitWorkspaceToolName: func(_ context.Context, call llm.ToolCall) (string, error) {
			var sub Submission
			if err := json.Unmarshal(call.Args, &sub); err != nil {
				return "", fmt.Errorf("malformed submit_workspace payload: %w", err)
			}
			workspace = Workspace{
				Report:    sub.Report,
				Artifacts: sub.Artifacts,
				Checks:    checksToMap(EvaluateSubmission(flattenContracts(req.Spec), sub)),
			}
			workspaceSet = true
			return "workspace recorded", nil
		},
	}

	orchestrator, err := e.Runner.RunAgent(ctx, AgentRequest{
		Name:     "orchestrator",
		System:   orchestratorSystem(req.Spec),
		Prompt:   RenderWorkflowText(req.Spec, req.Task.Prompt),
		Tools:    []llm.ToolSchema{callSubagentSchema, submitWorkspaceSchema},
		Handlers: handlers,
		MaxSteps: e.MaxSteps,
	})
	if err != nil {
		return RunResult{}, err
	}
	conversations = append([]Conversation{orchestrator.Conversation}, conversations...)

	result := RunResult{
		Workspace:        workspace,
		Checks:           roleResults,
		ContractFailures: failures,
		CallOrder:        callOrder,
	}
	result.Trajectory = Trajectory{
		ID:            trajectoryID(req),
		Conversations: conversations,
	}
	for _, conv := range conversations {
		result.Tokens += conv.Tokens
	}
	result.Trajectory.Tokens = result.Tokens

	if !workspaceSet {
		return result, errors.New("mass: orchestrator never submitted a workspace")
	}
	violations := HopViolations(ExpectedHopSequence(req.Spec), callOrder)
	result.Violations = violations
	if len(violations) > 0 && e.HopPolicy == "hard_fail" {
		return result, &HopError{Violations: violations}
	}
	if len(failures) > 0 {
		return result, &ContractError{Role: "team", Failures: failures}
	}
	return result, nil
}

// SingleAgentExecutor is the paper's M-vs-S ablation baseline: one agent gets
// every role's instructions and must satisfy every contract itself.
type SingleAgentExecutor struct {
	Runner   AgentRunner
	MaxSteps int
}

func (e *SingleAgentExecutor) Name() string { return "single" }

// Execute runs the single-agent baseline.
func (e *SingleAgentExecutor) Execute(ctx context.Context, req ExecuteRequest) (RunResult, error) {
	if diags := ValidateWorkflow(req.Spec); HasErrors(diags) {
		return RunResult{}, fmt.Errorf("mass: invalid workflow: %s", joinDiagnostics(diags))
	}
	var (
		workspace    Workspace
		workspaceSet bool
		results      []CheckResult
	)
	handlers := map[string]ToolHandler{
		SubmitWorkspaceToolName: func(_ context.Context, call llm.ToolCall) (string, error) {
			var sub Submission
			if err := json.Unmarshal(call.Args, &sub); err != nil {
				return "", fmt.Errorf("malformed submit_workspace payload: %w", err)
			}
			results = EvaluateSubmission(flattenContracts(req.Spec), sub)
			workspace = Workspace{
				Report:    sub.Report,
				Artifacts: sub.Artifacts,
				Checks:    checksToMap(results),
			}
			workspaceSet = true
			return "workspace recorded", nil
		},
	}
	conv, err := e.Runner.RunAgent(ctx, AgentRequest{
		Name:     "orchestrator",
		System:   singleAgentSystem(req.Spec),
		Prompt:   req.Task.Prompt,
		Tools:    []llm.ToolSchema{submitWorkspaceSchema},
		Handlers: handlers,
		MaxSteps: e.MaxSteps,
	})
	if err != nil {
		return RunResult{}, err
	}
	if !workspaceSet {
		return RunResult{}, errors.New("mass: single agent never submitted a workspace")
	}
	result := RunResult{
		Workspace:  workspace,
		Checks:     map[string][]CheckResult{"single": results},
		Trajectory: Trajectory{ID: trajectoryID(req), Conversations: []Conversation{conv.Conversation}},
		Tokens:     conv.Conversation.Tokens,
	}
	result.Trajectory.Tokens = result.Tokens
	if required := RequiredFailures(flattenContracts(req.Spec), results); len(required) > 0 {
		result.ContractFailures = required
		return result, &ContractError{Role: "single", Failures: required}
	}
	return result, nil
}

func orchestratorSystem(spec WorkflowSpec) string {
	return "You are the orchestrator of a multi-agent team solving a research task. " +
		"Follow the appended team workflow: delegate to roles with " + CallSubagentToolName +
		" in hop order, honor every role's contract, and finish by calling " +
		SubmitWorkspaceToolName + " with the final report and artifacts."
}

func subagentSystem(spec WorkflowSpec, role Role) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are subagent %q on a research team.\n", role.Name)
	if strings.TrimSpace(role.Responsibility) != "" {
		fmt.Fprintf(&b, "Responsibility: %s\n", strings.TrimSpace(role.Responsibility))
	}
	fmt.Fprintf(&b, "Instruction: %s\n", strings.TrimSpace(role.Instruction))
	if len(role.Contracts) > 0 {
		b.WriteString("You MUST satisfy these contracts and report each outcome in your submit checks:\n")
		for _, check := range role.Contracts {
			fmt.Fprintf(&b, "- %s (%s): %s\n", check.Name, contractKind(check), check.Description)
		}
	}
	b.WriteString("Finish by calling " + SubmitToolName + " with checks for every contract.")
	return b.String()
}

func singleAgentSystem(spec WorkflowSpec) string {
	var b strings.Builder
	b.WriteString("You are a single agent solving a research task. Complete all of these responsibilities yourself:\n")
	for _, role := range spec.Roles {
		fmt.Fprintf(&b, "- %s: %s\n", role.Name, strings.TrimSpace(role.Instruction))
	}
	if contracts := flattenContracts(spec); len(contracts) > 0 {
		b.WriteString("Report every contract outcome in your submit_workspace checks:\n")
		for _, check := range contracts {
			fmt.Fprintf(&b, "- %s (%s): %s\n", check.Name, contractKind(check), check.Description)
		}
	}
	b.WriteString("Finish by calling " + SubmitWorkspaceToolName + ".")
	return b.String()
}

func contractKind(check ContractCheck) ContractKind {
	if check.Kind == "" {
		return ContractBool
	}
	return check.Kind
}

func flattenContracts(spec WorkflowSpec) []ContractCheck {
	var out []ContractCheck
	for _, role := range spec.Roles {
		out = append(out, role.Contracts...)
	}
	return out
}

func checksToMap(results []CheckResult) map[string]CheckResult {
	out := make(map[string]CheckResult, len(results))
	for _, result := range results {
		out[result.Name] = result
	}
	return out
}

func trajectoryID(req ExecuteRequest) string {
	hash, _ := WorkflowHash(req.Spec)
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d", req.Task.ID, hash, req.Seed)))
	return "traj-" + hex.EncodeToString(sum[:8])
}

func countTokens(messages []llm.Message) int {
	total := 0
	for _, msg := range messages {
		total += len(msg.Content)/4 + 1
		for _, call := range msg.ToolCalls {
			total += len(call.Args)/4 + 1
		}
	}
	return total
}

func joinDiagnostics(diags []Diagnostic) string {
	parts := make([]string, 0, len(diags))
	for _, diag := range diags {
		parts = append(parts, diagString(diag))
	}
	return strings.Join(parts, "; ")
}
