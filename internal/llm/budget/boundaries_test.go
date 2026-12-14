package budget

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"manifold/internal/llm"

	"github.com/stretchr/testify/require"
)

func TestFitAtBoundary(t *testing.T) {
	t.Parallel()
	const tail = "Answer this question."
	const overhead = 14
	const reserve = 5
	for _, images := range [][]llm.GeneratedImage{nil, {{Data: []byte("invalid-image")}}} {
		messages := []llm.Message{{Role: "system", Content: "must remain"}, {Role: "user", Content: strings.Repeat("世", 80) + tail, Images: images}}
		before := slices.Clone(messages)
		window := EstimateTokens(messages) + overhead + reserve
		require.Equal(t, messages, FitWithProtectedPrefix(messages, 1, window, reserve, overhead, 0))
		got := FitWithProtectedPrefix(messages, 1, window-1, reserve, overhead, 0)
		require.Equal(t, messages[0], got[0])
		require.Equal(t, images, got[1].Images)
		require.True(t, strings.HasSuffix(got[1].Content, tail), got[1].Content)
		require.LessOrEqual(t, EstimateTokens(got)+overhead+reserve, window-1)
		require.Equal(t, before, messages)
	}
}

func BenchmarkFitHistory(b *testing.B) {
	for _, n := range []int{4, 128} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			msgs := make([]llm.Message, 0, n+1)
			for i := range n {
				m := llm.Message{Role: "assistant", Content: strings.Repeat("abcdef", 70)}
				if i%8 == 0 {
					m.Images = []llm.GeneratedImage{{Data: []byte("placeholder")}}
				}
				msgs = append(msgs, m)
			}
			msgs = append(msgs, llm.Message{Role: "user", Content: "current request"})
			b.ReportAllocs()
			for b.Loop() {
				FitWithProtectedPrefix(msgs, 0, 8192, 1024, 256, 0)
			}
		})
	}
}
