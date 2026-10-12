package mass

import (
	"fmt"
	"strings"

	"manifold/internal/agent/harness"
)

// Terminal tool names. Every subagent must call SubmitToolName to return its
// artifacts and contract checks; the orchestrator finishes with
// SubmitWorkspaceToolName and drives the team through CallSubagentToolName.
const (
	SubmitToolName          = "submit"
	SubmitWorkspaceToolName = "submit_workspace"
	CallSubagentToolName    = "call_subagent"
)

// CompileContracts maps one role's contract checks onto a Forge harness run
// config: submission is a required terminal step, so the harness guarantees the
// evidence channel the paper's contracts promise in prose.
func CompileContracts(spec WorkflowSpec, role string) harness.RunConfig {
	cfg := harness.RunConfig{
		Mode:              harness.ModeWorkflow,
		RescueEnabled:     true,
		MaxRetriesPerStep: 3,
		MaxToolErrors:     2,
		Workflow: harness.WorkflowConfig{
			RequiredSteps: []string{SubmitToolName},
			TerminalTools: []string{SubmitToolName},
		},
	}
	for _, r := range spec.Roles {
		if r.Name != role {
			continue
		}
		for _, check := range r.Contracts {
			// A contract check becomes a required step name the submission must
			// cover; EvaluateSubmission below is the actual enforcement point.
			cfg.Workflow.RequiredSteps = append(cfg.Workflow.RequiredSteps, "contract:"+check.Name)
		}
	}
	return cfg
}

// Submission is what a subagent (or the orchestrator) returns through its
// terminal tool. Checks carries contract outcomes keyed by contract name;
// Artifacts lists workspace files it produced.
type Submission struct {
	Artifacts []string       `json:"artifacts,omitempty"`
	Checks    map[string]any `json:"checks,omitempty"`
	Report    string         `json:"report,omitempty"`
}

// EvaluateSubmission scores a submission against a role's contract checks.
// bool contracts must be explicitly true; json contracts must return a
// non-empty value; file contracts must name an artifact that exists in the
// submission.
func EvaluateSubmission(checks []ContractCheck, sub Submission) []CheckResult {
	results := make([]CheckResult, 0, len(checks))
	for _, check := range checks {
		results = append(results, evaluateOne(check, sub))
	}
	return results
}

func evaluateOne(check ContractCheck, sub Submission) CheckResult {
	value, present := sub.Checks[check.Name]
	kind := check.Kind
	if kind == "" {
		kind = ContractBool
	}
	switch kind {
	case ContractBool:
		flag, ok := value.(bool)
		if !ok || !flag {
			detail := "contract requires an explicit true"
			if present {
				detail = fmt.Sprintf("got %v", value)
			}
			return CheckResult{Name: check.Name, Passed: false, Detail: detail}
		}
		return CheckResult{Name: check.Name, Passed: true}
	case ContractJSON:
		switch typed := value.(type) {
		case string:
			if strings.TrimSpace(typed) == "" {
				return CheckResult{Name: check.Name, Passed: false, Detail: "empty string"}
			}
		case nil:
			return CheckResult{Name: check.Name, Passed: false, Detail: "missing"}
		}
		return CheckResult{Name: check.Name, Passed: true}
	case ContractFile:
		name, _ := value.(string)
		name = strings.TrimSpace(name)
		if name == "" {
			name = check.Name
		}
		for _, artifact := range sub.Artifacts {
			if artifact == name {
				return CheckResult{Name: check.Name, Passed: true}
			}
		}
		return CheckResult{Name: check.Name, Passed: false, Detail: fmt.Sprintf("artifact %q not in submission", name)}
	default:
		return CheckResult{Name: check.Name, Passed: false, Detail: fmt.Sprintf("unknown contract kind %q", check.Kind)}
	}
}

// RequiredFailures lists required contract names that did not pass. A non-empty
// result is a hard enforcement failure for the run.
func RequiredFailures(checks []ContractCheck, results []CheckResult) []string {
	byName := map[string]CheckResult{}
	for _, result := range results {
		byName[result.Name] = result
	}
	var failed []string
	for _, check := range checks {
		if !check.Required {
			continue
		}
		if result, ok := byName[check.Name]; !ok || !result.Passed {
			failed = append(failed, check.Name)
		}
	}
	return failed
}

// HopViolations compares the actual role-call order against the expected hop
// sequence. It reports divergences; cyclic revisits are expected to match
// exactly since the optimizer writes the schedule.
func HopViolations(expected, actual []string) []string {
	var violations []string
	for i := 0; i < len(expected) && i < len(actual); i++ {
		if expected[i] != actual[i] {
			violations = append(violations,
				fmt.Sprintf("hop %d: expected call to %q, got %q", i+1, expected[i], actual[i]))
		}
	}
	if len(actual) < len(expected) {
		for i := len(actual); i < len(expected); i++ {
			violations = append(violations,
				fmt.Sprintf("hop %d: expected call to %q was never made", i+1, expected[i]))
		}
	}
	if len(actual) > len(expected) {
		violations = append(violations,
			fmt.Sprintf("%d extra call(s) beyond the hop schedule", len(actual)-len(expected)))
	}
	return violations
}
