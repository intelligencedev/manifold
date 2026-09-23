package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/tools"
)

func TestSummaryChunkSizeDoesNotClipLiveResults(t *testing.T) {
	t.Parallel()
	for _, toolName := range []string{"file_read", "search"} {
		t.Run(toolName, func(t *testing.T) {
			payload := strings.Repeat("result ", 5000)
			if toolName == "file_read" {
				payload = strings.Repeat("result ", 20000)
			}
			messages := []llm.Message{
				{Role: "user", Content: "read the result"},
				{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "result", Name: toolName}}},
				{Role: "tool", ToolID: "result", Content: payload},
			}
			engine := &Engine{ContextWindowTokens: 128_000, SummaryMaxSummaryChunkTokens: 4192}
			require.Equal(t, messages, engine.enforceContextBudget(t.Context(), messages, nil))
		})
	}
}

func TestHarnessMessageCapIsIndependentOfSummaryChunkSize(t *testing.T) {
	t.Parallel()
	engine := &Engine{SummaryMaxSummaryChunkTokens: 4192}
	require.Equal(t, budget.DefaultPerMsgRunes, engine.effectiveHarnessConfig().Compact.PerMessageRunes)
	engine.HarnessConfig.Compact.PerMessageRunes = 4096
	require.Equal(t, 4096, engine.effectiveHarnessConfig().Compact.PerMessageRunes)
}

// Reproduces the desktop tool-retry loop: a 32k window with the 25k default
// reserve left ~7k of budget, so a step's tool results were evicted before the
// next model call. The model then saw only the original question, re-planned
// identically, and looped until MaxSteps.
func TestContextBudgetKeepsToolResultsInSmallWindow(t *testing.T) {
	// ~12.6k tokens of tool output, matching the real failing run (tokens_before
	// 18673). This exceeds the old 7k budget but fits the corrected ~24k one.
	toolPayload := strings.Repeat("news headline result ", 2400)

	msgs := []llm.Message{
		{Role: "system", Content: "You are an orchestrator."},
		{Role: "user", Content: "What are the top AI news today?"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "brave_web_search", Args: []byte(`{"q":"ai"}`)}}},
		{Role: "tool", ToolID: "c1", Content: toolPayload},
	}

	engine := &Engine{ContextWindowTokens: 32_000}
	out := engine.enforceContextBudget(context.Background(), msgs, nil)

	var sawToolResult bool
	for _, m := range out {
		if m.Role == "tool" && strings.Contains(m.Content, "news headline result") {
			sawToolResult = true
		}
	}
	require.True(t, sawToolResult,
		"tool results must survive budgeting or the agent loses all evidence it searched")
	require.Len(t, out, len(msgs), "nothing should be dropped at this size")
}

// Guards the loop directly: repeated enforcement must be stable rather than
// collapsing every history to the same truncated prefix.
func TestContextBudgetIsStableAcrossSteps(t *testing.T) {
	toolPayload := strings.Repeat("result ", 1715) // ~3k tokens per step
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "question"},
	}
	engine := &Engine{ContextWindowTokens: 32_000}

	for range 3 {
		msgs = append(msgs,
			llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c", Name: "search"}}},
			llm.Message{Role: "tool", ToolID: "c", Content: toolPayload},
		)
		msgs = engine.enforceContextBudget(context.Background(), msgs, nil)
	}

	toolMessages := 0
	for _, m := range msgs {
		if m.Role == "tool" {
			toolMessages++
		}
	}
	require.Greater(t, toolMessages, 0,
		"history must retain tool evidence across steps instead of resetting each time")
}

type bigResultTool struct{ size int }

func (t bigResultTool) Name() string { return "search" }
func (t bigResultTool) JSONSchema() map[string]any {
	return map[string]any{"description": "search", "parameters": map[string]any{"type": "object"}}
}
func (t bigResultTool) Call(context.Context, json.RawMessage) (any, error) {
	return map[string]any{"result": strings.Repeat("r", t.size)}, nil
}

func requireProviderToolPairing(t *testing.T, msgs []llm.Message) {
	t.Helper()
	calls := map[string]bool{}
	results := map[string]bool{}
	for _, m := range msgs {
		for _, call := range m.ToolCalls {
			calls[call.ID] = true
		}
		if m.Role == "tool" {
			results[m.ToolID] = true
		}
	}
	for id := range results {
		require.True(t, calls[id], "tool result %q sent without its tool call", id)
	}
	for id := range calls {
		require.True(t, results[id], "tool call %q sent without its result", id)
	}
}

// Reproduces the orphaned-tool-result request: three parallel ~9k-token
// results in a 32k window force eviction on the next step.
func TestRunNeverSendsOrphanedToolResults(t *testing.T) {
	t.Parallel()
	registry := tools.NewRegistry()
	registry.Register(bigResultTool{size: 36_000})
	provider := &harnessScriptedProvider{responses: []llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "a", Name: "search", Args: json.RawMessage(`{}`)},
			{ID: "b", Name: "search", Args: json.RawMessage(`{}`)},
			{ID: "c", Name: "search", Args: json.RawMessage(`{}`)},
		}},
		{Role: "assistant", Content: "done"},
	}}
	engine := &Engine{LLM: provider, Tools: registry, MaxSteps: 3, ContextWindowTokens: 32_000}

	_, err := engine.Run(context.Background(), "question", nil)
	require.NoError(t, err)
	require.Len(t, provider.calls, 2)
	for _, call := range provider.calls {
		requireProviderToolPairing(t, call)
	}
	// The oldest result is replaced with a note; the other two still fit.
	var omitted, kept []string
	for _, m := range provider.calls[1] {
		if m.Role != "tool" {
			continue
		}
		if m.Content == budget.OmittedToolResult {
			omitted = append(omitted, m.ToolID)
		} else {
			kept = append(kept, m.ToolID)
		}
	}
	require.Equal(t, []string{"a"}, omitted)
	require.Equal(t, []string{"b", "c"}, kept)
}

func TestContextBudgetReservesRoomForToolSchemas(t *testing.T) {
	t.Parallel()
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "assistant", Content: strings.Repeat("h", 40_000)},
		{Role: "user", Content: "question"},
	}
	schemas := make([]llm.ToolSchema, 30)
	for i := range schemas {
		schemas[i] = llm.ToolSchema{Name: fmt.Sprintf("tool_%d", i), Description: strings.Repeat("d", 2_000)}
	}
	engine := &Engine{ContextWindowTokens: 32_000}
	require.Len(t, engine.enforceContextBudget(context.Background(), msgs, nil), 3)
	require.Len(t, engine.enforceContextBudget(context.Background(), msgs, schemas), 2)
}

func TestSummarizationCountsToolCallArguments(t *testing.T) {
	t.Parallel()
	provider := &harnessScriptedProvider{responses: []llm.Message{{Role: "assistant", Content: "summary of earlier work"}}}
	engine := &Engine{LLM: provider, ContextWindowTokens: 128_000, SummaryMinKeepLastMessages: 2}
	args := `{"path":"big.txt","content":"` + strings.Repeat("z", 480_000) + `"}`
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "write the file"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "w", Name: "write_file", Args: json.RawMessage(args)}}},
		{Role: "tool", ToolID: "w", Content: "ok"},
		{Role: "user", Content: "now summarize it"},
		{Role: "assistant", Content: "working"},
	}
	engine.maybeSummarize(context.Background(), msgs)
	require.Len(t, provider.calls, 1, "a ~120k-token tool-call argument should trigger summarization")
}

func TestSummaryTriggerUsesClampedReserve(t *testing.T) {
	t.Parallel()
	tests := []struct {
		window, reserve, wantBudget int
	}{
		{window: 32_000, wantBudget: 24_000},
		{window: 128_000, wantBudget: 103_000},
		{window: 16_000, reserve: 2_000, wantBudget: 14_000},
	}
	for _, tt := range tests {
		engine := &Engine{ContextWindowTokens: tt.window, SummaryReserveBufferTokens: tt.reserve}
		require.Equal(t, tt.wantBudget, engine.summaryBudget().tokenBudget, "window %d", tt.window)
	}
}

// Once history is summarized, a large current turn used to re-summarize the
// summary on every step (32k window) or re-summarize it and then evict it
// (128k window), losing everything before the current turn.
func TestSummaryIsNotResummarizedOrEvicted(t *testing.T) {
	t.Parallel()
	summary := llm.Message{Role: "assistant", Content: "[SUMMARY] The user is migrating billing to Postgres; the schema is done."}
	tests := []struct {
		name       string
		window     int
		toolResult int
	}{
		{name: "32k window, turn fits", window: 32_000, toolResult: 36_000},
		{name: "32k window, turn overflows", window: 32_000, toolResult: 120_000},
		{name: "128k window, turn overflows", window: 128_000, toolResult: 440_000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			provider := &harnessScriptedProvider{}
			engine := &Engine{LLM: provider, ContextWindowTokens: tt.window}
			msgs := []llm.Message{
				{Role: "system", Content: "sys"},
				summary,
				{Role: "user", Content: "run the migration"},
				{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "m", Name: "migrate", Args: json.RawMessage(`{}`)}}},
				{Role: "tool", ToolID: "m", Content: strings.Repeat("row ", tt.toolResult/4)},
			}
			for range 3 {
				msgs = engine.maybeSummarize(context.Background(), msgs)
				msgs = engine.enforceContextBudget(context.Background(), msgs, nil)
			}
			require.Empty(t, provider.calls, "no summarization call should be made")
			require.Equal(t, summary, msgs[1], "the summary must survive budget enforcement")
			requireProviderToolPairing(t, msgs)
		})
	}
}

func TestSummaryTranscriptKeepsPriorSummaryAndToolCalls(t *testing.T) {
	t.Parallel()
	engine := &Engine{}
	longSummary := "[SUMMARY] " + strings.Repeat("fact ", 2_000) + "FINAL-FACT"
	transcript := engine.summaryTranscript(context.Background(), []llm.Message{
		{Role: "assistant", Content: longSummary},
		{Role: "user", Content: "delete the prod branch"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "d", Name: "delete_branch", Args: json.RawMessage(`{"name":"prod"}`)}}},
		{Role: "tool", ToolID: "d", Content: "done"},
	}, 4096)
	require.Contains(t, transcript, "FINAL-FACT")
	require.NotContains(t, transcript, "tokens truncated")
	require.Contains(t, transcript, `[tool call delete_branch] {"name":"prod"}`)
}
