package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const committedSchemaPath = "../../../docs/studio/schema/project.v1.json"

// TestSchemaIsCommitted is the anti-drift guard. The schema, the Go types and
// the TypeScript mirror are three views of one wire format; a stale committed
// schema is the one that rots silently, so a type change that was not
// regenerated fails here rather than shipping.
func TestSchemaIsCommitted(t *testing.T) {
	t.Parallel()

	generated, err := JSONSchema()
	require.NoError(t, err)

	committed, err := os.ReadFile(filepath.Clean(committedSchemaPath))
	require.NoError(t, err, "run: go run ./cmd/studioschema")
	require.Equal(t, string(generated), string(committed),
		"committed schema is stale; run: go run ./cmd/studioschema")
}

func TestSchemaShape(t *testing.T) {
	t.Parallel()

	data, err := JSONSchema()
	require.NoError(t, err)

	var schema map[string]any
	require.NoError(t, json.Unmarshal(data, &schema))

	defs, ok := schema["$defs"].(map[string]any)
	require.True(t, ok)
	for _, name := range []string{"Track", "GraphNode", "GraphEdge", "Clip", "Note", "AssetRef", "AutomationLane"} {
		require.Contains(t, defs, name)
	}

	props, ok := schema["properties"].(map[string]any)
	require.True(t, ok)
	for _, key := range []string{"schema", "id", "name", "settings", "tempo_map", "tracks", "graph", "arrangement"} {
		require.Contains(t, props, key)
	}

	// omitempty fields must not be required, or a valid minimal document would
	// fail schema validation while passing Validate.
	required, _ := schema["required"].([]any)
	for _, r := range required {
		require.NotEqual(t, "canvas_note", r)
	}
}

// TestEveryStringEnumIsDocumented keeps enumValues honest: a new named string
// type added to the document without an entry there would silently render as a
// bare "string" in the schema, losing the valid values.
func TestEveryStringEnumIsDocumented(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	var walk func(reflect.Type)
	walk = func(typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice:
			walk(typ.Elem())
		case reflect.Map:
			walk(typ.Elem())
		case reflect.Struct:
			if seen[typ.Name()] {
				return
			}
			seen[typ.Name()] = true
			for i := 0; i < typ.NumField(); i++ {
				walk(typ.Field(i).Type)
			}
		case reflect.String:
			// A named string type in the model package is an enum by
			// convention; the plain `string` builtin has an empty name.
			if typ.Name() != "" && typ.Name() != "string" && typ.PkgPath() != "" {
				require.NotEmpty(t, enumValues(typ),
					"named string type %q has no enumValues entry; add one so the schema documents its values", typ.Name())
			}
		}
	}
	walk(reflect.TypeOf(Project{}))

	require.True(t, strings.Contains(string(mustSchema(t)), "\"enum\""), "schema should carry enums")
}

func mustSchema(t *testing.T) []byte {
	t.Helper()
	data, err := JSONSchema()
	require.NoError(t, err)
	return data
}
