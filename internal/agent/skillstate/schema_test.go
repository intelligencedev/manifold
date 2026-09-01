package skillstate

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseSchema(t *testing.T) {
	t.Parallel()

	schema, err := ParseSchema(map[string]any{
		"inventory":   "object",
		"working_dir": map[string]any{"type": "string", "required": true, "description": "Current directory"},
		"last_error":  map[string]any{"type": []any{"string", "null"}},
		"open":        map[string]any{},
	})
	require.NoError(t, err)

	require.Equal(t, FieldSpec{Types: []string{TypeObject}}, schema["inventory"])
	require.Equal(t, FieldSpec{Types: []string{TypeString}, Required: true, Description: "Current directory"}, schema["working_dir"])
	require.Equal(t, FieldSpec{Types: []string{TypeString, TypeNull}}, schema["last_error"])
	require.Equal(t, FieldSpec{}, schema["open"])
	require.Equal(t, []string{"inventory", "last_error", "open", "working_dir"}, schema.Fields())
}

func TestParseSchemaErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  map[string]any
	}{
		{name: "unknown type", raw: map[string]any{"a": "widget"}},
		{name: "non-string type", raw: map[string]any{"a": map[string]any{"type": 42}}},
		{name: "empty field name", raw: map[string]any{"  ": "string"}},
		{name: "unsupported field shape", raw: map[string]any{"a": 7}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseSchema(tt.raw)
			require.Error(t, err)
		})
	}
}

func TestParseSchemaEmpty(t *testing.T) {
	t.Parallel()

	schema, err := ParseSchema(nil)
	require.NoError(t, err)
	require.Nil(t, schema)
}

func TestFieldSpecAccepts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		types []string
		value any
		want  bool
	}{
		{name: "no constraint accepts anything", types: nil, value: []any{1}, want: true},
		{name: "string matches", types: []string{TypeString}, value: "x", want: true},
		{name: "string rejects number", types: []string{TypeString}, value: 1.0, want: false},
		{name: "union accepts either", types: []string{TypeString, TypeNull}, value: nil, want: true},
		{name: "object matches map", types: []string{TypeObject}, value: map[string]any{}, want: true},
		{name: "object rejects array", types: []string{TypeObject}, value: []any{}, want: false},
		{name: "array matches slice", types: []string{TypeArray}, value: []any{"a"}, want: true},
		{name: "number accepts integral value", types: []string{TypeNumber}, value: 3.0, want: true},
		{name: "number accepts fractional value", types: []string{TypeNumber}, value: 3.5, want: true},
		{name: "integer accepts integral value", types: []string{TypeInteger}, value: 3.0, want: true},
		{name: "integer rejects fractional value", types: []string{TypeInteger}, value: 3.5, want: false},
		{name: "boolean matches", types: []string{TypeBoolean}, value: true, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, FieldSpec{Types: tt.types}.accepts(tt.value))
		})
	}
}

func TestHasErrors(t *testing.T) {
	t.Parallel()

	require.False(t, HasErrors(nil))
	require.False(t, HasErrors([]Diagnostic{{Severity: SeverityWarning}}))
	require.True(t, HasErrors([]Diagnostic{{Severity: SeverityWarning}, {Severity: SeverityError}}))
}

func TestDiagnosticString(t *testing.T) {
	t.Parallel()

	require.Equal(t, "[unknown_key] bad thing", Diagnostic{Code: CodeUnknownKey, Message: "bad thing"}.String())
	require.Equal(t, "[unknown_key] state_patch.a: bad thing",
		Diagnostic{Code: CodeUnknownKey, Path: "state_patch.a", Message: "bad thing"}.String())
}
