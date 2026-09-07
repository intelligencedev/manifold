package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/skillstate"
)

func writeRawSkill(t *testing.T, root, name, contents string) {
	t.Helper()
	path := filepath.Join(root, name, "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
}

func loadOne(t *testing.T, contents string) (Metadata, LoadOutcome) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	projectDir := t.TempDir()
	writeRawSkill(t, filepath.Join(projectDir, "skills"), "subject", contents)

	outcome := LoadFromDir(projectDir)
	if len(outcome.Skills) == 0 {
		return Metadata{}, outcome
	}
	return outcome.Skills[0], outcome
}

func TestParseExecutionStateBlock(t *testing.T) {
	got, outcome := loadOne(t, `---
name: warehouse
description: Track shelf occupancy over a long horizon.
execution:
  mode: state
  max_steps: 200
  max_retries_per_step: 5
  strict: true
  state_schema:
    inventory:
      type: object
      required: true
      description: Shelf identifier to item
    processed: integer
    last_error:
      type: [string, "null"]
  initial_state:
    inventory: {}
    processed: 0
---
# warehouse
Track the shelves.
`)
	require.Empty(t, outcome.Errors)
	require.NotNil(t, got.Execution)
	require.True(t, got.Execution.IsState())
	require.Equal(t, 200, got.Execution.MaxSteps)
	require.Equal(t, 5, got.Execution.MaxRetriesPerStep)
	require.True(t, got.Execution.Strict)

	require.Equal(t, skillstate.FieldSpec{
		Types:       []string{skillstate.TypeObject},
		Required:    true,
		Description: "Shelf identifier to item",
	}, got.Execution.Schema["inventory"])
	require.Equal(t, skillstate.FieldSpec{Types: []string{skillstate.TypeInteger}}, got.Execution.Schema["processed"])
	require.Equal(t, skillstate.FieldSpec{Types: []string{skillstate.TypeString, skillstate.TypeNull}}, got.Execution.Schema["last_error"])

	// YAML decodes integers as int; the seed is normalized to the JSON forms a
	// model patch will produce, so the two compare consistently.
	require.Equal(t, map[string]any{"inventory": map[string]any{}, "processed": float64(0)}, got.Execution.InitialState)
}

func TestParseExecutionAbsentBlockLeavesSkillInDefaultMode(t *testing.T) {
	got, outcome := loadOne(t, `---
name: plain
description: An ordinary instructions-only skill.
---
# plain
`)
	require.Empty(t, outcome.Errors)
	require.Nil(t, got.Execution)
	require.False(t, got.Execution.IsState(), "a nil execution spec is not state mode")
}

func TestParseExecutionRejectsMalformedBlocks(t *testing.T) {
	tests := []struct {
		name  string
		block string
		want  string
	}{
		{
			name:  "unknown mode",
			block: "execution:\n  mode: turbo\n",
			want:  "invalid execution.mode",
		},
		{
			name:  "negative max steps",
			block: "execution:\n  mode: state\n  max_steps: -1\n",
			want:  "invalid execution.max_steps",
		},
		{
			name:  "negative retries",
			block: "execution:\n  mode: state\n  max_retries_per_step: -2\n",
			want:  "invalid execution.max_retries_per_step",
		},
		{
			name:  "unknown schema type",
			block: "execution:\n  mode: state\n  state_schema:\n    a: widget\n",
			want:  "invalid execution.state_schema",
		},
		{
			name:  "seed key not in schema",
			block: "execution:\n  mode: state\n  state_schema:\n    a: string\n  initial_state:\n    b: 1\n",
			want:  "invalid execution.initial_state",
		},
		{
			name:  "seed value has the wrong type",
			block: "execution:\n  mode: state\n  state_schema:\n    a: string\n  initial_state:\n    a: 1\n",
			want:  "invalid execution.initial_state",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, outcome := loadOne(t, "---\nname: subject\ndescription: A skill under test.\n"+tt.block+"---\n# subject\n")

			require.Empty(t, outcome.Skills, "a malformed execution block must not load as a usable skill")
			require.Len(t, outcome.Errors, 1)
			require.Contains(t, outcome.Errors[0].Message, tt.want)
		})
	}
}

// A schema may declare required fields the seed does not supply: a later patch
// can still provide them, so this is not a load-time error.
func TestParseExecutionAllowsSeedMissingRequiredFields(t *testing.T) {
	got, outcome := loadOne(t, `---
name: subject
description: A skill under test.
execution:
  mode: state
  state_schema:
    working_dir:
      type: string
      required: true
---
# subject
`)
	require.Empty(t, outcome.Errors)
	require.NotNil(t, got.Execution)
	require.Empty(t, got.Execution.InitialState)
}

func TestParseExecutionModeIsCaseInsensitive(t *testing.T) {
	got, outcome := loadOne(t, "---\nname: subject\ndescription: A skill under test.\nexecution:\n  mode: \"  State  \"\n---\n# subject\n")

	require.Empty(t, outcome.Errors)
	require.True(t, got.Execution.IsState())
}
