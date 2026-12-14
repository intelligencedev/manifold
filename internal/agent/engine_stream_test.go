package agent

import (
	"testing"

	"manifold/internal/llm"

	"github.com/stretchr/testify/require"
)

func TestNonTextStreamStartsBeforeFirstDelta(t *testing.T) {
	t.Parallel()
	// Overflow recovery can retry only until the first event of any kind.
	image := llm.GeneratedImage{MIMEType: "image/png", Data: []byte{1, 2}}
	video := llm.GeneratedVideo{MIMEType: "video/mp4", URL: "https://fixture.invalid/video"}
	for name, emit := range map[string]func(*streamHandler){
		"image":     func(h *streamHandler) { h.OnImage(image) },
		"video":     func(h *streamHandler) { h.OnVideo(video) },
		"thought":   func(h *streamHandler) { h.OnThoughtSummary("summary") },
		"signature": func(h *streamHandler) { h.OnThoughtSignature("signature") },
	} {
		t.Run(name, func(t *testing.T) {
			acc := newStreamAccumulator(&Engine{})
			emit(acc.handler())
			require.True(t, acc.started)
			require.Empty(t, acc.content)
		})
	}
	var deltas, summaries []string
	engine := &Engine{
		OnThoughtSummary: func(s string) { summaries = append(summaries, s) },
		OnDelta:          func(s string) { deltas = append(deltas, s) },
	}
	acc := newStreamAccumulator(engine)
	h := acc.handler()
	h.OnThoughtSummary("summary")
	h.OnThoughtSignature("provider-only")
	h.OnDelta("part ")
	h.OnImage(image)
	h.OnVideo(video)
	h.OnDelta("two")
	got := acc.message(engine, nil)
	require.Equal(t, []string{"summary"}, summaries)
	require.Equal(t, []string{"part ", "two"}, deltas)
	require.Equal(t, "part two", got.Content)
	require.Equal(t, "provider-only", got.ThoughtSignature)
	require.Equal(t, []llm.GeneratedImage{image}, got.Images)
	require.Equal(t, []llm.GeneratedVideo{video}, got.Videos)
}

func TestStoppedStepKeepsCauseAndPosition(t *testing.T) {
	t.Parallel()
	err := SkillStateNoActionError{Step: 7}
	require.ErrorIs(t, err, ErrSkillStateNoAction)
	require.ErrorContains(t, err, "step 7")
	require.EqualError(t, MaxStepsExceededError{}, ErrMaxStepsExceeded.Error())
}
