package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/tools"
)

func TestVisionBudgetAndScreenshotReplay(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, 1280, 720))))
	img := llm.GeneratedImage{Data: b.Bytes(), MIMEType: "image/png"}
	history := []llm.Message{{Role: "user", Content: "compare", Images: []llm.GeneratedImage{img}}}
	for i := range 29 {
		id := fmt.Sprint(i)
		history = append(history, llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: "web_screenshot", ID: id, Args: json.RawMessage("{}")}}}, llm.Message{Role: "tool", ToolID: id, Content: "metadata", Images: []llm.GeneratedImage{img}})
	}
	ctx := newResultContext(t.Context())
	require.Greater(t, budget.EstimateTokens(history), 100000)
	require.Greater(t, llm.EstimateTokensForMessages(history), 100000)
	view := compactScreenshots(ctx, history)
	require.Less(t, budget.EstimateTokens(view), 15000)
	require.Len(t, view[0].Images, 1)
	require.Len(t, history[2].Images, 1)
	require.Empty(t, view[2].Images)
	require.Contains(t, view[2].Content, "tool_result_read")
	require.Len(t, view[len(view)-1].Images, 1)
	require.Len(t, view[len(view)-3].Images, 1)
	e := &Engine{Tools: tools.NewRegistry()}
	var metrics ContextMetrics
	e.OnContextMetrics = func(m ContextMetrics) { metrics = m }
	_, est := e.providerToolView(ctx, view, e.resultRegistry(ctx).Schemas())
	require.Equal(t, est.Images, metrics.RequestTokens.Images)
	require.Equal(t, 3*llm.EstimateImageTokens([]llm.GeneratedImage{img}), metrics.RequestTokens.Images)
	require.GreaterOrEqual(t, metrics.InputTokens, metrics.RequestTokens.Images)
	read := llm.ToolCall{ID: "read", Name: resultReadName, Args: json.RawMessage(`{"call_id":"0","image_index":0}`)}
	result := e.executeToolCall(ctx, read)
	require.Equal(t, history[2].Images, result.Images)
	require.NotContains(t, result.Content, "png_base64")
	require.Empty(t, e.executeToolCall(newResultContext(t.Context()), read).Images)
}

type overflowFixture struct {
	attempts, summaries int
	retry               []llm.Message
	failAgain           bool
}

func (p *overflowFixture) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	p.summaries++
	return llm.Message{Role: "assistant", Content: "summarized evidence"}, nil
}
func (p *overflowFixture) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string, h llm.StreamHandler) error {
	p.attempts++
	if p.attempts == 1 || p.failAgain {
		return errors.New("400 context_length_exceeded")
	}
	p.retry = msgs
	h.OnDelta("done")
	return nil
}
func TestVisionOverflowRecovery(t *testing.T) {
	for _, guarded := range []bool{false, true} {
		for _, again := range []bool{false, true} {
			p := &overflowFixture{failAgain: again}
			e := &Engine{LLM: p, Tools: tools.NewRegistry(), MaxSteps: 1, SummaryEnabled: true, ContextWindowTokens: 230000, HarnessEnabled: guarded}
			msgs := []llm.Message{{Role: "system", Content: "system"}, {Role: "user", Content: "retain this instruction"}}
			for i := range 8 {
				id := fmt.Sprint(i)
				msgs = append(msgs, llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: id, Name: "lookup", Args: json.RawMessage("{}")}}}, llm.Message{Role: "tool", ToolID: id, Content: strings.Repeat("x", 300)})
			}
			run := e.runStreamLoop
			if guarded {
				run = e.runHarnessStreamLoop
			}
			answer, err := run(t.Context(), msgs)
			require.Equal(t, 2, p.attempts)
			require.Equal(t, 1, p.summaries)
			if again {
				require.ErrorContains(t, err, "context_length_exceeded")
				continue
			}
			require.NoError(t, err)
			require.Equal(t, "done", answer)
			require.Equal(t, msgs[:2], p.retry[:2])
			require.True(t, isSummaryMessage(p.retry[2]))
			require.Equal(t, msgs[len(msgs)-4:], p.retry[3:])
		}
	}
}

func TestVisionReopenAfterPreparedCheckpoint(t *testing.T) {
	e := &Engine{Tools: tools.NewRegistry(), Checkpointer: newMapRunCheckpointer()}
	var history []llm.Message
	for i := range 3 {
		id := fmt.Sprint(i)
		history = append(history, llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: id, Name: "web_screenshot"}}}, llm.Message{Role: "tool", ToolID: id, Images: []llm.GeneratedImage{{Data: []byte{id[0]}}, {Data: []byte{id[0], 42}}}})
	}
	_, err := e.prepareRunMessages(newResultContext(t.Context()), "inspect", history, false)
	require.NoError(t, err)
	resumed := newResultContext(t.Context())
	_, err = e.prepareRunMessages(resumed, "inspect", nil, false)
	require.NoError(t, err)
	msg := e.executeToolCall(resumed, llm.ToolCall{ID: "reopen", Name: resultReadName, Args: json.RawMessage(`{"call_id":"0","image_index":1}`)})
	require.Equal(t, []llm.GeneratedImage{history[1].Images[1]}, msg.Images)
}

func TestVisionPartialStreamIsNotRetried(t *testing.T) {
	e := &Engine{LLM: &partialVisionFixture{}, Tools: tools.NewRegistry(), SummaryEnabled: true, MaxSteps: 1}
	_, err := e.runStreamLoop(t.Context(), []llm.Message{{Role: "user", Content: "start"}, {Role: "assistant", Content: strings.Repeat("x", 2048)}, {Role: "user", Content: "finish"}})
	require.ErrorContains(t, err, "context_length_exceeded")
	require.Zero(t, e.LLM.(*partialVisionFixture).summaries)
}

type partialVisionFixture struct{ overflowFixture }

func (p *partialVisionFixture) ChatStream(_ context.Context, _ []llm.Message, _ []llm.ToolSchema, _ string, h llm.StreamHandler) error {
	h.OnDelta("partial")
	return errors.New("context_length_exceeded")
}
