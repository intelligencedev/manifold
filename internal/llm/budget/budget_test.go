package budget

import (
	"strings"
	"testing"

	"manifold/internal/llm"
)

func TestFit_TruncatesOversizedMessages(t *testing.T) {
	bigBlob := strings.Repeat("x", 10_000)
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "assistant", Content: bigBlob},
		{Role: "user", Content: "hi"},
	}

	out := Fit(msgs, 0, 0, 1000)
	if len([]rune(out[1].Content)) > 1100 {
		t.Fatalf("expected assistant content truncated to ~1000 runes, got %d", len([]rune(out[1].Content)))
	}
	if !strings.Contains(out[1].Content, "[TRUNCATED]") {
		t.Fatalf("expected truncation marker, got %q", out[1].Content)
	}
	if out[0].Content != "sys" {
		t.Fatalf("system message must not be touched")
	}
}

// Tool results are bounded once at creation time (ClipToolOutput); the
// pre-dispatch budget must not clip them a second time.
func TestFit_LeavesToolResultsToBoundaryClip(t *testing.T) {
	bigBlob := strings.Repeat("x", 10_000)
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "hi"},
		{Role: "tool", Content: bigBlob, ToolID: "t1"},
	}

	out := Fit(msgs, 0, 0, 1000)
	if out[2].Content != bigBlob {
		t.Fatalf("expected tool content untouched by per-message cap, got %d runes", len([]rune(out[2].Content)))
	}
}

func TestFit_DropsOldestUntilBudget(t *testing.T) {
	// Each tool message ~ 4000 tokens (~16k runes).
	blob := strings.Repeat("y", 16_000)
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "u1"},
		{Role: "assistant", Content: "a1"},
		{Role: "tool", Content: blob, ToolID: "t1"},
		{Role: "tool", Content: blob, ToolID: "t2"},
		{Role: "user", Content: "u-final"},
	}

	out := Fit(msgs, 6_000, 1_000, 0)
	// Final user must be preserved.
	found := false
	for _, m := range out {
		if m.Role == "user" && m.Content == "u-final" {
			found = true
		}
	}
	if !found {
		t.Fatalf("final user message must be preserved")
	}
	if EstimateTokens(out) > 5_000 {
		t.Fatalf("expected msgs under 5000 tokens after fit, got %d", EstimateTokens(out))
	}
}

func TestFitWithProtectedPrefixKeepsStaticPromptPrefix(t *testing.T) {
	blob := strings.Repeat("y", 16_000)
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "developer", Content: "stable developer context"},
		{Role: "assistant", Content: "old assistant"},
		{Role: "tool", Content: blob, ToolID: "t1"},
		{Role: "user", Content: "u-final"},
	}

	out := FitWithProtectedPrefix(msgs, 2, 6_000, 1_000, 0, 0)
	if len(out) < 3 {
		t.Fatalf("expected protected prefix and final user, got %#v", out)
	}
	if out[0].Content != "sys" || out[1].Content != "stable developer context" {
		t.Fatalf("protected prefix changed or moved: %#v", out)
	}
	if out[len(out)-1].Role != "user" || out[len(out)-1].Content != "u-final" {
		t.Fatalf("expected final user preserved, got %#v", out)
	}
}

func TestFit_TruncatesProtectedUserAsLastResort(t *testing.T) {
	// Single huge user message that itself exceeds the budget.
	blob := strings.Repeat("z", 200_000) // ~50k tokens
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: blob},
	}
	out := Fit(msgs, 8_000, 1_000, 0)
	if EstimateTokens(out) > 7_500 {
		t.Fatalf("expected fit to truncate user message, got %d tokens", EstimateTokens(out))
	}
	if !strings.Contains(out[len(out)-1].Content, "[TRUNCATED]") {
		t.Fatalf("expected truncation marker on user message")
	}
}

func TestFit_TruncatesRuntimePrefixBeforeCurrentPrompt(t *testing.T) {
	runtimeContext := "[RUNTIME CONTEXT]\n" + strings.Repeat("memory facts should be expendable. ", 1200)
	currentPrompt := "[CURRENT REQUEST]\nPlease keep this entire prompt: fix the billing webhook retry bug."
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: runtimeContext + "\n\n" + currentPrompt},
	}

	out := Fit(msgs, 800, 200, 0)
	if got := EstimateTokens(out); got > 600 {
		t.Fatalf("expected fit to stay under token budget, got %d", got)
	}
	got := out[len(out)-1].Content
	if !strings.Contains(got, currentPrompt) {
		t.Fatalf("expected current prompt to survive runtime context truncation, got %q", got)
	}
	if !strings.Contains(got, "[TRUNCATED]") {
		t.Fatalf("expected truncation marker on runtime-prefixed user message")
	}
}

func TestFit_PerMessageCapTruncatesRuntimePrefixBeforeCurrentPrompt(t *testing.T) {
	runtimeContext := "[RUNTIME CONTEXT]\n" + strings.Repeat("memory facts. ", 80)
	currentPrompt := "[CURRENT REQUEST]\n" + strings.Repeat("full user prompt details. ", 20)
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: runtimeContext + "\n\n" + currentPrompt},
	}

	out := Fit(msgs, 0, 0, 600)
	got := out[len(out)-1].Content
	if !strings.Contains(got, currentPrompt) {
		t.Fatalf("expected current prompt to survive per-message runtime context truncation, got %q", got)
	}
	if !strings.Contains(got, "[TRUNCATED]") {
		t.Fatalf("expected truncation marker on runtime-prefixed user message")
	}
}

func TestFit_NoOpWhenUnderBudget(t *testing.T) {
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "hello"},
	}
	out := Fit(msgs, 100_000, 25_000, 0)
	if len(out) != len(msgs) {
		t.Fatalf("expected unchanged length, got %d", len(out))
	}
	for i := range msgs {
		if out[i].Content != msgs[i].Content {
			t.Fatalf("message %d unexpectedly modified", i)
		}
	}
}

// requireToolPairing fails if any tool result lacks its call or any tool call
// lacks its result, which providers reject.
func requireToolPairing(t *testing.T, msgs []llm.Message) {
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
		if !calls[id] {
			t.Fatalf("tool result %q has no matching tool call: %+v", id, msgs)
		}
	}
	for id := range calls {
		if !results[id] {
			t.Fatalf("tool call %q has no tool result: %+v", id, msgs)
		}
	}
}

func TestFitNeverSplitsToolCallsFromResults(t *testing.T) {
	t.Parallel()
	big := func(c string, n int) string { return strings.Repeat(c, n) }
	tests := []struct {
		name        string
		msgs        []llm.Message
		wantRoles   []string
		wantOmitted []string
	}{
		{
			name: "oldest parallel result is omitted first",
			msgs: []llm.Message{
				{Role: "system", Content: "sys"},
				{Role: "user", Content: "question"},
				{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "search"}, {ID: "c2", Name: "search"}}},
				{Role: "tool", ToolID: "c1", Content: big("a", 80_000)},
				{Role: "tool", ToolID: "c2", Content: big("b", 36_000)},
			},
			wantRoles:   []string{"system", "user", "assistant", "tool", "tool"},
			wantOmitted: []string{"c1"},
		},
		{
			name: "older turn is evicted before the newer pair",
			msgs: []llm.Message{
				{Role: "system", Content: "sys"},
				{Role: "user", Content: "first"},
				{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "old", Name: "search"}}},
				{Role: "tool", ToolID: "old", Content: big("o", 40_000)},
				{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "new", Name: "search"}}},
				{Role: "tool", ToolID: "new", Content: big("n", 60_000)},
				{Role: "user", Content: "second"},
			},
			wantRoles:   []string{"system", "assistant", "tool", "assistant", "tool", "user"},
			wantOmitted: []string{"old"},
		},
		{
			name: "call is dropped with its results once they are all omitted",
			msgs: []llm.Message{
				{Role: "system", Content: "sys"},
				{Role: "user", Content: "first"},
				{Role: "assistant", Content: big("p", 100_000), ToolCalls: []llm.ToolCall{{ID: "old", Name: "search"}}},
				{Role: "tool", ToolID: "old", Content: big("o", 40_000)},
				{Role: "user", Content: "second"},
			},
			wantRoles: []string{"system", "user"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out := Fit(tt.msgs, 32_000, 8_000, 0)
			requireToolPairing(t, out)
			roles := make([]string, len(out))
			var omitted []string
			for i, m := range out {
				roles[i] = m.Role
				if m.Role == "tool" && m.Content == OmittedToolResult {
					omitted = append(omitted, m.ToolID)
				}
			}
			if strings.Join(roles, ",") != strings.Join(tt.wantRoles, ",") {
				t.Fatalf("kept roles %v, want %v", roles, tt.wantRoles)
			}
			if strings.Join(omitted, ",") != strings.Join(tt.wantOmitted, ",") {
				t.Fatalf("omitted results %v, want %v", omitted, tt.wantOmitted)
			}
			if EstimateTokens(out) > 24_000 {
				t.Fatalf("result still over budget: %d tokens", EstimateTokens(out))
			}
		})
	}
}

func TestFitOmitsResultsForCallsInProtectedPrefix(t *testing.T) {
	t.Parallel()
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "static", Name: "load"}}},
		{Role: "tool", ToolID: "static", Content: strings.Repeat("s", 40_000)},
		{Role: "user", Content: "question"},
	}
	out := FitWithProtectedPrefix(msgs, 2, 8_000, 1_000, 0, 0)
	requireToolPairing(t, out)
	if len(out) != 4 || out[2].Content != OmittedToolResult {
		t.Fatalf("expected the protected call's result to be omitted in place, got %+v", out)
	}
}

func TestFitDoesNotGrowShortResults(t *testing.T) {
	t.Parallel()
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "static", Name: "load"}}},
		{Role: "tool", ToolID: "static", Content: "ok"},
		{Role: "assistant", Content: strings.Repeat("x", 40_000)},
		{Role: "user", Content: "question"},
	}
	out := FitWithProtectedPrefix(msgs, 2, 8_000, 1_000, 0, 0)
	requireToolPairing(t, out)
	if len(out) != 4 || out[2].Content != "ok" {
		t.Fatalf("expected only the oversized assistant message dropped, got %+v", out)
	}
}

func TestEstimateTokensCountsToolCallArguments(t *testing.T) {
	t.Parallel()
	args := `{"path":"big.txt","content":"` + strings.Repeat("z", 40_000) + `"}`
	msgs := []llm.Message{{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "w", Name: "write_file", Args: []byte(args)}}}}
	if got := EstimateTokens(msgs); got < 10_000 {
		t.Fatalf("expected tool-call arguments to be counted, got %d tokens", got)
	}
	if got := llm.EstimateTokensForMessages(msgs); got < 10_000 {
		t.Fatalf("expected llm estimate to count tool-call arguments, got %d tokens", got)
	}
}

func TestFitSubtractsOverheadFromBudget(t *testing.T) {
	t.Parallel()
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "assistant", Content: strings.Repeat("h", 40_000)},
		{Role: "user", Content: "question"},
	}
	if out := FitWithProtectedPrefix(msgs, 1, 32_000, 8_000, 0, 0); len(out) != 3 {
		t.Fatalf("expected history to fit without overhead, got %d messages", len(out))
	}
	if out := FitWithProtectedPrefix(msgs, 1, 32_000, 8_000, 15_000, 0); len(out) != 2 {
		t.Fatalf("expected tool-schema overhead to force eviction, got %d messages", len(out))
	}
}

func TestToolSafeCutKeepsInterleavedExchangesTogether(t *testing.T) {
	t.Parallel()
	msgs := []llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "outer"}}},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "inner"}}},
		{Role: "tool", ToolID: "outer"},
		{Role: "tool", ToolID: "inner"},
		{Role: "user", Content: "follow up"},
	}
	if got := ToolSafeCut(msgs, 0, 3); got != 0 {
		t.Fatalf("expected both complete exchanges, cut at %d", got)
	}
	if got := ToolSafeCut(msgs, 0, 4); got != 4 {
		t.Fatalf("expected the independent user turn, cut at %d", got)
	}
}
