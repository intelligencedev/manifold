package skillstate

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func TestRenderShape(t *testing.T) {
	t.Parallel()

	spec := ctfSpec()
	state := NewState(map[string]any{"working_dir": "/ctf", "discovered_flags": []any{}})

	msgs := Render(spec, state, "ls: chal.bin", RunConfig{})

	require.Len(t, msgs, 2, "the prompt is always exactly the spec and the state/observation turn")
	require.Equal(t, "system", msgs[0].Role)
	require.Equal(t, "user", msgs[1].Role)

	require.Contains(t, msgs[0].Content, spec.Instructions)
	require.Contains(t, msgs[0].Content, "There is no conversation history")
	require.Contains(t, msgs[0].Content, "`working_dir` (string, required)")
	require.Contains(t, msgs[0].Content, "`cmd_summary` (string | null)")
	require.Contains(t, msgs[0].Content, "`bash` -- Run a shell command.")

	require.Contains(t, msgs[1].Content, "Skill Execution State:")
	require.Contains(t, msgs[1].Content, `{"discovered_flags":[],"working_dir":"/ctf"}`)
	require.Contains(t, msgs[1].Content, "Latest Observation:\nls: chal.bin")
}

// The paper's central claim: prompt size is bounded by the specification and
// state schema, not by how many steps have run.
func TestRenderSizeDoesNotGrowWithSteps(t *testing.T) {
	t.Parallel()

	spec := Spec{
		Instructions: "Manage the warehouse.",
		Schema:       Schema{"inventory": {Types: []string{TypeObject}}, "cursor": {Types: []string{TypeInteger}}},
	}
	state := NewState(map[string]any{"inventory": map[string]any{"s1": "box"}, "cursor": 0.0})

	var sizes []int
	for step := range 200 {
		// Each step overwrites the same keys, the way a bounded skill does.
		state = Apply(state, Patch{
			"inventory": map[string]any{"s1": fmt.Sprintf("item-%d", step)},
			"cursor":    float64(step),
		})
		observation := fmt.Sprintf("event %d: shelf s1 updated with a fairly wordy description", step)
		sizes = append(sizes, promptSize(Render(spec, state, observation, RunConfig{})))
	}

	first, last := sizes[0], sizes[len(sizes)-1]
	require.InDelta(t, first, last, 32,
		"prompt size after 200 steps (%d) must stay within a few bytes of the first (%d)", last, first)
}

func TestRenderTruncatesObservation(t *testing.T) {
	t.Parallel()

	msgs := Render(Spec{}, NewState(nil), strings.Repeat("x", 4096), RunConfig{MaxObservationBytes: 256})

	require.LessOrEqual(t, len(msgs[1].Content), 512)
	require.Contains(t, msgs[1].Content, "[observation truncated")
}

func TestRenderWithoutSchemaOrActions(t *testing.T) {
	t.Parallel()

	msgs := Render(Spec{Instructions: "Do the thing."}, NewState(nil), "go", RunConfig{})

	require.Contains(t, msgs[0].Content, "Do the thing.")
	require.NotContains(t, msgs[0].Content, "## State schema")
	require.NotContains(t, msgs[0].Content, "## Available actions")
	require.Contains(t, msgs[1].Content, "{}")
}

func promptSize(msgs []llm.Message) int {
	total := 0
	for _, msg := range msgs {
		total += len(msg.Content)
	}
	return total
}
