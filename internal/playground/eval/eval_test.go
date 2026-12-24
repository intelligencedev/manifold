package eval

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/playground/experiment"
	"manifold/internal/playground/provider"
	"manifold/internal/playground/worker"
)

type failingProvider struct{ calls int }

func (*failingProvider) Name() string { return "failing" }

func (p *failingProvider) Complete(context.Context, provider.Request) (provider.Response, error) {
	p.calls++
	return provider.Response{}, errors.New("offline")
}

func spec(configs ...experiment.EvaluatorConfig) experiment.ExperimentSpec {
	return experiment.ExperimentSpec{Evaluators: configs}
}

func TestRunnerMergesEvaluatorScores(t *testing.T) {
	t.Parallel()
	prov := &failingProvider{}
	runner := NewRunner(NewRegistry(), prov)
	results := []worker.Result{
		{Output: " Paris ", Expected: "paris"},
		{Output: "Rome", Expected: "Madrid"},
	}
	aggregate, scored, err := runner.Evaluate(t.Context(), spec(
		experiment.EvaluatorConfig{Name: "Format", Params: map[string]any{"pattern": "Paris"}, Weight: 2},
		experiment.EvaluatorConfig{Name: "llm-judge"},
	), results)
	require.NoError(t, err)
	require.Equal(t, map[string]float64{formatMetric: 1, judgeMetric: 1}, aggregate, "an ungraded row is left out of the average")
	require.Equal(t, map[string]float64{formatMetric: 1, judgeMetric: 1}, scored[0].Scores)
	require.Equal(t, map[string]float64{formatMetric: 0}, scored[1].Scores, "an unreachable judge gives no mark")
	require.Equal(t, "not graded: offline", scored[1].Reason)
	require.Equal(t, 1, prov.calls, "an exact match needs no judge")
	require.Nil(t, results[0].Scores, "the caller's results stay unscored")
}

func TestRunnerReportsConfigurationAndCancellation(t *testing.T) {
	t.Parallel()
	registry := NewRegistry()
	broken := errors.New("bad params")
	registry.Register("Broken", func(experiment.EvaluatorConfig, provider.Provider) (Evaluator, error) { return nil, broken })
	runner := NewRunner(registry, nil)
	_, _, err := runner.Evaluate(t.Context(), spec(experiment.EvaluatorConfig{Name: "absent"}), nil)
	require.ErrorContains(t, err, `unknown evaluator "absent"`)
	_, _, err = runner.Evaluate(t.Context(), spec(experiment.EvaluatorConfig{Name: "broken"}), nil)
	require.ErrorIs(t, err, broken)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, name := range []string{"format", "llm-judge"} {
		evaluator, err := registry.Instantiate(experiment.EvaluatorConfig{Name: name}, nil)
		require.NoError(t, err)
		require.Equal(t, name, evaluator.Name())
		_, err = evaluator.Evaluate(canceled, spec(), []worker.Result{{Output: "x"}})
		require.ErrorIs(t, err, context.Canceled)
		outcome, err := evaluator.Evaluate(t.Context(), spec(), nil)
		require.NoError(t, err)
		require.Empty(t, outcome.Scores)
	}
}

func TestFormatRequiresOutputWithoutAPattern(t *testing.T) {
	t.Parallel()
	aggregate, _, err := NewRunner(NewRegistry(), nil).Evaluate(t.Context(), spec(experiment.EvaluatorConfig{Name: "format"}), []worker.Result{{Output: "x"}, {Output: " \n"}})
	require.NoError(t, err)
	require.Equal(t, 0.5, aggregate[formatMetric])
}
