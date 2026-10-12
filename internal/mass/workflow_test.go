package mass

import (
	"strings"
	"testing"
)

func TestRenderAndStripWorkflowRoundTrip(t *testing.T) {
	spec := fixtureWorkflow()
	prompt := RenderWorkflowText(spec, "Analyze the widget data.")
	if !strings.Contains(prompt, "Analyze the widget data.") {
		t.Error("task prompt missing from render")
	}
	if !strings.Contains(prompt, "Role: analyst") || !strings.Contains(prompt, "Contract: has_summary") {
		t.Error("roles/contracts missing from render")
	}
	if !strings.Contains(prompt, "1. orchestrator -> analyst") {
		t.Error("hop schedule missing from render")
	}

	stripped := StripWorkflow(prompt)
	if strings.Contains(stripped, WorkflowBeginMarker) || strings.Contains(stripped, "Role: analyst") {
		t.Errorf("workflow text not stripped: %q", stripped)
	}
	if !strings.Contains(stripped, "Analyze the widget data.") {
		t.Error("stripping removed the task prompt")
	}
}

func TestStripWorkflowNoMarkerIsIdentity(t *testing.T) {
	const prompt = "just a task"
	if got := StripWorkflow(prompt); got != prompt {
		t.Errorf("StripWorkflow(%q) = %q", prompt, got)
	}
}

func TestWorkflowHashStableAndDistinct(t *testing.T) {
	a, err := WorkflowHash(fixtureWorkflow())
	if err != nil {
		t.Fatal(err)
	}
	b, err := WorkflowHash(fixtureWorkflow())
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Error("hash not stable across identical specs")
	}
	modified := fixtureWorkflow()
	modified.Roles[0].Instruction = "changed"
	c, _ := WorkflowHash(modified)
	if c == a {
		t.Error("hash did not change with spec content")
	}
}

func TestValidateWorkflow(t *testing.T) {
	if diags := ValidateWorkflow(fixtureWorkflow()); HasErrors(diags) {
		t.Errorf("fixture workflow should validate, got %v", diags)
	}

	empty := WorkflowSpec{}
	diags := ValidateWorkflow(empty)
	if !HasErrors(diags) {
		t.Error("empty workflow must be rejected")
	}

	bad := fixtureWorkflow()
	bad.Hops[0].To = "ghost"
	diags = ValidateWorkflow(bad)
	if !HasErrors(diags) {
		t.Error("hop to unknown role must be rejected")
	}

	dup := fixtureWorkflow()
	dup.Roles = append(dup.Roles, dup.Roles[0])
	if !HasErrors(ValidateWorkflow(dup)) {
		t.Error("duplicate role must be rejected")
	}
}

func TestCanonicalJSONDeterministic(t *testing.T) {
	a, err := CanonicalJSON(fixtureWorkflow())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := CanonicalJSON(fixtureWorkflow())
	if string(a) != string(b) {
		t.Error("canonical JSON not deterministic")
	}
}

func TestExpectedHopSequence(t *testing.T) {
	got := ExpectedHopSequence(fixtureWorkflow())
	want := []string{"analyst", "reviewer"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("ExpectedHopSequence = %v, want %v", got, want)
	}
}

func TestStepSamplingDecay(t *testing.T) {
	cfg := SearchConfig{InitialTemperature: 1.0, StepDecay: 0.5}
	if got := StepSampling(cfg, 0).Temperature; got != 1.0 {
		t.Errorf("iteration 0 temperature = %v", got)
	}
	if got := StepSampling(cfg, 2).Temperature; got != 0.25 {
		t.Errorf("iteration 2 temperature = %v", got)
	}
	// Floor at 0.1.
	if got := StepSampling(cfg, 20).Temperature; got != 0.1 {
		t.Errorf("floored temperature = %v", got)
	}
}

func TestHopViolations(t *testing.T) {
	violations := HopViolations([]string{"analyst", "reviewer"}, []string{"reviewer", "analyst"})
	if len(violations) != 2 {
		t.Errorf("violations = %v, want 2 divergences", violations)
	}
	if none := HopViolations([]string{"a"}, []string{"a"}); len(none) != 0 {
		t.Errorf("matching order reported violations: %v", none)
	}
	if missing := HopViolations([]string{"a", "b"}, []string{"a"}); len(missing) != 1 {
		t.Errorf("missing hop not reported: %v", missing)
	}
}
