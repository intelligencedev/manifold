package skillstate

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Severity marks whether a diagnostic blocks a patch.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Diagnostic codes emitted by the validator.
const (
	CodePatchNotObject     = "patch_not_object"
	CodeUnknownKey         = "unknown_key"
	CodeTypeMismatch       = "type_mismatch"
	CodeRequiredKeyRemoved = "required_key_removed"
	CodePatchTooLarge      = "patch_too_large"
	CodeStateTooLarge      = "state_too_large"
	CodeFullStateResend    = "full_state_resend"
	CodeContainerReplaced  = "container_replaced"
	CodeMalformedStep      = "malformed_step"
	CodeUnknownAction      = "unknown_action"
)

// Diagnostic reports one problem with a proposed state transition.
type Diagnostic struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Path     string   `json:"path,omitempty"`
}

func (d Diagnostic) String() string {
	if d.Path == "" {
		return fmt.Sprintf("[%s] %s", d.Code, d.Message)
	}
	return fmt.Sprintf("[%s] %s: %s", d.Code, d.Path, d.Message)
}

// HasErrors reports whether any diagnostic blocks the transition.
func HasErrors(diags []Diagnostic) bool {
	for _, diag := range diags {
		if diag.Severity == SeverityError {
			return true
		}
	}
	return false
}

// JSON type names accepted in a field specification.
const (
	TypeString  = "string"
	TypeNumber  = "number"
	TypeInteger = "integer"
	TypeBoolean = "boolean"
	TypeObject  = "object"
	TypeArray   = "array"
	TypeNull    = "null"
)

// Schema declares the top-level shape of the execution state. Schemas are
// authored once per domain, not per task, and stay deliberately small.
type Schema map[string]FieldSpec

// FieldSpec constrains one top-level state field.
type FieldSpec struct {
	// Types lists the JSON types the field accepts. Empty accepts anything.
	Types []string
	// Required fields may not be deleted by a patch.
	Required bool
	// Description is rendered into the prompt so the model knows the field's role.
	Description string
}

// Fields returns the schema's field names in sorted order.
func (s Schema) Fields() []string {
	return slices.Sorted(maps.Keys(s))
}

// Validate checks a complete state document against the schema, reporting
// undeclared keys and type mismatches. Required fields are deliberately not
// enforced here: this validates seeds and snapshots, which a later patch may
// still complete.
func (s Schema) Validate(document map[string]any) []Diagnostic {
	if len(s) == 0 {
		return nil
	}
	var diags []Diagnostic
	for _, key := range slices.Sorted(maps.Keys(document)) {
		spec, ok := s[key]
		if !ok {
			diags = append(diags, Diagnostic{
				Severity: SeverityError,
				Code:     CodeUnknownKey,
				Path:     key,
				Message:  fmt.Sprintf("%q is not declared in the state schema; declared fields are: %s", key, strings.Join(s.Fields(), ", ")),
			})
			continue
		}
		if value := document[key]; !spec.accepts(value) {
			diags = append(diags, Diagnostic{
				Severity: SeverityError,
				Code:     CodeTypeMismatch,
				Path:     key,
				Message:  fmt.Sprintf("expected %s, got %s", strings.Join(spec.Types, " or "), jsonTypeOf(value)),
			})
		}
	}
	return diags
}

// ParseSchema builds a Schema from decoded configuration, accepting either the
// shorthand form (field: "object") or the expanded form
// (field: {type: [string, "null"], required: true, description: "..."}).
func ParseSchema(raw map[string]any) (Schema, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(Schema, len(raw))
	for name, value := range raw {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, fmt.Errorf("state schema has an empty field name")
		}
		spec, err := parseFieldSpec(name, value)
		if err != nil {
			return nil, err
		}
		out[name] = spec
	}
	return out, nil
}

func parseFieldSpec(name string, value any) (FieldSpec, error) {
	switch typed := value.(type) {
	case string:
		types, err := normalizeTypes(name, []any{typed})
		if err != nil {
			return FieldSpec{}, err
		}
		return FieldSpec{Types: types}, nil
	case map[string]any:
		spec := FieldSpec{}
		if raw, ok := typed["type"]; ok {
			list, ok := raw.([]any)
			if !ok {
				list = []any{raw}
			}
			types, err := normalizeTypes(name, list)
			if err != nil {
				return FieldSpec{}, err
			}
			spec.Types = types
		}
		if required, ok := typed["required"].(bool); ok {
			spec.Required = required
		}
		if description, ok := typed["description"].(string); ok {
			spec.Description = strings.TrimSpace(description)
		}
		return spec, nil
	default:
		return FieldSpec{}, fmt.Errorf("state schema field %q must be a type name or an object, got %T", name, value)
	}
}

func normalizeTypes(field string, raw []any) ([]string, error) {
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		name, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("state schema field %q has a non-string type %T", field, item)
		}
		name = strings.ToLower(strings.TrimSpace(name))
		switch name {
		case TypeString, TypeNumber, TypeInteger, TypeBoolean, TypeObject, TypeArray, TypeNull:
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		default:
			return nil, fmt.Errorf("state schema field %q has unknown type %q", field, name)
		}
	}
	return out, nil
}

// accepts reports whether value satisfies the field specification.
func (f FieldSpec) accepts(value any) bool {
	if len(f.Types) == 0 {
		return true
	}
	actual := jsonTypeOf(value)
	for _, want := range f.Types {
		if want == actual {
			return true
		}
		// Every integer is a valid number; JSON decodes both as float64, so an
		// integral value also satisfies an "integer" field.
		if want == TypeNumber && actual == TypeInteger {
			return true
		}
		if want == TypeInteger && actual == TypeNumber {
			return false
		}
	}
	return false
}

func jsonTypeOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return TypeNull
	case bool:
		return TypeBoolean
	case string:
		return TypeString
	case map[string]any:
		return TypeObject
	case []any:
		return TypeArray
	case float64:
		if typed == float64(int64(typed)) {
			return TypeInteger
		}
		return TypeNumber
	case float32:
		return TypeNumber
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return TypeInteger
	default:
		return fmt.Sprintf("%T", value)
	}
}
