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

	out := FitWithProtectedPrefix(msgs, 2, 6_000, 1_000, 0)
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
