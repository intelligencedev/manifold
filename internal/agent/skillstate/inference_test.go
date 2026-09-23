package skillstate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

type scriptedProvider struct {
	responses []llm.Message
	errs      []error
	prompts   [][]llm.Message
	schemas   [][]llm.ToolSchema
}

func (p *scriptedProvider) next(msgs []llm.Message, schemas []llm.ToolSchema) (llm.Message, error) {
	p.prompts = append(p.prompts, append([]llm.Message(nil), msgs...))
	p.schemas = append(p.schemas, schemas)
	if len(p.errs) > 0 {
		err := p.errs[0]
		p.errs = p.errs[1:]
		if err != nil {
			return llm.Message{}, err
		}
	}
	if len(p.responses) == 0 {
		return llm.Message{}, errors.New("no scripted response")
	}
	resp := p.responses[0]
	p.responses = p.responses[1:]
	return resp, nil
}

func (p *scriptedProvider) Chat(_ context.Context, msgs []llm.Message, schemas []llm.ToolSchema, _ string) (llm.Message, error) {
	return p.next(msgs, schemas)
}

func (p *scriptedProvider) ChatStream(_ context.Context, msgs []llm.Message, schemas []llm.ToolSchema, _ string, h llm.StreamHandler) error {
	msg, err := p.next(msgs, schemas)
	if err != nil {
		return err
	}
	if msg.Content != "" {
		h.OnDelta(msg.Content)
	}
	for _, call := range msg.ToolCalls {
		h.OnToolCall(call)
	}
	return nil
}

type recordingObserver struct {
	deltas   []string
	resets   []string
	thoughts []string
}

func (o *recordingObserver) OnDelta(text string)          { o.deltas = append(o.deltas, text) }
func (o *recordingObserver) OnThoughtSummary(text string) { o.thoughts = append(o.thoughts, text) }
func (o *recordingObserver) Reset(rejected string)        { o.resets = append(o.resets, rejected) }

func stepRequest(provider llm.Provider, state State, observation string) StepRequest {
	return StepRequest{
		Provider:    provider,
		Model:       "test-model",
		Spec:        ctfSpec(),
		State:       state,
		Observation: observation,
	}
}

func TestRunStepAppliesValidPatch(t *testing.T) {
	t.Parallel()

	provider := &scriptedProvider{responses: []llm.Message{
		stepCall(`{"reasoning":"cd into rev","state_patch":{"working_dir":"/ctf/rev"},"action":{"tool":"bash","args":{"cmd":"ls"}}}`),
	}}
	state := NewState(ctfSpec().InitialState)

	result, err := RunStep(context.Background(), stepRequest(provider, state, "challenge started"))
	require.NoError(t, err)

	require.Equal(t, 1, result.Attempts)
	require.Equal(t, "/ctf/rev", result.Next.Snapshot()["working_dir"])
	require.Equal(t, "bash", result.Step.Action.Tool)
	require.Equal(t, "cd into rev", result.Step.Reasoning)
	require.Len(t, result.Prompt, 2)

	require.Len(t, provider.schemas[0], 1, "the model sees only the synthetic step tool")
	require.Equal(t, StepToolName, provider.schemas[0][0].Name)
}

func TestRunStepRetriesAfterInvalidPatch(t *testing.T) {
	t.Parallel()

	provider := &scriptedProvider{responses: []llm.Message{
		stepCall(`{"reasoning":"guessing","state_patch":{"scratch":"notes"},"action":{"tool":"bash"}}`),
		stepCall(`{"reasoning":"corrected","state_patch":{"cmd_summary":"ls"},"action":{"tool":"bash"}}`),
	}}
	state := NewState(ctfSpec().InitialState)

	result, err := RunStep(context.Background(), stepRequest(provider, state, "challenge started"))
	require.NoError(t, err)

	require.Equal(t, 2, result.Attempts)
	require.Equal(t, "ls", result.Next.Snapshot()["cmd_summary"])
	require.NotContains(t, result.Next.Snapshot(), "scratch", "the rejected patch must never be applied")

	retry := provider.prompts[1][1].Content
	require.Contains(t, retry, "REJECTED and NOT applied")
	require.Contains(t, retry, CodeUnknownKey)
	require.Contains(t, retry, "scratch")
}

// A rejected attempt must not leak into the next prompt as history: the retry
// prompt carries the same state and the same observation plus a bounded notice.
func TestRunStepRetryPromptDoesNotAccumulateHistory(t *testing.T) {
	t.Parallel()

	provider := &scriptedProvider{responses: []llm.Message{
		stepCall(`{"reasoning":"bad","state_patch":{"alpha_bogus":1}}`),
		stepCall(`{"reasoning":"bad again","state_patch":{"beta_bogus":1}}`),
		stepCall(`{"reasoning":"ok","state_patch":{"cmd_summary":"ls"},"done":true,"result":"done"}`),
	}}
	state := NewState(ctfSpec().InitialState)

	result, err := RunStep(context.Background(), stepRequest(provider, state, "observation"))
	require.NoError(t, err)
	require.Equal(t, 3, result.Attempts)

	for i, prompt := range provider.prompts {
		require.Len(t, prompt, 2, "attempt %d must still be a two-message prompt", i)
		require.Contains(t, prompt[1].Content, `"working_dir":"/ctf"`, "attempt %d must show the unchanged state", i)
	}
	third := provider.prompts[2][1].Content
	require.Contains(t, third, "beta_bogus", "the retry reports the most recent rejection")
	require.NotContains(t, third, "alpha_bogus",
		"earlier rejections must not accumulate: the prompt is regenerated, not appended to")
}

func TestRunStepExhaustsRetriesAndRollsBack(t *testing.T) {
	t.Parallel()

	provider := &scriptedProvider{responses: []llm.Message{
		stepCall(`{"reasoning":"a","state_patch":{"bad":1}}`),
		stepCall(`{"reasoning":"b","state_patch":{"bad":1}}`),
	}}
	state := NewState(ctfSpec().InitialState)

	req := stepRequest(provider, state, "observation")
	req.Config = RunConfig{MaxRetriesPerStep: 1}
	result, err := RunStep(context.Background(), req)

	require.Error(t, err)
	require.ErrorIs(t, err, ErrRetriesExhausted)
	require.Equal(t, 2, result.Attempts)
	require.Equal(t, state.Snapshot(), result.Next.Snapshot(), "state survives an exhausted step untouched")
	require.Equal(t, state.Version(), result.Next.Version())

	var exhausted RetryExhaustedError
	require.ErrorAs(t, err, &exhausted)
	require.Contains(t, err.Error(), CodeUnknownKey)
}

func TestRunStepRetriesMalformedOutput(t *testing.T) {
	t.Parallel()

	provider := &scriptedProvider{responses: []llm.Message{
		{Role: "assistant", Content: "I think I should look around first."},
		stepCall(`{"reasoning":"ok","state_patch":{"cmd_summary":"ls"}}`),
	}}

	result, err := RunStep(context.Background(), stepRequest(provider, NewState(ctfSpec().InitialState), "go"))
	require.NoError(t, err)

	require.Equal(t, 2, result.Attempts)
	require.Contains(t, provider.prompts[1][1].Content, CodeMalformedStep)
	require.Contains(t, provider.prompts[1][1].Content, StepToolName)
}

func TestRunStepPropagatesProviderError(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("provider exploded")
	provider := &scriptedProvider{errs: []error{sentinel}}
	state := NewState(ctfSpec().InitialState)

	result, err := RunStep(context.Background(), stepRequest(provider, state, "go"))

	require.ErrorIs(t, err, sentinel)
	require.Equal(t, state.Snapshot(), result.Next.Snapshot())
}

func TestRunStepRequiresProvider(t *testing.T) {
	t.Parallel()

	state := NewState(map[string]any{"a": "1"})
	result, err := RunStep(context.Background(), StepRequest{State: state})

	require.ErrorIs(t, err, ErrNilProvider)
	require.Equal(t, state.Snapshot(), result.Next.Snapshot())
}

func TestRunStepStreamsAndRollsBackRejectedText(t *testing.T) {
	t.Parallel()

	rejected := "thinking about a bad patch"
	provider := &scriptedProvider{responses: []llm.Message{
		{Role: "assistant", Content: rejected, ToolCalls: []llm.ToolCall{
			{Name: StepToolName, ID: "c1", Args: json.RawMessage(`{"reasoning":"x","state_patch":{"nope":1}}`)},
		}},
		{Role: "assistant", Content: "better", ToolCalls: []llm.ToolCall{
			{Name: StepToolName, ID: "c2", Args: json.RawMessage(`{"reasoning":"x","state_patch":{"cmd_summary":"ls"}}`)},
		}},
	}}

	observer := &recordingObserver{}
	req := stepRequest(provider, NewState(ctfSpec().InitialState), "go")
	req.Live = observer

	result, err := RunStep(context.Background(), req)
	require.NoError(t, err)

	require.Equal(t, []string{rejected, "better"}, observer.deltas)
	require.Equal(t, []string{rejected}, observer.resets, "only the rejected attempt is rolled back")
	require.Equal(t, "ls", result.Next.Snapshot()["cmd_summary"])
}

func TestRunStepSurfacesAdvisoryDiagnostics(t *testing.T) {
	t.Parallel()

	provider := &scriptedProvider{responses: []llm.Message{
		stepCall(`{"reasoning":"resending","state_patch":{"a":"1","b":"2","c":"3"}}`),
	}}
	req := StepRequest{
		Provider:    provider,
		Spec:        Spec{},
		State:       NewState(map[string]any{"a": "1", "b": "2", "c": "3"}),
		Observation: "go",
		Config:      RunConfig{ResendRatio: 0.6},
	}

	result, err := RunStep(context.Background(), req)
	require.NoError(t, err, "advisories do not block the step")
	require.Contains(t, diagnosticCodes(result.Diagnostics), CodeFullStateResend)
}

// End to end over many steps: the state carries the whole trajectory forward
// while each prompt stays the same size, which is the paper's O(T) claim.
func TestRunStepLoopKeepsPromptBounded(t *testing.T) {
	t.Parallel()

	const steps = 100
	spec := Spec{
		Instructions: "Manage the warehouse.",
		Schema: Schema{
			"processed": {Types: []string{TypeInteger}, Required: true},
			"last_item": {Types: []string{TypeString}},
		},
		Actions: []llm.ToolSchema{{Name: "wait", Description: "Do nothing."}},
	}

	responses := make([]llm.Message, 0, steps)
	for i := range steps {
		responses = append(responses, stepCall(fmt.Sprintf(
			`{"reasoning":%q,"state_patch":{"processed":%d,"last_item":"item-%d"},"action":{"tool":"wait"}}`,
			strings.Repeat("deliberating ", 20), i+1, i)))
	}
	provider := &scriptedProvider{responses: responses}

	state := NewState(map[string]any{"processed": 0.0})
	for i := range steps {
		req := StepRequest{
			Provider:    provider,
			Spec:        spec,
			State:       state,
			Observation: fmt.Sprintf("event %d: a shipment arrived at the dock", i),
		}
		result, err := RunStep(context.Background(), req)
		require.NoError(t, err)
		state = result.Next
	}

	require.Equal(t, float64(steps), state.Snapshot()["processed"])
	require.Equal(t, steps, state.Version())

	first, last := promptSize(provider.prompts[0]), promptSize(provider.prompts[steps-1])
	require.InDelta(t, first, last, 32,
		"prompt %d bytes at step 1 vs %d bytes at step %d: size must not track horizon", first, last, steps)
}
