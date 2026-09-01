package skillbench

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/agent/skillstate"
	"manifold/internal/tools"
)

// runResult is one measured run of the warehouse at a given horizon.
type runResult struct {
	Mode          string
	Horizon       int
	ModelCalls    int
	PromptTokens  []int
	CumulativeTok int
	Score         float64
	Final         string
}

func (r runResult) firstPrompt() int {
	if len(r.PromptTokens) == 0 {
		return 0
	}
	return r.PromptTokens[0]
}

func (r runResult) lastPrompt() int {
	if len(r.PromptTokens) == 0 {
		return 0
	}
	return r.PromptTokens[len(r.PromptTokens)-1]
}

// warehouseSpec is the domain schema, authored once and reused at every
// horizon, matching the paper's practice of one static schema per domain.
func warehouseSpec() skillstate.Spec {
	return skillstate.Spec{
		SkillID:      "bench:warehouse",
		Name:         "warehouse",
		Instructions: warehouseInstructions,
		Schema: skillstate.Schema{
			"inventory": {Types: []string{skillstate.TypeObject}, Required: true, Description: "Shelf identifier to the item it holds."},
			"processed": {Types: []string{skillstate.TypeInteger}, Description: "Events handled so far."},
		},
		InitialState: map[string]any{"inventory": map[string]any{}, "processed": float64(0)},
	}
}

const warehouseInstructions = `You are the warehouse execution agent.

You receive one event at a time. Each event needs exactly one operation:
- a received shipment must be stored on an empty shelf
- a customer order must ship the named item from whichever shelf holds it
- a shelf closing for maintenance must move its item to an empty shelf

The environment only ever reports what just happened. It never tells you where
things are, so the shelf assignments you record are the only world model you get.`

func measure(t *testing.T, mode string, horizon int) runResult {
	t.Helper()

	cfg := Config{Seed: 42, Horizon: horizon, Shelves: 64}
	world := NewWorld(cfg)
	registry := tools.NewRegistry()
	registry.Register(&Tool{World: world})

	result := runResult{Mode: mode, Horizon: horizon}

	eng := &agent.Engine{
		Tools:    registry,
		Model:    "bench-model",
		MaxSteps: horizon + 2,
		System:   warehouseInstructions,
	}
	eng.OnLLMRequest = func(snapshot agent.LLMRequestSnapshot) {
		result.PromptTokens = append(result.PromptTokens, snapshot.InputTokens)
		result.CumulativeTok += snapshot.InputTokens
	}

	steps := func() int { return 0 }
	switch mode {
	case "skillstate":
		oracle := &StateOracle{Shelves: cfg.Shelves}
		eng.LLM = oracle
		eng.SkillStateEnabled = true
		eng.SkillStateSpec = warehouseSpec()
		eng.SkillStateConfig = skillstate.RunConfig{Enabled: true, MaxSteps: horizon + 2}
		steps = func() int { return oracle.Steps }
	case "transcript":
		oracle := &TranscriptOracle{Shelves: cfg.Shelves}
		eng.LLM = oracle
		steps = func() int { return oracle.Steps }
	default:
		t.Fatalf("unknown mode %q", mode)
	}

	final, err := eng.Run(context.Background(), world.FirstObservation(), nil)
	require.NoError(t, err, "%s run at T=%d", mode, horizon)

	result.ModelCalls = steps()
	result.Final = final
	result.Score = world.Score()
	return result
}

// TestWarehouseTokenScaling is the headline reproduction: holding the agent's
// policy and the environment fixed and varying only the runtime, cumulative
// token consumption grows linearly in the horizon under SKILL.state and
// quadratically under the transcript loop.
func TestWarehouseTokenScaling(t *testing.T) {
	t.Parallel()

	horizons := []int{25, 50, 100}
	stateRuns := make(map[int]runResult, len(horizons))
	transcriptRuns := make(map[int]runResult, len(horizons))

	for _, horizon := range horizons {
		stateRuns[horizon] = measure(t, "skillstate", horizon)
		transcriptRuns[horizon] = measure(t, "transcript", horizon)
	}

	t.Log("mode        T    calls  first_prompt  last_prompt  cumulative  score")
	for _, horizon := range horizons {
		for _, run := range []runResult{stateRuns[horizon], transcriptRuns[horizon]} {
			t.Logf("%-10s %4d  %5d  %12d  %11d  %10d  %.2f",
				run.Mode, run.Horizon, run.ModelCalls, run.firstPrompt(), run.lastPrompt(), run.CumulativeTok, run.Score)
		}
	}

	for _, horizon := range horizons {
		state := stateRuns[horizon]
		transcript := transcriptRuns[horizon]

		require.Equal(t, transcript.ModelCalls, state.ModelCalls,
			"both modes must take the same number of steps at T=%d for the comparison to be fair", horizon)

		// State mode: the prompt does not grow with the horizon.
		require.InDelta(t, state.firstPrompt(), state.lastPrompt(), float64(state.firstPrompt())*0.25,
			"state-mode prompt grew from %d to %d tokens at T=%d", state.firstPrompt(), state.lastPrompt(), horizon)

		// Transcript mode: the last prompt is far larger than the first.
		require.Greater(t, transcript.lastPrompt(), transcript.firstPrompt()*3,
			"transcript prompt should grow substantially by T=%d", horizon)

		require.Less(t, state.CumulativeTok, transcript.CumulativeTok,
			"state mode should consume fewer tokens at T=%d", horizon)
	}

	// Growth shape: doubling the horizon roughly doubles state-mode tokens but
	// roughly quadruples transcript tokens.
	stateGrowth := float64(stateRuns[100].CumulativeTok) / float64(stateRuns[50].CumulativeTok)
	transcriptGrowth := float64(transcriptRuns[100].CumulativeTok) / float64(transcriptRuns[50].CumulativeTok)
	t.Logf("cumulative growth from T=50 to T=100: skillstate x%.2f, transcript x%.2f", stateGrowth, transcriptGrowth)

	require.Less(t, stateGrowth, 2.4, "state-mode growth should be near-linear, got x%.2f", stateGrowth)
	require.Greater(t, transcriptGrowth, 3.0, "transcript growth should be super-linear, got x%.2f", transcriptGrowth)

	savings := 1 - float64(stateRuns[100].CumulativeTok)/float64(transcriptRuns[100].CumulativeTok)
	t.Logf("token reduction at T=100: %.1f%%", savings*100)
	require.Greater(t, savings, 0.5, "expected a large token reduction at T=100")
}

// Both oracles are restricted to what their runtime supplies, so a perfect
// score confirms the execution state carries everything the task needs: it is a
// sufficient statistic for the trajectory.
func TestWarehouseStateIsSufficientStatistic(t *testing.T) {
	t.Parallel()

	for _, horizon := range []int{25, 100} {
		t.Run(fmt.Sprintf("T=%d", horizon), func(t *testing.T) {
			t.Parallel()
			run := measure(t, "skillstate", horizon)

			require.Equal(t, 1.0, run.Score,
				"an agent reading only the execution state should handle every event at T=%d", horizon)
			require.Contains(t, run.Final, "handled all events")
		})
	}
}

// The same seed driven by the same agent must reproduce the same run, so a
// measurement can be repeated.
func TestWarehouseIsDeterministic(t *testing.T) {
	t.Parallel()

	first := measure(t, "skillstate", 40)
	second := measure(t, "skillstate", 40)

	require.Equal(t, first.PromptTokens, second.PromptTokens)
	require.Equal(t, first.CumulativeTok, second.CumulativeTok)
	require.Equal(t, first.Score, second.Score)
}

func TestWarehouseGeneratesOnlyAnswerableEvents(t *testing.T) {
	t.Parallel()

	world := NewWorld(Config{Seed: 11, Horizon: 60, Shelves: 8})
	inventory := map[string]string{}

	for {
		events := world.Events()
		event := events[len(events)-1]

		action, ok := decide(parseEventLine(event.Observation()), inventory, 8)
		require.True(t, ok, "event %d (%s) was not answerable from a correct world model", event.Step, event.Kind)

		result := world.Apply(action)
		require.True(t, result.OK, "event %d: %s", event.Step, result.Error)
		applyToInventory(inventory, result)
		if result.Done {
			break
		}
	}

	require.Equal(t, 1.0, world.Score(), "a correct world model should answer every event")
}

func TestWarehouseScoresWaitingAsFailure(t *testing.T) {
	t.Parallel()

	world := NewWorld(Config{Seed: 7, Horizon: 10, Shelves: 16})
	for {
		if world.Apply(Action{Kind: ActionWait}).Done {
			break
		}
	}
	require.Zero(t, world.Score())

	correct, actionable := world.Stats()
	require.Zero(t, correct)
	require.Positive(t, actionable)
}
