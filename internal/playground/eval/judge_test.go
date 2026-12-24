package eval

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/playground/experiment"
	"manifold/internal/playground/provider"
	"manifold/internal/playground/worker"
)

type scriptedJudge struct {
	reply string
	got   *[]provider.Request
}

func (scriptedJudge) Name() string { return "scripted" }

func (s scriptedJudge) Complete(_ context.Context, req provider.Request) (provider.Response, error) {
	*s.got = append(*s.got, req)
	return provider.Response{Output: s.reply}, nil
}

func TestJudgeGradesFromTheModelsReply(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		reply      string
		wantScore  map[string]float64
		wantReason string
	}{
		{"plain", `{"score": 0.8, "reason": "close"}`, map[string]float64{judgeMetric: 0.8}, "close"},
		{"fenced", "```json\n{\"score\": 0, \"reason\": \"wrong\"}\n```", map[string]float64{judgeMetric: 0}, "wrong"},
		{"no score", `{"reason": "?"}`, nil, "not graded: the judge did not reply with a score from 0 to 1"},
		{"out of range", `{"score": 7}`, nil, "not graded: the judge did not reply with a score from 0 to 1"},
		{"prose", "Looks fine", nil, "not graded: the judge did not reply with a score from 0 to 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []provider.Request
			results := []worker.Result{{Model: "candidate", RenderedPrompt: "Greet Ada", Output: "Hi Ada"}}

			_, scored, err := NewRunner(NewRegistry(), scriptedJudge{tt.reply, &got}).Evaluate(t.Context(), spec(experiment.EvaluatorConfig{Name: "llm-judge"}), results)

			require.NoError(t, err)
			require.Equal(t, tt.wantScore, scored[0].Scores)
			require.Equal(t, tt.wantReason, scored[0].Reason)
			require.Len(t, got, 1)
			require.Equal(t, "candidate", got[0].Model)
			require.Contains(t, got[0].Prompt, "Greet Ada")
			require.Contains(t, got[0].Prompt, "Hi Ada")
			require.Contains(t, got[0].System, judgeRubric)
		})
	}
}

func TestJudgeModelAndRubricCanBeChosen(t *testing.T) {
	t.Parallel()

	var got []provider.Request
	runner := NewRunner(NewRegistry(), scriptedJudge{`{"score":1}`, &got})
	results := []worker.Result{{Model: "agent-model", Output: "x", Execution: &experiment.ExecutionConfig{AgentName: "a"}}}

	_, _, err := runner.Evaluate(t.Context(), spec(experiment.EvaluatorConfig{Name: "llm-judge"}), results)
	require.NoError(t, err)
	_, _, err = runner.Evaluate(t.Context(), spec(experiment.EvaluatorConfig{Name: "llm-judge", Params: map[string]any{"model": "judge", "rubric": "Be strict."}}), results)
	require.NoError(t, err)

	require.Empty(t, got[0].Model, "an agent's model may belong to another provider")
	require.Equal(t, "judge", got[1].Model)
	require.Contains(t, got[1].System, "Be strict.")
}
