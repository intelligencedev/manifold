package agent

import (
	"context"
	"manifold/internal/agent/memory"
	"manifold/internal/llm"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestObservedChecksStayBoundToCallAndClaim(t *testing.T) {
	ctx := context.WithValue(t.Context(), checkLogKey{}, &runCheckLog{})
	call := llm.ToolCall{ID: "cli-1", Name: "run_cli", Args: []byte(`{"command":"go","args":["test","./..."]}`)}
	payload := []byte(`{"ok":true,"exit_code":0}`)
	recordToolChecks(ctx, "atlas", call, payload)
	recordToolChecks(ctx, "atlas", call, payload)
	call.ID = "cli-2"
	call.Args = []byte(`{"command":"echo","args":["passed"]}`)
	recordToolChecks(ctx, "atlas", call, payload)
	call.ID = "qa-1"
	call.Name = "code_qa_run"
	recordToolChecks(ctx, "atlas", call, []byte(`{"status":"completed","gates":[{"name":"build","ref":"abc","ok":true,"skipped":true},{"name":"test","ref":"abc","ok":false}]}`))
	checks := runChecks(ctx)
	require.Len(t, checks, 2)
	require.True(t, checks[0].Passed)
	require.Equal(t, "atlas", checks[0].Project)
	require.Equal(t, "cli-1", checks[0].CallID)
	require.Len(t, checks[0].Digest, 64)
	require.False(t, checks[1].Passed)
	require.Equal(t, "abc", checks[1].Ref)
	require.Empty(t, runChecks(t.Context()))
	_, assessment := deriveMemoryFeedback("Everything is fixed", nil)
	require.False(t, assessment.Correct)
}

func TestRunEpisodeSavesSameCheckInBothMemories(t *testing.T) {
	ctx := context.WithValue(t.Context(), checkLogKey{}, &runCheckLog{})
	call := llm.ToolCall{ID: "call-4", Name: "code_qa_run"}
	recordToolChecks(ctx, "birch", call, []byte(`{"status":"completed","gates":[{"name":"go_build","ok":true,"ref":"test-ref"}]}`))
	store := &recordingMemoryStore{saveCh: make(chan []*memory.MemoryEntry, 1)}
	b := &recordingBeliefStore{}
	em := memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{Store: store, LLM: &memoryTestProvider{chatResponse: "Built the app"}})
	e := &Engine{UserID: 1, SessionID: "s", ObjectiveID: "build", ProjectID: "birch", BeliefStore: b, EvolvingMemory: em}
	e.recordMemoryEpisode(ctx, runEpisodeRecord{userInput: "Build it", final: "It works on all platforms", startedAt: time.Now()})
	select {
	case saved := <-store.saveCh:
		require.Len(t, saved, 1)
		f := saved[0].StructuredFeedback
		require.Len(t, f.Checks, 1)
		require.True(t, f.Checks[0].Passed)
		require.False(t, f.Correct)
		require.Equal(t, f.Checks, b.episode.Metadata["checks"])
		require.Equal(t, "observed_checks", b.episode.OutcomeSignal)
	case <-time.After(2 * time.Second):
		t.Fatal("missing persisted evidence")
	}
}

func TestVerificationUsesPassagesPresentAfterBudgeting(t *testing.T) {
	var rendered []memory.RenderedPassage
	e := Engine{OnRenderedEvidence: func(passages []memory.RenderedPassage) { rendered = passages }, evidenceMessage: "retained excerpt\nclipped excerpt", memoryCandidates: []memory.RenderedPassage{{ID: "a", Text: "retained excerpt", End: len("retained excerpt")}, {ID: "b", Text: "clipped excerpt", End: len("retained excerpt\nclipped excerpt")}}}
	e.emitLLMRequest(t.Context(), []llm.Message{{Role: "user", Content: "clipped excerpt"}, {Role: "user", CarriesMemory: true, Content: "retained excerpt\n[Additional memory context omitted due to prompt budget.]"}}, nil, "model")
	require.Equal(t, []memory.RenderedPassage{{ID: "a", Text: "retained excerpt", End: len("retained excerpt")}}, rendered)
	e.emitLLMRequest(t.Context(), []llm.Message{{Role: "user", Content: "no memory in this request"}}, nil, "model")
	require.Empty(t, rendered)
}
