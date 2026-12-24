package memory

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestModelEditsAndUserDelete(t *testing.T) {
	t.Parallel()
	run := func() *StructuredFeedback {
		return &StructuredFeedback{Type: "completed_unverified", AssessmentVersion: 1, Source: OutcomeSource{ProjectID: "p"}}
	}
	checked := run()
	checked.Checks = []CheckEvidence{{Tool: "code_qa_run", Passed: true}}
	disputed := run()
	disputed.UserObservation = "user_disputed"

	tests := []struct {
		name     string
		feedback *StructuredFeedback
		project  string
		editable bool
	}{
		{name: "ordinary run", feedback: run(), project: "p", editable: true},
		{name: "another project", feedback: run(), project: "other"},
		{name: "has checks", feedback: checked, project: "p"},
		{name: "user feedback", feedback: disputed, project: "p"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			owner := NewEvolvingMemory(EvolvingMemoryConfig{SessionID: "first"})
			defer owner.Close()
			require.NoError(t, owner.EvolveEnhanced(WithEntryID(context.Background(), "a"), "in", "out", "f", tt.feedback, nil, ""))
			// Edits and deletes come from a different chat.
			other := owner.NewSession(0, "second")
			ctx := WithMemoryProject(context.Background(), tt.project)

			require.NoError(t, other.ApplyEdits(ctx, []MemoryEditOp{{Type: "PRUNE", IDs: []string{"a"}}}))
			require.Equal(t, tt.editable, len(owner.ExportMemories()) == 0)

			removed, err := other.Delete(context.Background(), []string{"a"})
			require.NoError(t, err)
			require.Equal(t, !tt.editable, removed == 1)
			require.Empty(t, owner.ExportMemories())
		})
	}
}

func TestDeleteIsLimitedToTheUser(t *testing.T) {
	t.Parallel()
	owner := NewEvolvingMemory(EvolvingMemoryConfig{UserID: 1})
	defer owner.Close()
	require.NoError(t, owner.EvolveEnhanced(WithEntryID(context.Background(), "a"), "in", "out", "f", nil, nil, ""))
	removed, err := owner.NewSession(2, "theirs").Delete(context.Background(), []string{"a"})
	require.NoError(t, err)
	require.Zero(t, removed)
	require.Len(t, owner.ExportMemories(), 1)
}
