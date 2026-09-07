package skillstate

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

// ctfSpec mirrors the five-field InterCode CTF schema from the paper, which is
// reused unchanged across every task in that domain.
func ctfSpec() Spec {
	return Spec{
		SkillID:      "ctf",
		Instructions: "Solve the capture-the-flag challenge.",
		Schema: Schema{
			"discovered_flags":  {Types: []string{TypeArray}, Required: true},
			"tested_hypotheses": {Types: []string{TypeArray}},
			"active_files":      {Types: []string{TypeArray}},
			"working_dir":       {Types: []string{TypeString}, Required: true},
			"cmd_summary":       {Types: []string{TypeString, TypeNull}},
		},
		InitialState: map[string]any{
			"discovered_flags": []any{},
			"working_dir":      "/ctf",
		},
		Actions: []llm.ToolSchema{
			{Name: "bash", Description: "Run a shell command."},
			{Name: "submit", Description: "Submit a flag."},
		},
	}
}

func diagnosticCodes(diags []Diagnostic) []string {
	out := make([]string, 0, len(diags))
	for _, diag := range diags {
		out = append(out, diag.Code)
	}
	return out
}

func TestValidatePatchAcceptsValidDelta(t *testing.T) {
	t.Parallel()

	spec := ctfSpec()
	validator := NewValidator(spec, RunConfig{})
	state := NewState(spec.InitialState)

	result := validator.ValidatePatch(state, Patch{
		"working_dir":  "/ctf/rev",
		"active_files": []any{"chal.bin"},
	})

	require.True(t, result.Valid)
	require.Empty(t, result.Errors())
	require.Equal(t, "/ctf/rev", result.Next.Snapshot()["working_dir"])
	require.Equal(t, 1, result.Next.Version())
}

func TestValidatePatchRejections(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		state    map[string]any
		patch    Patch
		wantCode string
	}{
		{
			name:     "unknown key",
			state:    map[string]any{"working_dir": "/ctf", "discovered_flags": []any{}},
			patch:    Patch{"scratch_notes": "some prose"},
			wantCode: CodeUnknownKey,
		},
		{
			name:     "type mismatch",
			state:    map[string]any{"working_dir": "/ctf", "discovered_flags": []any{}},
			patch:    Patch{"discovered_flags": "flag{a}"},
			wantCode: CodeTypeMismatch,
		},
		{
			name:     "required key deleted",
			state:    map[string]any{"working_dir": "/ctf", "discovered_flags": []any{}},
			patch:    Patch{"working_dir": nil},
			wantCode: CodeRequiredKeyRemoved,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			validator := NewValidator(ctfSpec(), RunConfig{})
			state := NewState(tt.state)

			result := validator.ValidatePatch(state, tt.patch)

			require.False(t, result.Valid)
			require.Contains(t, diagnosticCodes(result.Errors()), tt.wantCode)
			require.Equal(t, tt.state, result.Next.Snapshot(), "rejected patch must leave state untouched")
			require.Equal(t, state.Version(), result.Next.Version())
		})
	}
}

func TestValidatePatchAllowsNullForNullableField(t *testing.T) {
	t.Parallel()

	validator := NewValidator(ctfSpec(), RunConfig{})
	state := NewState(map[string]any{"working_dir": "/ctf", "discovered_flags": []any{}, "cmd_summary": "ls"})

	result := validator.ValidatePatch(state, Patch{"cmd_summary": nil})

	require.True(t, result.Valid)
	require.NotContains(t, result.Next.Snapshot(), "cmd_summary")
}

// A nested patch into an existing object must be judged on the merged value,
// not on the delta, or every partial update would look like a type change.
func TestValidatePatchJudgesMergedValueForNestedObjects(t *testing.T) {
	t.Parallel()

	spec := Spec{Schema: Schema{"inventory": {Types: []string{TypeObject}, Required: true}}}
	validator := NewValidator(spec, RunConfig{})
	state := NewState(map[string]any{"inventory": map[string]any{"s1": "box", "s2": "crate"}})

	result := validator.ValidatePatch(state, Patch{"inventory": map[string]any{"s2": nil, "s3": "pallet"}})

	require.True(t, result.Valid)
	require.Equal(t, map[string]any{"s1": "box", "s3": "pallet"}, result.Next.Snapshot()["inventory"])
}

func TestValidatePatchSizeLimits(t *testing.T) {
	t.Parallel()

	t.Run("patch too large", func(t *testing.T) {
		t.Parallel()
		validator := NewValidator(Spec{}, RunConfig{MaxPatchBytes: 32})
		result := validator.ValidatePatch(NewState(nil), Patch{"notes": strings.Repeat("x", 128)})

		require.False(t, result.Valid)
		require.Contains(t, diagnosticCodes(result.Errors()), CodePatchTooLarge)
	})

	t.Run("state too large", func(t *testing.T) {
		t.Parallel()
		validator := NewValidator(Spec{}, RunConfig{MaxStateBytes: 64})
		state := NewState(map[string]any{"a": strings.Repeat("x", 40)})
		result := validator.ValidatePatch(state, Patch{"b": strings.Repeat("y", 40)})

		require.False(t, result.Valid)
		require.Contains(t, diagnosticCodes(result.Errors()), CodeStateTooLarge)
		require.Equal(t, state.Snapshot(), result.Next.Snapshot())
	})
}

// The paper's dominant open-weight failure is the model resending the whole
// document instead of a delta. Merge semantics stop it from losing data, so it
// is advisory by default and blocking in strict mode.
func TestValidatePatchFlagsFullStateResend(t *testing.T) {
	t.Parallel()

	state := NewState(map[string]any{"a": "1", "b": "2", "c": "3"})
	patch := Patch{"a": "1", "b": "2", "c": "9"}

	t.Run("warns by default", func(t *testing.T) {
		t.Parallel()
		result := NewValidator(Spec{}, RunConfig{ResendRatio: 0.6}).ValidatePatch(state, patch)

		require.True(t, result.Valid, "advisory diagnostics must not block the transition")
		require.Contains(t, diagnosticCodes(result.Diagnostics), CodeFullStateResend)
		require.Equal(t, "9", result.Next.Snapshot()["c"])
	})

	t.Run("blocks in strict mode", func(t *testing.T) {
		t.Parallel()
		result := NewValidator(Spec{}, RunConfig{ResendRatio: 0.6, Strict: true}).ValidatePatch(state, patch)

		require.False(t, result.Valid)
		require.Contains(t, diagnosticCodes(result.Errors()), CodeFullStateResend)
	})

	t.Run("ignores ordinary deltas", func(t *testing.T) {
		t.Parallel()
		result := NewValidator(Spec{}, RunConfig{}).ValidatePatch(state, Patch{"c": "9"})

		require.True(t, result.Valid)
		require.NotContains(t, diagnosticCodes(result.Diagnostics), CodeFullStateResend)
	})
}

func TestValidatePatchFlagsContainerReplacement(t *testing.T) {
	t.Parallel()

	state := NewState(map[string]any{"inventory": map[string]any{"s1": "box"}})

	result := NewValidator(Spec{}, RunConfig{}).ValidatePatch(state, Patch{"inventory": "empty"})
	require.True(t, result.Valid)
	require.Contains(t, diagnosticCodes(result.Diagnostics), CodeContainerReplaced)

	strict := NewValidator(Spec{}, RunConfig{Strict: true}).ValidatePatch(state, Patch{"inventory": "empty"})
	require.False(t, strict.Valid)
	require.Equal(t, state.Snapshot(), strict.Next.Snapshot())
}

func TestValidateStepChecksAction(t *testing.T) {
	t.Parallel()

	validator := NewValidator(ctfSpec(), RunConfig{})
	state := NewState(ctfSpec().InitialState)

	t.Run("known action passes", func(t *testing.T) {
		t.Parallel()
		result := validator.ValidateStep(state, Step{
			Patch:  Patch{"working_dir": "/ctf/pwn"},
			Action: &Action{Tool: "bash"},
		})
		require.True(t, result.Valid)
	})

	t.Run("unknown action is rejected and rolls back", func(t *testing.T) {
		t.Parallel()
		result := validator.ValidateStep(state, Step{
			Patch:  Patch{"working_dir": "/ctf/pwn"},
			Action: &Action{Tool: "rm_rf"},
		})
		require.False(t, result.Valid)
		require.Contains(t, diagnosticCodes(result.Errors()), CodeUnknownAction)
		require.Equal(t, state.Snapshot(), result.Next.Snapshot())
	})

	t.Run("no action is allowed when done", func(t *testing.T) {
		t.Parallel()
		result := validator.ValidateStep(state, Step{
			Patch: Patch{"discovered_flags": []any{"flag{x}"}},
			Done:  true, Result: "flag{x}",
		})
		require.True(t, result.Valid)
	})
}

func TestValidatorWithoutSchemaAcceptsAnyKeys(t *testing.T) {
	t.Parallel()

	validator := NewValidator(Spec{}, RunConfig{})
	result := validator.ValidatePatch(NewState(nil), Patch{"anything": map[string]any{"nested": true}})

	require.True(t, result.Valid)
	require.Equal(t, map[string]any{"anything": map[string]any{"nested": true}}, result.Next.Snapshot())
}

func TestValidateSortsErrorsFirst(t *testing.T) {
	t.Parallel()

	validator := NewValidator(ctfSpec(), RunConfig{})
	state := NewState(map[string]any{"working_dir": "/ctf", "discovered_flags": []any{}, "cmd_summary": map[string]any{"x": "1"}})

	result := validator.ValidatePatch(state, Patch{
		"cmd_summary":  "collapsed", // advisory: container replaced
		"bogus_field":  "nope",      // error: unknown key
		"active_files": []any{"a"},
	})

	require.False(t, result.Valid)
	require.Equal(t, SeverityError, result.Diagnostics[0].Severity)
}
