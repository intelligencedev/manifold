package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestJSONSchemaForTypeCoversEveryPortType(t *testing.T) {
	t.Parallel()
	tests := []struct {
		port string
		want map[string]any
	}{
		{"text", map[string]any{"type": "string", "description": "d"}},
		{"file", map[string]any{"type": "string", "description": "d"}},
		{"number", map[string]any{"type": "number", "description": "d"}},
		{"boolean", map[string]any{"type": "boolean", "description": "d"}},
		{"json", map[string]any{"type": "object", "description": "d"}},
		{"T", map[string]any{"type": "object", "description": "d"}},
		{" text ", map[string]any{"type": "string", "description": "d"}},
		{"list<number>", map[string]any{"type": "array", "description": "d", "items": map[string]any{"type": "number", "description": ""}}},
		{"list<json>", map[string]any{"type": "array", "description": "d", "items": map[string]any{"type": "object", "description": ""}}},
		// Unknown or malformed types keep only the description, so a bad
		// manifest never produces a schema that claims a wrong type.
		{"list<list<text>>", map[string]any{"description": "d"}},
		{"list<text", map[string]any{"description": "d"}},
		{"integer", map[string]any{"description": "d"}},
		{"", map[string]any{"description": "d"}},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.want, JSONSchemaForType(tc.port, "d"), tc.port)
	}
}
