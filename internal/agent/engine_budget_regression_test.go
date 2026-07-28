package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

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
	out := engine.enforceContextBudget(context.Background(), msgs)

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
		msgs = engine.enforceContextBudget(context.Background(), msgs)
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
