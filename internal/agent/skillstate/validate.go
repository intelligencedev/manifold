package skillstate

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// Result is the outcome of validating one proposed transition. Next holds the
// merged state when Valid is true and the unchanged input state otherwise, so a
// caller that assigns Next unconditionally still gets rollback semantics.
type Result struct {
	Valid       bool
	Next        State
	Diagnostics []Diagnostic
}

// Errors returns only the blocking diagnostics.
func (r Result) Errors() []Diagnostic {
	out := make([]Diagnostic, 0, len(r.Diagnostics))
	for _, diag := range r.Diagnostics {
		if diag.Severity == SeverityError {
			out = append(out, diag)
		}
	}
	return out
}

// Validator checks proposed state transitions against a specification. It owns
// the merge so that a rejected patch is never applied: schema ownership lives
// in the runtime, not the model.
type Validator struct {
	schema  Schema
	actions map[string]struct{}
	cfg     RunConfig
}

// NewValidator builds a validator for a specification and run configuration.
func NewValidator(spec Spec, cfg RunConfig) *Validator {
	actions := make(map[string]struct{}, len(spec.Actions))
	for _, action := range spec.Actions {
		name := strings.TrimSpace(action.Name)
		if name == "" {
			continue
		}
		actions[name] = struct{}{}
	}
	return &Validator{
		schema:  spec.Schema,
		actions: actions,
		cfg:     normalizeRunConfig(cfg),
	}
}

// ValidatePatch checks a patch against the current state and, when it passes,
// returns the merged successor state.
func (v *Validator) ValidatePatch(cur State, patch Patch) Result {
	var diags []Diagnostic

	if size := len(mustMarshal(patch)); size > v.cfg.MaxPatchBytes {
		diags = append(diags, Diagnostic{
			Severity: SeverityError,
			Code:     CodePatchTooLarge,
			Message:  fmt.Sprintf("patch is %d bytes, limit is %d; write less per step or store a summary instead", size, v.cfg.MaxPatchBytes),
		})
	}

	diags = append(diags, v.checkKeys(cur, patch)...)
	diags = append(diags, v.advisories(cur, patch)...)

	next := Apply(cur, patch)
	diags = append(diags, v.checkRequired(next)...)

	if size := len(next.Bytes()); size > v.cfg.MaxStateBytes {
		diags = append(diags, Diagnostic{
			Severity: SeverityError,
			Code:     CodeStateTooLarge,
			Message:  fmt.Sprintf("state would be %d bytes, limit is %d; delete keys you no longer need by setting them to null", size, v.cfg.MaxStateBytes),
		})
	}

	sortDiagnostics(diags)
	if HasErrors(diags) {
		return Result{Valid: false, Next: cur, Diagnostics: diags}
	}
	return Result{Valid: true, Next: next, Diagnostics: diags}
}

// ValidateStep checks a decoded step: the patch plus the action it selects.
func (v *Validator) ValidateStep(cur State, step Step) Result {
	result := v.ValidatePatch(cur, step.Patch)
	if step.Action == nil || len(v.actions) == 0 {
		return result
	}
	name := strings.TrimSpace(step.Action.Tool)
	if _, ok := v.actions[name]; ok {
		return result
	}
	result.Diagnostics = append(result.Diagnostics, Diagnostic{
		Severity: SeverityError,
		Code:     CodeUnknownAction,
		Path:     "action.tool",
		Message:  fmt.Sprintf("%q is not an available action; choose one of: %s", name, strings.Join(v.actionNames(), ", ")),
	})
	sortDiagnostics(result.Diagnostics)
	result.Valid = false
	result.Next = cur
	return result
}

// checkKeys rejects keys the schema does not declare and values whose type it
// forbids. A null is always type-valid: it means deletion, which checkRequired
// polices separately.
func (v *Validator) checkKeys(cur State, patch Patch) []Diagnostic {
	if len(v.schema) == 0 {
		return nil
	}
	var diags []Diagnostic
	for _, key := range sortedKeys(patch) {
		spec, ok := v.schema[key]
		if !ok {
			diags = append(diags, Diagnostic{
				Severity: SeverityError,
				Code:     CodeUnknownKey,
				Path:     "state_patch." + key,
				Message:  fmt.Sprintf("%q is not declared in the state schema; declared fields are: %s", key, strings.Join(v.schema.Fields(), ", ")),
			})
			continue
		}
		value := patch[key]
		if value == nil {
			continue
		}
		// A patch that merges an object into an existing object never replaces
		// the field wholesale, so judge the merged value rather than the delta.
		effective := value
		if sub, ok := value.(map[string]any); ok {
			if existing, ok := cur.data[key].(map[string]any); ok {
				effective = mergeMap(existing, sub)
			}
		}
		if !spec.accepts(effective) {
			diags = append(diags, Diagnostic{
				Severity: SeverityError,
				Code:     CodeTypeMismatch,
				Path:     "state_patch." + key,
				Message:  fmt.Sprintf("expected %s, got %s", strings.Join(spec.Types, " or "), jsonTypeOf(effective)),
			})
		}
	}
	return diags
}

// checkRequired catches the paper's dominant failure mode from the other side:
// a patch that deletes a field the skill depends on.
func (v *Validator) checkRequired(next State) []Diagnostic {
	if len(v.schema) == 0 {
		return nil
	}
	var diags []Diagnostic
	for _, key := range v.schema.Fields() {
		if !v.schema[key].Required {
			continue
		}
		if _, ok := next.data[key]; ok {
			continue
		}
		diags = append(diags, Diagnostic{
			Severity: SeverityError,
			Code:     CodeRequiredKeyRemoved,
			Path:     "state_patch." + key,
			Message:  fmt.Sprintf("%q is required and cannot be deleted", key),
		})
	}
	return diags
}

// advisories flag patches that look like the model resent the whole document
// instead of a delta, or collapsed a container into a scalar. Merge semantics
// already stop either from silently dropping data, so these are warnings unless
// the run is strict.
func (v *Validator) advisories(cur State, patch Patch) []Diagnostic {
	severity := SeverityWarning
	if v.cfg.Strict {
		severity = SeverityError
	}
	var diags []Diagnostic
	if diag, ok := v.checkResend(cur, patch); ok {
		diag.Severity = severity
		diags = append(diags, diag)
	}
	for _, key := range sortedKeys(patch) {
		value := patch[key]
		if value == nil {
			continue
		}
		existing, ok := cur.data[key]
		if !ok {
			continue
		}
		if !isContainer(existing) || isContainer(value) {
			continue
		}
		diags = append(diags, Diagnostic{
			Severity: severity,
			Code:     CodeContainerReplaced,
			Path:     "state_patch." + key,
			Message: fmt.Sprintf("replaces a %s with a %s, discarding its contents; set nested keys to null if you meant to remove entries",
				jsonTypeOf(existing), jsonTypeOf(value)),
		})
	}
	return diags
}

func (v *Validator) checkResend(cur State, patch Patch) (Diagnostic, bool) {
	if len(patch) < minResendKeys || len(cur.data) == 0 || len(patch) < len(cur.data) {
		return Diagnostic{}, false
	}
	unchanged := 0
	for key, value := range patch {
		existing, ok := cur.data[key]
		if ok && reflect.DeepEqual(existing, value) {
			unchanged++
		}
	}
	ratio := float64(unchanged) / float64(len(patch))
	if ratio < v.cfg.ResendRatio {
		return Diagnostic{}, false
	}
	return Diagnostic{
		Code: CodeFullStateResend,
		Path: "state_patch",
		Message: fmt.Sprintf("%d of %d keys repeat the current state unchanged; send only the keys that change",
			unchanged, len(patch)),
	}, true
}

func (v *Validator) actionNames() []string {
	out := make([]string, 0, len(v.actions))
	for name := range v.actions {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func isContainer(value any) bool {
	switch value.(type) {
	case map[string]any, []any:
		return true
	default:
		return false
	}
}

func sortedKeys(patch Patch) []string {
	out := make([]string, 0, len(patch))
	for key := range patch {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// sortDiagnostics puts blocking diagnostics first so retry feedback leads with
// what the model must fix.
func sortDiagnostics(diags []Diagnostic) {
	slices.SortStableFunc(diags, func(a, b Diagnostic) int {
		if a.Severity != b.Severity {
			if a.Severity == SeverityError {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
}

func mustMarshal(patch Patch) []byte {
	if len(patch) == 0 {
		return []byte("{}")
	}
	return State{data: patch}.Bytes()
}
