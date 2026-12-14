package agent

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/harness"
	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/llm"
	"manifold/internal/tools"
)

type episodeCounter struct {
	recordingBeliefStore
	writes int
}

func (s *episodeCounter) UpsertEpisode(ctx context.Context, episode belief.Episode) (belief.Episode, error) {
	if err := ctx.Err(); err != nil {
		return belief.Episode{}, err
	}
	s.writes++
	return s.recordingBeliefStore.UpsertEpisode(ctx, episode)
}

type faultCheckpoint struct {
	*mapRunCheckpointer
	fail string
	err  error
}

func (s faultCheckpoint) Load(ctx context.Context, key string, value any) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if key == s.fail && key != finalCheckpointKey() {
		return false, s.err
	}
	return s.mapRunCheckpointer.Load(ctx, key, value)
}
func (s faultCheckpoint) Save(ctx context.Context, key string, value any) error {
	if key == s.fail {
		return s.err
	}
	return s.mapRunCheckpointer.Save(ctx, key, value)
}

func episodeEngine(t *testing.T, mode string) *Engine {
	t.Helper()
	provider := &harnessScriptedProvider{
		responses:       []llm.Message{{Role: "assistant", Content: "done"}},
		streamResponses: []harnessStreamResponse{{Deltas: []string{"done"}}},
	}
	eng := &Engine{Tools: tools.NewRegistry(), LLM: provider, MaxSteps: 3}
	switch mode {
	case "skill":
		step := skillStateStepCall("a", `{"reasoning":"x","state_patch":{"processed":1},"done":true,"result":"done"}`)
		provider.responses[0] = step
		provider.streamResponses[0] = harnessStreamResponse{ToolCalls: step.ToolCalls}
		eng = newSkillStateEngine(t, provider, &warehouseTool{})
	case "harness":
		call := llm.ToolCall{Name: "agent_response", ID: "terminal", Args: []byte(`{"text":"done"}`)}
		provider.responses[0] = llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{call}}
		provider.streamResponses[0] = harnessStreamResponse{ToolCalls: []llm.ToolCall{call}}
		eng.HarnessEnabled = true
		eng.HarnessConfig = harness.RunConfig{Mode: harness.ModeWorkflow, Workflow: harness.WorkflowConfig{TerminalTools: []string{"agent_response"}}}
	case "remem":
		control := &harnessScriptedProvider{responses: []llm.Message{{Role: "assistant", Content: `{"action":"ACT","content":"ready"}`}}}
		em := memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{LLM: control})
		eng.ReMemEnabled = true
		eng.ReMemController = memory.NewReMemController(memory.ReMemConfig{LLM: control, Memory: em, MaxInnerSteps: 1})
		eng.SkillStateEnabled = true // ReMem takes precedence.
	}
	return eng
}

func TestInvocationOutcomeMatchesEpisode(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"ordinary", "harness", "skill", "remem"} {
		for _, stream := range []bool{false, true} {
			for _, phase := range []string{"prepare", "final", "cancel", "success"} {
				t.Run(fmt.Sprintf("%s/stream=%t/%s", mode, stream, phase), func(t *testing.T) {
					store := &episodeCounter{}
					cp := faultCheckpoint{mapRunCheckpointer: newMapRunCheckpointer(), err: errors.New("injected storage failure")}
					eng := episodeEngine(t, mode)
					eng.BeliefStore = store
					eng.UserID = 7
					eng.ObjectiveID = "fixture"
					eng.SessionID = "fixture"
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					var want error
					switch phase {
					case "prepare":
						cp.fail = preparedContextCheckpointKey
						if mode == "skill" {
							cp.fail = skillStateCheckpointKey(0)
						}
						want = cp.err
					case "final":
						cp.fail = finalCheckpointKey()
						// ReMem returns from its own controller without a final checkpoint.
						if mode != "remem" {
							want = cp.err
						}
					case "cancel":
						cancel()
						want = context.Canceled
					}
					eng.Checkpointer = cp
					run := eng.Run
					if stream {
						run = eng.RunStream
					}
					result, err := run(ctx, "synthetic", nil)
					require.ErrorIs(t, err, want)
					require.Equal(t, 1, store.writes)
					if want != nil {
						require.Empty(t, result)
						require.Equal(t, "error", store.episode.Outcome)
						require.Equal(t, "runtime_error", store.episode.OutcomeSignal)
						require.NotContains(t, fmt.Sprint(store.episode.Metadata), cp.err.Error())
					} else {
						require.Equal(t, "done", result)
						require.Equal(t, "completed", store.episode.Outcome)
					}
				})
			}
		}
	}
}

func BenchmarkScriptedInvocation(b *testing.B) {
	for _, stream := range []bool{false, true} {
		b.Run(fmt.Sprintf("stream=%t", stream), func(b *testing.B) {
			eng := &Engine{Tools: tools.NewRegistry(), LLM: &memoryTestProvider{chatResponse: "done", streamResponse: "done"}, MaxSteps: 1}
			run := eng.Run
			if stream {
				run = eng.RunStream
			}
			b.ReportAllocs()
			for b.Loop() {
				out, err := run(b.Context(), "synthetic", nil)
				if err != nil || out != "done" {
					b.Fatalf("result %q, error %v", out, err)
				}
			}
		})
	}
}

func TestConcurrentInvocationsLeaveTemplateUntouched(t *testing.T) {
	t.Parallel()
	eng := &Engine{Tools: tools.NewRegistry(), LLM: &memoryTestProvider{chatResponse: "plain", streamResponse: "delta"}, MaxSteps: 1, evidenceMessage: "template", SummaryEnabled: true}
	eng.SetSkipInitialSummarization(true)
	history := make([]llm.Message, 1, 8)
	history[0] = llm.Message{Role: "assistant", Content: "before"}
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			t.Parallel()
			run, want := eng.Run, "plain"
			if stream {
				run, want = eng.RunStream, "delta"
			}
			out, err := run(t.Context(), want, history)
			require.NoError(t, err)
			require.Equal(t, want, out)
		})
	}
	t.Cleanup(func() {
		require.Equal(t, "template", eng.evidenceMessage)
		require.False(t, eng.consumeSkipInitialSummarization())
		require.Equal(t, make([]llm.Message, cap(history)-1), history[:cap(history)][1:])
	})
}

func TestInvocationArchiveAndSummaryIsolation(t *testing.T) {
	t.Parallel()
	shared := newResultContext(t.Context())
	require.True(t, archiveFrom(shared).put("ref", archivedResult{Text: "outer"}))
	eng := &Engine{}
	eng.SetSkipInitialSummarization(true)
	skipped := make(chan bool, 2)
	for _, value := range []string{"first", "second"} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			local := *eng
			skipped <- local.consumeSkipInitialSummarization()
			ctx := newResultContext(shared)
			a := archiveFrom(ctx)
			_, ok := a.get("ref")
			require.False(t, ok)
			require.True(t, a.put("ref", archivedResult{Text: value}))
			result, ok := a.get("ref")
			require.True(t, ok)
			require.Equal(t, value, result.Text)
		})
	}
	t.Cleanup(func() {
		require.NotEqual(t, <-skipped, <-skipped)
		result, ok := archiveFrom(shared).get("ref")
		require.True(t, ok)
		require.Equal(t, "outer", result.Text)
		eng.SetSkipInitialSummarization(false)
		require.False(t, eng.consumeSkipInitialSummarization())
	})
}
