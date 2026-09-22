package agent

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"manifold/internal/llm"
)

func TestSummaryTranscriptKeepsMessagesAfterOversizedOne(t *testing.T) {
	t.Parallel()

	e := &Engine{}
	msgs := []llm.Message{
		{Role: "user", Content: "please edit main.go"},
		// Far larger than the whole chunk budget; previously this ended the
		// transcript and everything after it was lost.
		{Role: "tool", Content: "HEAD-" + strings.Repeat("日本語", 20_000) + "-TAIL"},
		{Role: "assistant", Content: "I replaced the handler in main.go"},
	}

	out := e.summaryTranscript(context.Background(), msgs, 4096)

	assert.True(t, utf8.ValidString(out), "transcript must not split runes")
	assert.Contains(t, out, "please edit main.go")
	assert.Contains(t, out, "HEAD-")
	assert.Contains(t, out, "-TAIL")
	assert.Contains(t, out, "tokens truncated")
	assert.Contains(t, out, "I replaced the handler in main.go")
	assert.NotContains(t, out, "omitted")
	assert.LessOrEqual(t, llm.EstimateTokens(out), 4096+64)
}

func TestSummaryTranscriptBudget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		msgs         int
		size         int
		chunk        int
		wantOmitted  bool
		wantTruncate bool
	}{
		{name: "small messages fit", msgs: 5, size: 100, chunk: 4096},
		{name: "each clipped to a quarter", msgs: 3, size: 40_000, chunk: 4096, wantTruncate: true},
		{name: "budget exhausted records omission", msgs: 20, size: 40_000, chunk: 4096, wantOmitted: true, wantTruncate: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			msgs := make([]llm.Message, tt.msgs)
			for i := range msgs {
				msgs[i] = llm.Message{Role: "user", Content: strings.Repeat("a", tt.size)}
			}
			out := (&Engine{}).summaryTranscript(context.Background(), msgs, tt.chunk)

			assert.Equal(t, tt.wantOmitted, strings.Contains(out, "later messages omitted from this transcript"))
			assert.Equal(t, tt.wantTruncate, strings.Contains(out, "tokens truncated"))
			assert.LessOrEqual(t, llm.EstimateTokens(out), tt.chunk+64)
		})
	}
}
