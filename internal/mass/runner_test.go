package mass

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func TestProviderRunnerReportsToolResultsToTheModel(t *testing.T) {
	t.Parallel()
	_, err := (&ProviderRunner{}).RunAgent(t.Context(), AgentRequest{})
	require.Error(t, err)

	provider := newScriptedProvider(
		scriptedCall{toolCalls: []llm.ToolCall{toolCallJSON("good", `{}`), toolCallJSON("bad", `{}`), toolCallJSON("absent", `{}`)}},
		scriptedCall{content: "done"},
	)
	result, err := (&ProviderRunner{Provider: provider}).RunAgent(t.Context(), AgentRequest{
		Name: "analyst", System: "sys", Prompt: "go",
		Handlers: map[string]ToolHandler{
			"good": func(context.Context, llm.ToolCall) (string, error) { return "fine", nil },
			"bad":  func(context.Context, llm.ToolCall) (string, error) { return "", errors.New("broke") },
		},
	})
	require.NoError(t, err)
	messages := result.Conversation.Messages
	require.Len(t, messages, 7)
	require.Equal(t, llm.Message{Role: "tool", ToolID: "good-1", Content: "fine"}, messages[3])
	require.Equal(t, llm.Message{Role: "tool", ToolID: "bad-1", Content: "tool error: broke"}, messages[4])
	require.Equal(t, llm.Message{Role: "tool", ToolID: "absent-1", Content: `unknown tool "absent"`}, messages[5])
	require.Equal(t, "done", messages[6].Content)
	require.Positive(t, result.Conversation.Tokens)
}

func TestProviderRunnerStopsAtItsStepLimit(t *testing.T) {
	t.Parallel()
	again := scriptedCall{toolCalls: []llm.ToolCall{toolCallJSON("loop", `{}`)}}
	provider := newScriptedProvider(again, again, again)
	_, err := (&ProviderRunner{Provider: provider}).RunAgent(t.Context(), AgentRequest{Name: "analyst", MaxSteps: 2})
	require.ErrorContains(t, err, "exceeded 2 steps")
	require.Len(t, provider.received, 2)
}

func TestRunErrorsMatchTheirSentinels(t *testing.T) {
	t.Parallel()
	contract := error(&ContractError{Role: "analyst", Failures: []string{"a", "b"}})
	hop := error(&HopError{Violations: []string{"skipped reviewer"}})
	require.ErrorIs(t, contract, ErrContractViolation)
	require.NotErrorIs(t, contract, ErrHopViolation)
	require.ErrorIs(t, hop, ErrHopViolation)
	require.ErrorContains(t, contract, "a, b")
	require.ErrorContains(t, hop, "skipped reviewer")
}

func TestStoreAuditStampsJudgments(t *testing.T) {
	t.Parallel()
	StoreAudit{}.RecordJudgment(JudgmentRecord{})
	store := NewMemoryStore()
	StoreAudit{Store: store}.RecordJudgment(JudgmentRecord{ID: "j", StudyID: "s"})
	records, err := store.ListJudgments(t.Context(), "s")
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.False(t, records[0].CreatedAt.IsZero())
}
