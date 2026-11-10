package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/skillstate"
	"manifold/internal/llm"
	"manifold/internal/tools"
)

// warehouseTool is the stand-in environment for state-mode tests: it reports
// what happened rather than what the world looks like, so the agent has to keep
// the world model in its execution state.
type warehouseTool struct {
	mu      sync.Mutex
	calls   []string
	results []string
}

func (w *warehouseTool) Name() string { return "shelf_op" }

func (w *warehouseTool) JSONSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"op":    map[string]any{"type": "string"},
			"shelf": map[string]any{"type": "string"},
		},
	}
}

func (w *warehouseTool) Call(_ context.Context, raw json.RawMessage) (any, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, string(raw))
	result := "ok"
	if len(w.results) > 0 {
		result = w.results[0]
		w.results = w.results[1:]
	}
	return map[string]any{"result": result}, nil
}

func (w *warehouseTool) callCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.calls)
}

func skillStateStepCall(id, payload string) llm.Message {
	return llm.Message{
		Role:      "assistant",
		ToolCalls: []llm.ToolCall{{Name: skillstate.StepToolName, ID: id, Args: json.RawMessage(payload)}},
	}
}

func warehouseSpec() skillstate.Spec {
	return skillstate.Spec{
		SkillID:      "warehouse",
		Instructions: "Track shelf occupancy.",
		Schema: skillstate.Schema{
			"inventory": {Types: []string{skillstate.TypeObject}, Required: true},
			"processed": {Types: []string{skillstate.TypeInteger}},
		},
		InitialState: map[string]any{"inventory": map[string]any{}},
	}
}

func newSkillStateEngine(t *testing.T, provider llm.Provider, tool tools.Tool) *Engine {
	t.Helper()
	registry := tools.NewRegistry()
	if tool != nil {
		registry.Register(tool)
	}
	return &Engine{
		LLM:               provider,
		Tools:             registry,
		Model:             "test-model",
		MaxSteps:          10,
		System:            "You are a warehouse agent.",
		SkillStateEnabled: true,
		SkillStateSpec:    warehouseSpec(),
	}
}

func TestSkillStateRunAccumulatesStateNotTranscript(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("a", `{"reasoning":"store box on s1","state_patch":{"inventory":{"s1":"box"},"processed":1},"action":{"tool":"shelf_op","args":{"op":"store","shelf":"s1"}}}`),
		skillStateStepCall("b", `{"reasoning":"store crate on s2","state_patch":{"inventory":{"s2":"crate"},"processed":2},"action":{"tool":"shelf_op","args":{"op":"store","shelf":"s2"}}}`),
		skillStateStepCall("c", `{"reasoning":"ship s1","state_patch":{"inventory":{"s1":null},"processed":3},"done":true,"result":"2 shelves handled"}`),
	}}
	tool := &warehouseTool{}
	engine := newSkillStateEngine(t, provider, tool)

	var transitions []SkillStateTransition
	engine.OnSkillState = func(tr SkillStateTransition) { transitions = append(transitions, tr) }

	final, err := engine.Run(context.Background(), "shipment arrived", nil)
	require.NoError(t, err)
	require.Equal(t, "2 shelves handled", final)

	require.Len(t, transitions, 3)
	require.Equal(t, map[string]any{"s1": "box"}, transitions[0].State["inventory"])
	require.Equal(t, map[string]any{"s1": "box", "s2": "crate"}, transitions[1].State["inventory"],
		"state carries forward across steps without a transcript")
	require.Equal(t, map[string]any{"s2": "crate"}, transitions[2].State["inventory"],
		"a nested null deletes only that entry")
	require.Equal(t, 3.0, transitions[2].State["processed"])
	require.Equal(t, 3, transitions[2].Version)

	require.Equal(t, 2, tool.callCount(), "the final step is terminal and dispatches no action")
}

// The defining property: the prompt is rebuilt each step, so it never
// accumulates prior observations, actions, or reasoning.
func TestSkillStateRunPromptStaysBounded(t *testing.T) {
	t.Parallel()

	const steps = 40
	responses := make([]llm.Message, 0, steps+1)
	for i := range steps {
		responses = append(responses, skillStateStepCall(fmt.Sprintf("s%d", i), fmt.Sprintf(
			`{"reasoning":%q,"state_patch":{"inventory":{"s1":"item-%d"},"processed":%d},"action":{"tool":"shelf_op","args":{"op":"store"}}}`,
			strings.Repeat("thinking at length ", 30), i, i+1)))
	}
	responses = append(responses, skillStateStepCall("done", `{"reasoning":"finished","state_patch":{},"done":true,"result":"complete"}`))

	provider := &harnessScriptedProvider{responses: responses}
	tool := &warehouseTool{}
	engine := newSkillStateEngine(t, provider, tool)
	engine.MaxSteps = steps + 1

	final, err := engine.Run(context.Background(), "begin", nil)
	require.NoError(t, err)
	require.Equal(t, "complete", final)
	require.Len(t, provider.calls, steps+1)

	for i, call := range provider.calls {
		require.Len(t, call, 2, "step %d must send exactly the spec and the state/observation turn", i)
	}
	first := promptBytes(provider.calls[0])
	last := promptBytes(provider.calls[steps])
	require.InDelta(t, first, last, 64,
		"prompt was %d bytes at step 0 and %d bytes at step %d", first, last, steps)
}

// Tool output is the next observation and replaces the previous one, so a
// verbose environment cannot grow the prompt either.
func TestSkillStateObservationReplacesRatherThanAccumulates(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("a", `{"reasoning":"x","state_patch":{"processed":1},"action":{"tool":"shelf_op","args":{"op":"a"}}}`),
		skillStateStepCall("b", `{"reasoning":"y","state_patch":{"processed":2},"action":{"tool":"shelf_op","args":{"op":"b"}}}`),
		skillStateStepCall("c", `{"reasoning":"z","state_patch":{},"done":true,"result":"ok"}`),
	}}
	tool := &warehouseTool{results: []string{"FIRST_OBSERVATION", "SECOND_OBSERVATION"}}
	engine := newSkillStateEngine(t, provider, tool)

	_, err := engine.Run(context.Background(), "kickoff", nil)
	require.NoError(t, err)

	require.Contains(t, provider.calls[0][1].Content, "kickoff")
	require.Contains(t, provider.calls[1][1].Content, "FIRST_OBSERVATION")

	third := provider.calls[2][1].Content
	require.Contains(t, third, "SECOND_OBSERVATION")
	require.NotContains(t, third, "FIRST_OBSERVATION", "an earlier observation must not survive into a later prompt")
	require.NotContains(t, third, "kickoff", "the original input is gone once it has been superseded")
}

func TestSkillStateRunRetriesInvalidPatchWithoutDispatchingAction(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("bad", `{"reasoning":"guess","state_patch":{"undeclared":1},"action":{"tool":"shelf_op","args":{"op":"x"}}}`),
		skillStateStepCall("good", `{"reasoning":"fixed","state_patch":{"processed":1},"done":true,"result":"recovered"}`),
	}}
	tool := &warehouseTool{}
	engine := newSkillStateEngine(t, provider, tool)

	final, err := engine.Run(context.Background(), "go", nil)
	require.NoError(t, err)
	require.Equal(t, "recovered", final)

	require.Equal(t, 0, tool.callCount(), "a rejected step must not reach the environment")
	require.Contains(t, provider.calls[1][1].Content, "REJECTED and NOT applied")
}

func TestSkillStateRunSurfacesRetryExhaustion(t *testing.T) {
	t.Parallel()

	responses := make([]llm.Message, 0, 4)
	for i := range 4 {
		responses = append(responses, skillStateStepCall(fmt.Sprintf("b%d", i),
			`{"reasoning":"still wrong","state_patch":{"undeclared":1}}`))
	}
	provider := &harnessScriptedProvider{responses: responses}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})

	_, err := engine.Run(context.Background(), "go", nil)
	require.ErrorIs(t, err, skillstate.ErrRetriesExhausted)
}

func TestSkillStateRunRejectsStepWithNoActionAndNoResult(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("a", `{"reasoning":"idle","state_patch":{"processed":1}}`),
	}}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})

	_, err := engine.Run(context.Background(), "go", nil)
	require.ErrorIs(t, err, ErrSkillStateNoAction)
}

func TestSkillStateRunEnforcesMaxSteps(t *testing.T) {
	t.Parallel()

	responses := make([]llm.Message, 0, 8)
	for i := range 8 {
		responses = append(responses, skillStateStepCall(fmt.Sprintf("s%d", i), fmt.Sprintf(
			`{"reasoning":"looping","state_patch":{"processed":%d},"action":{"tool":"shelf_op","args":{}}}`, i+1)))
	}
	provider := &harnessScriptedProvider{responses: responses}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})
	engine.SkillStateConfig = skillstate.RunConfig{MaxSteps: 3}

	_, err := engine.Run(context.Background(), "go", nil)
	require.ErrorIs(t, err, ErrMaxStepsExceeded)
	require.Len(t, provider.calls, 3)
}

func TestSkillStateRunEmitsAssistantAndToolMessages(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("a", `{"reasoning":"storing the box","state_patch":{"processed":1},"action":{"tool":"shelf_op","args":{"op":"store"}}}`),
		skillStateStepCall("b", `{"reasoning":"all set","state_patch":{},"done":true,"result":"finished"}`),
	}}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})

	var turns []llm.Message
	var assistants []llm.Message
	engine.OnTurnMessage = func(msg llm.Message) { turns = append(turns, msg) }
	engine.OnAssistant = func(msg llm.Message) { assistants = append(assistants, msg) }

	_, err := engine.Run(context.Background(), "go", nil)
	require.NoError(t, err)

	require.Len(t, assistants, 2)
	require.Equal(t, "storing the box", assistants[0].Content, "reasoning reaches telemetry even though it leaves the prompt")
	require.Equal(t, "shelf_op", assistants[0].ToolCalls[0].Name)
	require.Equal(t, "finished", assistants[1].Content)

	roles := make([]string, 0, len(turns))
	for _, msg := range turns {
		roles = append(roles, msg.Role)
	}
	require.Equal(t, []string{"assistant", "tool", "assistant"}, roles)
}

func TestSkillStateRunUsesToolRegistryAsActionSpace(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("a", `{"reasoning":"x","state_patch":{},"done":true,"result":"ok"}`),
	}}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})

	_, err := engine.Run(context.Background(), "go", nil)
	require.NoError(t, err)

	require.Len(t, provider.schemas[0], 1, "the model is offered only the synthetic step tool")
	require.Equal(t, skillstate.StepToolName, provider.schemas[0][0].Name)
	require.Contains(t, provider.calls[0][0].Content, "shelf_op",
		"registry tools are described in the specification instead")
	require.Contains(t, provider.calls[0][0].Content, "Track shelf occupancy.")
	require.Contains(t, provider.calls[0][0].Content, "Current date: ")
}

func TestSkillStateSpecFallsBackToEngineSystemPrompt(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("a", `{"reasoning":"x","state_patch":{},"done":true,"result":"ok"}`),
	}}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})
	engine.SkillStateSpec = skillstate.Spec{}

	_, err := engine.Run(context.Background(), "go", nil)
	require.NoError(t, err)
	require.Contains(t, provider.calls[0][0].Content, "You are a warehouse agent.")
	require.Contains(t, provider.calls[0][0].Content, "Current date: ")
}

func TestSkillStateRunStreamsReasoning(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{streamResponses: []harnessStreamResponse{
		{
			Deltas:    []string{"weigh", "ing options"},
			ToolCalls: []llm.ToolCall{{Name: skillstate.StepToolName, ID: "a", Args: json.RawMessage(`{"reasoning":"x","state_patch":{"processed":1},"done":true,"result":"streamed"}`)}},
		},
	}}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})

	var deltas []string
	engine.OnDelta = func(text string) { deltas = append(deltas, text) }

	final, err := engine.RunStream(context.Background(), "go", nil)
	require.NoError(t, err)
	require.Equal(t, "streamed", final)
	require.Equal(t, []string{"weigh", "ing options"}, deltas)
}

func TestSkillStateRunStreamRollsBackRejectedAttempt(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{streamResponses: []harnessStreamResponse{
		{
			Deltas:    []string{"bad guess"},
			ToolCalls: []llm.ToolCall{{Name: skillstate.StepToolName, ID: "a", Args: json.RawMessage(`{"reasoning":"x","state_patch":{"undeclared":1}}`)}},
		},
		{
			Deltas:    []string{"better"},
			ToolCalls: []llm.ToolCall{{Name: skillstate.StepToolName, ID: "b", Args: json.RawMessage(`{"reasoning":"y","state_patch":{"processed":1},"done":true,"result":"ok"}`)}},
		},
	}}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})

	var rollbacks []string
	engine.OnStreamRollback = func(rejected string) { rollbacks = append(rollbacks, rejected) }

	_, err := engine.RunStream(context.Background(), "go", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"bad guess"}, rollbacks)
}

// Sigma is the whole checkpoint: a resumed run replays completed steps from
// state alone, without re-calling the model or re-running the environment.
func TestSkillStateRunResumesFromCheckpoint(t *testing.T) {
	t.Parallel()

	store := newMemoryCheckpointer()
	tool := &warehouseTool{}

	first := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("a", `{"reasoning":"store","state_patch":{"inventory":{"s1":"box"},"processed":1},"action":{"tool":"shelf_op","args":{"op":"store"}}}`),
		skillStateStepCall("b", `{"reasoning":"boom","state_patch":{"processed":2},"action":{"tool":"explode","args":{}}}`),
	}}
	engine := newSkillStateEngine(t, first, tool)
	engine.Checkpointer = store

	_, err := engine.Run(context.Background(), "go", nil)
	require.Error(t, err, "the second step selects an action outside the registry")
	require.Equal(t, 1, tool.callCount())

	// Resume: step 0 replays from its checkpoint, so only step 1 reaches the model.
	second := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("b2", `{"reasoning":"recovered","state_patch":{"inventory":{"s2":"crate"},"processed":2},"done":true,"result":"resumed"}`),
	}}
	resumed := newSkillStateEngine(t, second, tool)
	resumed.Checkpointer = store

	var transitions []SkillStateTransition
	resumed.OnSkillState = func(tr SkillStateTransition) { transitions = append(transitions, tr) }

	final, err := resumed.Run(context.Background(), "go", nil)
	require.NoError(t, err)
	require.Equal(t, "resumed", final)

	require.Len(t, second.calls, 1, "the completed step is replayed, not re-inferred")
	require.Equal(t, 1, tool.callCount(), "the completed step's action is not re-executed")
	require.Equal(t, map[string]any{"s1": "box", "s2": "crate"}, transitions[0].State["inventory"],
		"restored state carries the first step's writes forward")
}

func TestSkillStateRunReportsBoundedContextMetrics(t *testing.T) {
	t.Parallel()

	provider := &harnessScriptedProvider{responses: []llm.Message{
		skillStateStepCall("a", `{"reasoning":"x","state_patch":{"processed":1},"action":{"tool":"shelf_op","args":{}}}`),
		skillStateStepCall("b", `{"reasoning":"y","state_patch":{},"done":true,"result":"ok"}`),
	}}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})

	var snapshots []LLMRequestSnapshot
	engine.OnLLMRequest = func(snap LLMRequestSnapshot) { snapshots = append(snapshots, snap) }

	_, err := engine.Run(context.Background(), "go", nil)
	require.NoError(t, err)

	require.Len(t, snapshots, 2)
	for i, snap := range snapshots {
		require.Len(t, snap.Messages, 2, "snapshot %d", i)
		require.Len(t, snap.Tools, 1)
		require.Equal(t, skillstate.StepToolName, snap.Tools[0].Name)
	}
}

func promptBytes(msgs []llm.Message) int {
	total := 0
	for _, msg := range msgs {
		total += len(msg.Content)
	}
	return total
}

// memoryCheckpointer is an in-process RunCheckpointer for resumability tests.
type memoryCheckpointer struct {
	mu     sync.Mutex
	values map[string][]byte
}

func newMemoryCheckpointer() *memoryCheckpointer {
	return &memoryCheckpointer{values: map[string][]byte{}}
}

func (c *memoryCheckpointer) Save(_ context.Context, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.values[key] = raw
	return nil
}

func (c *memoryCheckpointer) Load(_ context.Context, key string, target any) (bool, error) {
	c.mu.Lock()
	raw, ok := c.values[key]
	c.mu.Unlock()
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return false, err
	}
	return true, nil
}

var _ RunCheckpointer = (*memoryCheckpointer)(nil)
