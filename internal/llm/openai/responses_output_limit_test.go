package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/llm"
)

const (
	limitToolStart = `{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"call_1","name":"write","arguments":""}}`
	limitToolDone  = `{"type":"response.function_call_arguments.done","output_index":0,"arguments":"{\"path\":\"a\"}"}`
	limitCompleted = `{"type":"response.completed","response":{"id":"resp_ok","status":"completed","usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`
)

func limitIncomplete(reasoning int) string {
	return fmt.Sprintf(`{"type":"response.incomplete","response":{"id":"resp_limit","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":31645,"output_tokens":16384,"total_tokens":48029,"output_tokens_details":{"reasoning_tokens":%d}}}}`, reasoning)
}

type limitRun struct {
	bodies  []map[string]any
	reports []llm.AttemptReport
	phases  []llm.InferencePhase
	handler *recoveryStreamHandler
	err     error
}

// runLimited serves one scripted response per request and records what the
// client sent and reported.
func runLimited(t *testing.T, extra map[string]any, rec *llm.InferenceRecovery, script ...[]string) limitRun {
	t.Helper()
	var mu sync.Mutex
	var run limitRun
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		// Token counting shares the server; only generation is scripted.
		if !strings.HasSuffix(r.URL.Path, "/responses") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"response.input_tokens","input_tokens":10}`))
			return
		}
		mu.Lock()
		n := len(run.bodies)
		run.bodies = append(run.bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_%d\",\"status\":\"in_progress\"}}\n\n", n)
		if n < len(script) {
			for _, event := range script[n] {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
			}
		}
	}))
	t.Cleanup(server.Close)
	httpClient, err := openAICloudTestClient(server.URL)
	require.NoError(t, err)
	client := New(config.OpenAIConfig{APIKey: "test", BaseURL: config.OpenAIAPIV1BaseURL, Model: "m", API: "responses", ExtraParams: extra}, httpClient)
	if rec == nil {
		rec = &llm.InferenceRecovery{}
	}
	rec.OnAttempt = func(report llm.AttemptReport) { run.reports = append(run.reports, report) }
	rec.OnPhase = func(phase llm.InferencePhase) { run.phases = append(run.phases, phase) }
	run.handler = &recoveryStreamHandler{}
	msgs := []llm.Message{{Role: "system", Content: "Be helpful."}, {Role: "user", Content: "Write the report."}}
	tools := []llm.ToolSchema{{Name: "write", Description: "write a file", Parameters: map[string]any{"type": "object"}}}
	run.err = client.ChatStream(llm.WithInferenceRecovery(t.Context(), rec), msgs, tools, "m", run.handler)
	return run
}

func bodyEffort(body map[string]any) string {
	reasoning, _ := body["reasoning"].(map[string]any)
	effort, _ := reasoning["effort"].(string)
	return effort
}

func bodyInstructions(body map[string]any) string {
	text, _ := body["instructions"].(string)
	return text
}

// The incident: reasoning alone used the provider's whole allowance, three
// times in a row. Each request must differ from the one that failed, the
// caller's configuration must not be raised, and nothing may reach tools.
func TestOutputLimitReasoningOnlyEscalates(t *testing.T) {
	t.Parallel()
	exhausted := []string{`{"type":"response.reasoning_summary_text.delta","summary_index":0,"delta":"Thinking"}`, limitIncomplete(16384)}
	run := runLimited(t, map[string]any{"reasoning": map[string]any{"effort": "high"}}, nil, exhausted, exhausted, exhausted)

	limit, ok := llm.AsOutputLimit(run.err)
	require.True(t, ok, "%v", run.err)
	assert.Equal(t, llm.OutputLimitReasoning, limit.Kind)
	assert.True(t, limit.ProviderLimit, "the request set no limit, so the provider did")
	assert.Equal(t, 16384, limit.ReasoningTokens)
	assert.Contains(t, run.err.Error(), "max_output_tokens")
	require.Len(t, run.bodies, 3)
	assert.Equal(t, []string{"high", "medium", "low"}, []string{bodyEffort(run.bodies[0]), bodyEffort(run.bodies[1]), bodyEffort(run.bodies[2])})
	assert.Equal(t, "Be helpful.", bodyInstructions(run.bodies[0]))
	assert.Contains(t, bodyInstructions(run.bodies[1]), hintLessReasoning)
	assert.Contains(t, bodyInstructions(run.bodies[2]), hintMinimalStep)
	for _, body := range run.bodies {
		assert.NotContains(t, body, "max_output_tokens", "recovery must not raise the output limit")
	}
	assert.Empty(t, run.handler.calls)
	assert.Empty(t, run.handler.signatures)

	require.Len(t, run.reports, 3)
	assert.Equal(t, []llm.RecoveryStrategy{llm.RecoveryNone, llm.RecoveryReduceReasoning, llm.RecoveryMinimalStep},
		[]llm.RecoveryStrategy{run.reports[0].Strategy, run.reports[1].Strategy, run.reports[2].Strategy})
	assert.True(t, run.reports[0].WillRetry)
	assert.False(t, run.reports[2].WillRetry)
	assert.Equal(t, 16384, run.reports[0].OutputTokens)
	assert.Equal(t, "max_output_tokens", run.reports[0].StopReason)
	assert.Equal(t, []llm.InferencePhase{llm.PhaseWaitingProvider, llm.PhaseReasoning, llm.PhaseRecoveringOutput, llm.PhaseReasoning, llm.PhaseRecoveringOutput, llm.PhaseReasoning}, run.phases)
}

// A cut-off tool call never executes. The retry asks for smaller calls.
func TestOutputLimitOversizedToolCallIsSplit(t *testing.T) {
	t.Parallel()
	truncated := []string{limitToolStart, `{"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"path\":\"a\",\"content\":\"very long"}`, limitIncomplete(200)}
	run := runLimited(t, nil, nil, truncated, []string{limitToolStart, limitToolDone, limitCompleted})

	require.NoError(t, run.err)
	require.Len(t, run.bodies, 2)
	assert.Contains(t, bodyInstructions(run.bodies[1]), hintSplitCalls)
	require.Len(t, run.handler.calls, 1, "only the complete call may be delivered")
	assert.JSONEq(t, `{"path":"a"}`, string(run.handler.calls[0].Args))
	require.Len(t, run.reports, 2)
	assert.Equal(t, llm.OutputLimitToolArguments, run.reports[0].OutputLimit.Kind)
	assert.Equal(t, 1, run.reports[0].PendingToolCalls)
	assert.Positive(t, run.reports[0].ToolArgBytes)
	assert.Contains(t, run.phases, llm.PhaseGeneratingToolArg)
}

// A call that finished before the cap is kept; the cut-off one is dropped.
func TestOutputLimitKeepsCompletedCallsOnly(t *testing.T) {
	t.Parallel()
	second := `{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","call_id":"call_2","name":"write","arguments":""}}`
	run := runLimited(t, nil, nil, []string{limitToolStart, limitToolDone, second,
		`{"type":"response.function_call_arguments.done","output_index":1,"arguments":"{\"path\":\"b\",\"content\":\"cut"}`, limitIncomplete(0)})

	require.NoError(t, run.err)
	require.Len(t, run.bodies, 1, "a delivered tool call must not be requested again")
	require.Len(t, run.handler.calls, 1)
	assert.Equal(t, "call_1", run.handler.calls[0].ID)
	require.Len(t, run.reports, 1)
	assert.Equal(t, llm.RecoveryAcceptCompleted, run.reports[0].Strategy)
}

// Partial answer text is continued, not replayed.
func TestOutputLimitContinuesPartialText(t *testing.T) {
	t.Parallel()
	run := runLimited(t, nil, nil,
		[]string{`{"type":"response.output_text.delta","delta":"The report begins"}`, limitIncomplete(0)},
		[]string{`{"type":"response.output_text.delta","delta":" and ends."}`, limitCompleted})

	require.NoError(t, run.err)
	assert.Equal(t, []string{"The report begins", " and ends."}, run.handler.deltas)
	require.Len(t, run.bodies, 2)
	raw, err := json.Marshal(run.bodies[1]["input"])
	require.NoError(t, err)
	assert.Contains(t, string(raw), "The report begins")
	assert.Contains(t, string(raw), hintContinueText)
	assert.Equal(t, bodyInstructions(run.bodies[0]), bodyInstructions(run.bodies[1]))
	assert.Equal(t, llm.OutputLimitText, run.reports[0].OutputLimit.Kind)
	assert.Equal(t, llm.RecoveryContinueText, run.reports[1].Strategy)
}

// A reclaimed task starts from the level its earlier attempts reached and
// spends no more requests than the caller still allows.
func TestOutputLimitResumesAtThePersistedLevel(t *testing.T) {
	t.Parallel()
	exhausted := []string{limitIncomplete(16384)}
	run := runLimited(t, map[string]any{"reasoning": map[string]any{"effort": "medium"}},
		&llm.InferenceRecovery{Level: 2, LastKind: llm.OutputLimitReasoning, Attempts: 1, Step: 14, StepTry: 3}, exhausted, exhausted)

	_, ok := llm.AsOutputLimit(run.err)
	require.True(t, ok)
	require.Len(t, run.bodies, 1, "the persisted budget allowed one request")
	assert.Equal(t, "low", bodyEffort(run.bodies[0]))
	assert.Contains(t, bodyInstructions(run.bodies[0]), hintMinimalStep)
	assert.Equal(t, llm.RecoveryMinimalStep, run.reports[0].Strategy)
	assert.Equal(t, llm.PhaseRecoveringOutput, run.phases[0])
}

func TestOutputLimitLeavesAnUnsetEffortAlone(t *testing.T) {
	t.Parallel()
	run := runLimited(t, map[string]any{"max_output_tokens": 4096}, nil, []string{limitIncomplete(4096)}, []string{limitToolStart, limitToolDone, limitCompleted})
	require.NoError(t, run.err)
	require.Len(t, run.bodies, 2)
	assert.Empty(t, bodyEffort(run.bodies[1]))
	assert.EqualValues(t, 4096, run.bodies[1]["max_output_tokens"])
	require.NotNil(t, run.reports[0].OutputLimit)
	assert.False(t, run.reports[0].OutputLimit.ProviderLimit)
}

func TestOutputLimitStopsOnCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	state := newResponsesStreamState()
	cancel()
	require.ErrorIs(t, waitResponsesStreamRetry(ctx, 0), context.Canceled)
	assert.False(t, state.outputLimited())
	assert.False(t, strings.Contains(hintContinueText, "\n"))
}
