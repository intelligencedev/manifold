package harness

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
	responses       []llm.Message
	calls           [][]llm.Message
	streamResponses []streamResponse
	streamCalls     [][]llm.Message
}

func inferenceRequest(provider llm.Provider, history []HarnessMessage, schemas []llm.ToolSchema, cfg RunConfig) InferenceRequest {
	return InferenceRequest{
		Provider: provider,
		History:  history,
		Schemas:  schemas,
		Model:    "model",
		Config:   cfg,
	}
}

type streamResponse struct {
	Deltas           []string
	ToolCalls        []llm.ToolCall
	Images           []llm.GeneratedImage
	ThoughtSummaries []string
	ThoughtSignature string
	Err              error
}

func (p *scriptedProvider) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	p.calls = append(p.calls, append([]llm.Message(nil), msgs...))
	if len(p.responses) == 0 {
		return llm.Message{}, errors.New("no scripted response")
	}
	resp := p.responses[0]
	p.responses = p.responses[1:]
	return resp, nil
}

func (p *scriptedProvider) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string, h llm.StreamHandler) error {
	p.streamCalls = append(p.streamCalls, append([]llm.Message(nil), msgs...))
	if len(p.streamResponses) == 0 {
		return errors.New("no scripted stream response")
	}
	resp := p.streamResponses[0]
	p.streamResponses = p.streamResponses[1:]
	if resp.Err != nil {
		return resp.Err
	}
	for _, summary := range resp.ThoughtSummaries {
		h.OnThoughtSummary(summary)
	}
	for _, delta := range resp.Deltas {
		h.OnDelta(delta)
	}
	for _, toolCall := range resp.ToolCalls {
		h.OnToolCall(toolCall)
	}
	for _, image := range resp.Images {
		h.OnImage(image)
	}
	if resp.ThoughtSignature != "" {
		h.OnThoughtSignature(resp.ThoughtSignature)
	}
	return nil
}

type recordingStreamObserver struct {
	deltas    []string
	summaries []string
	resets    []string
}

func (o *recordingStreamObserver) OnDelta(delta string) { o.deltas = append(o.deltas, delta) }
func (o *recordingStreamObserver) OnThoughtSummary(s string) {
	o.summaries = append(o.summaries, s)
}
func (o *recordingStreamObserver) Reset(rejected string) { o.resets = append(o.resets, rejected) }

func TestRunStreamInferenceForwardsDeltasLiveWithoutRetry(t *testing.T) {
	provider := &scriptedProvider{streamResponses: []streamResponse{
		{Deltas: []string{"Hello. ", "How are you?"}, ThoughtSummaries: []string{"greeting"}},
	}}
	cfg := RunConfig{Mode: ModeGuardedChat, MaxRetriesPerStep: 1}
	obs := &recordingStreamObserver{}
	req := inferenceRequest(provider, WrapMessages([]llm.Message{{Role: "user", Content: "hi"}}), []llm.ToolSchema{{Name: "known_tool"}}, cfg)
	req.Live = obs

	result, err := RunStreamInference(context.Background(), req)

	require.NoError(t, err)
	require.True(t, result.Streamed)
	require.Equal(t, []string{"Hello. ", "How are you?"}, obs.deltas)
	require.Equal(t, []string{"greeting"}, obs.summaries)
	require.Empty(t, obs.resets)
}

func TestRunStreamInferenceForwardsRejectedDeltasThenRollsBackBeforeRetry(t *testing.T) {
	provider := &scriptedProvider{streamResponses: []streamResponse{
		{Deltas: []string{"bad ", "text"}, ToolCalls: []llm.ToolCall{{Name: "missing_tool", Args: json.RawMessage(`{}`)}}},
		{Deltas: []string{"accepted ", "text"}},
	}}
	cfg := RunConfig{Mode: ModeGuardedChat, MaxRetriesPerStep: 1}
	obs := &recordingStreamObserver{}
	req := inferenceRequest(provider, WrapMessages([]llm.Message{{Role: "user", Content: "go"}}), []llm.ToolSchema{{Name: "known_tool"}}, cfg)
	req.Live = obs

	result, err := RunStreamInference(context.Background(), req)

	require.NoError(t, err)
	require.True(t, result.Streamed)
	// The rejected attempt streams live, then is rolled back, then the accepted
	// attempt streams live.
	require.Equal(t, []string{"bad ", "text", "accepted ", "text"}, obs.deltas)
	require.Equal(t, []string{"bad text"}, obs.resets)
	require.Equal(t, "accepted text", result.Message.Content)
}

func TestSerializeMessagesStripsHarnessMetadata(t *testing.T) {
	messages := []HarnessMessage{
		{
			Message: llm.Message{Role: "user", Content: "hello"},
			Meta:    MessageMeta{Type: MessageTypeNudge, StepIndex: 3},
		},
	}

	serialized := SerializeMessages(messages)

	require.Equal(t, []llm.Message{{Role: "user", Content: "hello"}}, serialized)
}

func TestValidatorGuardedChatAllowsFinalText(t *testing.T) {
	validator := NewResponseValidator(RunConfig{Mode: ModeGuardedChat}, nil)

	result := validator.Validate(llm.Message{Role: "assistant", Content: "done"}, nil)

	require.True(t, result.Valid)
}

func TestValidatorRejectsUnknownTool(t *testing.T) {
	validator := NewResponseValidator(RunConfig{Mode: ModeGuardedChat}, []llm.ToolSchema{{Name: "known_tool"}})

	result := validator.Validate(llm.Message{
		Role: "assistant",
		ToolCalls: []llm.ToolCall{{
			Name: "missing_tool",
			Args: json.RawMessage(`{}`),
		}},
	}, nil)

	require.False(t, result.Valid)
	require.Equal(t, ValidationReasonUnknownTool, result.Reason)
	require.Equal(t, []string{"missing_tool"}, result.UnknownTools)
	require.Contains(t, result.Nudge, "known_tool")
}

func TestRunInferenceNudgesWorkflowTextThenAcceptsToolCall(t *testing.T) {
	provider := &scriptedProvider{responses: []llm.Message{
		{Role: "assistant", Content: "I can answer directly."},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: "lookup", Args: json.RawMessage(`{"query":"x"}`)}}},
	}}
	cfg := RunConfig{
		Mode:              ModeWorkflow,
		MaxRetriesPerStep: 1,
		Workflow:          WorkflowConfig{TerminalTools: []string{"agent_response"}},
	}

	result, err := RunInference(context.Background(), inferenceRequest(provider, WrapMessages([]llm.Message{{Role: "user", Content: "go"}}), []llm.ToolSchema{{Name: "lookup"}}, cfg))

	require.NoError(t, err)
	require.Equal(t, 2, result.Attempts)
	require.Len(t, provider.calls, 2)
	require.Len(t, provider.calls[1], 3)
	require.Equal(t, "user", provider.calls[1][2].Role)
	require.Contains(t, provider.calls[1][2].Content, "Do not answer with bare text")
	require.Len(t, result.Message.ToolCalls, 1)
}

func TestRunInferencePairsRejectedToolCallWithOutputBeforeRetry(t *testing.T) {
	provider := &scriptedProvider{responses: []llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: "agent_response", ID: "call_terminal", Args: json.RawMessage(`{"text":"too soon"}`)}}},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: "lookup", ID: "call_lookup", Args: json.RawMessage(`{"query":"x"}`)}}},
	}}
	cfg := RunConfig{
		Mode:              ModeWorkflow,
		MaxRetriesPerStep: 1,
		Workflow: WorkflowConfig{
			RequiredSteps: []string{"lookup"},
			TerminalTools: []string{"agent_response"},
		},
	}

	result, err := RunInference(context.Background(), inferenceRequest(provider, WrapMessages([]llm.Message{{Role: "user", Content: "go"}}), []llm.ToolSchema{{Name: "lookup"}, {Name: "agent_response"}}, cfg))

	require.NoError(t, err)
	require.Equal(t, 2, result.Attempts)
	require.Len(t, provider.calls, 2)
	require.Len(t, provider.calls[1], 4)
	require.Equal(t, "assistant", provider.calls[1][1].Role)
	require.Equal(t, "call_terminal", provider.calls[1][1].ToolCalls[0].ID)
	require.Equal(t, "tool", provider.calls[1][2].Role)
	require.Equal(t, "call_terminal", provider.calls[1][2].ToolID)
	require.Contains(t, provider.calls[1][2].Content, "Tool call rejected by harness")
	require.Equal(t, "user", provider.calls[1][3].Role)
	require.Contains(t, provider.calls[1][3].Content, "cannot be called yet")
	require.Equal(t, "lookup", result.Message.ToolCalls[0].Name)
}

func TestRunInferenceRescuesEmbeddedToolCallJSONWhenEnabled(t *testing.T) {
	provider := &scriptedProvider{responses: []llm.Message{
		{Role: "assistant", Content: `{"tool":"lookup","args":{"query":"forge"}}`},
	}}
	cfg := RunConfig{
		Mode:          ModeWorkflow,
		RescueEnabled: true,
		Workflow:      WorkflowConfig{TerminalTools: []string{"agent_response"}},
	}

	result, err := RunInference(context.Background(), inferenceRequest(provider, WrapMessages([]llm.Message{{Role: "user", Content: "go"}}), []llm.ToolSchema{{Name: "lookup"}}, cfg))

	require.NoError(t, err)
	require.Len(t, result.Message.ToolCalls, 1)
	require.Equal(t, "lookup", result.Message.ToolCalls[0].Name)
	require.JSONEq(t, `{"query":"forge"}`, string(result.Message.ToolCalls[0].Args))
	require.Empty(t, result.Message.Content)
}

func TestRunInferenceDoesNotRescueEmbeddedToolCallJSONWhenDisabled(t *testing.T) {
	provider := &scriptedProvider{responses: []llm.Message{
		{Role: "assistant", Content: `{"tool":"lookup","args":{"query":"forge"}}`},
		{Role: "assistant", Content: `{"tool":"lookup","args":{"query":"forge"}}`},
	}}
	cfg := RunConfig{
		Mode:              ModeWorkflow,
		RescueEnabled:     false,
		MaxRetriesPerStep: 1,
		Workflow:          WorkflowConfig{TerminalTools: []string{"agent_response"}},
	}

	_, err := RunInference(context.Background(), inferenceRequest(provider, nil, []llm.ToolSchema{{Name: "lookup"}}, cfg))

	require.ErrorIs(t, err, ErrValidationRetriesExhausted)
}

func TestRunInferenceReturnsRetryExhaustion(t *testing.T) {
	provider := &scriptedProvider{responses: []llm.Message{
		{Role: "assistant", Content: "text one"},
		{Role: "assistant", Content: "text two"},
	}}
	cfg := RunConfig{Mode: ModeWorkflow, MaxRetriesPerStep: 1}

	_, err := RunInference(context.Background(), inferenceRequest(provider, nil, []llm.ToolSchema{{Name: "lookup"}}, cfg))

	require.ErrorIs(t, err, ErrValidationRetriesExhausted)
	var exhausted RetryExhaustedError
	require.ErrorAs(t, err, &exhausted)
	require.Equal(t, 2, exhausted.Attempts)
	require.Equal(t, ValidationReasonBareTextInWorkflow, exhausted.Last.Reason)
}

func TestRunStreamInferenceNudgesThenReturnsAcceptedStream(t *testing.T) {
	provider := &scriptedProvider{streamResponses: []streamResponse{
		{ToolCalls: []llm.ToolCall{{Name: "missing_tool", Args: json.RawMessage(`{}`)}}},
		{
			Deltas:           []string{"accepted ", "text"},
			ThoughtSummaries: []string{"summary"},
			ThoughtSignature: "signature",
		},
	}}
	cfg := RunConfig{Mode: ModeGuardedChat, MaxRetriesPerStep: 1}

	result, err := RunStreamInference(context.Background(), inferenceRequest(provider, WrapMessages([]llm.Message{{Role: "user", Content: "go"}}), []llm.ToolSchema{{Name: "known_tool"}}, cfg))

	require.NoError(t, err)
	require.Equal(t, 2, result.Attempts)
	require.Equal(t, "accepted text", result.Message.Content)
	require.Equal(t, []string{"accepted ", "text"}, result.Deltas)
	require.Equal(t, []string{"summary"}, result.ThoughtSummaries)
	require.Equal(t, "signature", result.Message.ThoughtSignature)
	require.Len(t, provider.streamCalls, 2)
	require.Contains(t, provider.streamCalls[1][len(provider.streamCalls[1])-1].Content, "unavailable tool")
}

func TestRunStreamInferencePairsRejectedToolCallWithOutputBeforeRetry(t *testing.T) {
	provider := &scriptedProvider{streamResponses: []streamResponse{
		{ToolCalls: []llm.ToolCall{{Name: "agent_response", ID: "call_terminal", Args: json.RawMessage(`{"text":"too soon"}`)}}},
		{ToolCalls: []llm.ToolCall{{Name: "lookup", ID: "call_lookup", Args: json.RawMessage(`{"query":"x"}`)}}},
	}}
	cfg := RunConfig{
		Mode:              ModeWorkflow,
		MaxRetriesPerStep: 1,
		Workflow: WorkflowConfig{
			RequiredSteps: []string{"lookup"},
			TerminalTools: []string{"agent_response"},
		},
	}

	result, err := RunStreamInference(context.Background(), inferenceRequest(provider, WrapMessages([]llm.Message{{Role: "user", Content: "go"}}), []llm.ToolSchema{{Name: "lookup"}, {Name: "agent_response"}}, cfg))

	require.NoError(t, err)
	require.Equal(t, 2, result.Attempts)
	require.Len(t, provider.streamCalls, 2)
	require.Len(t, provider.streamCalls[1], 4)
	require.Equal(t, "assistant", provider.streamCalls[1][1].Role)
	require.Equal(t, "call_terminal", provider.streamCalls[1][1].ToolCalls[0].ID)
	require.Equal(t, "tool", provider.streamCalls[1][2].Role)
	require.Equal(t, "call_terminal", provider.streamCalls[1][2].ToolID)
	require.Contains(t, provider.streamCalls[1][2].Content, "Tool call rejected by harness")
	require.Equal(t, "user", provider.streamCalls[1][3].Role)
	require.Contains(t, provider.streamCalls[1][3].Content, "cannot be called yet")
	require.Equal(t, "lookup", result.Message.ToolCalls[0].Name)
}

func TestStepEnforcerBlocksTerminalUntilRequiredStepsComplete(t *testing.T) {
	tracker := NewStepTracker()
	enforcer := NewStepEnforcer(WorkflowConfig{
		RequiredSteps: []string{"search"},
		TerminalTools: []string{"agent_response"},
	})

	check := enforcer.Check([]llm.ToolCall{{Name: "agent_response", Args: json.RawMessage(`{"text":"done"}`)}}, tracker)

	require.False(t, check.OK)
	require.Equal(t, ValidationReasonRequiredStepMissing, check.Reason)
	require.Equal(t, []string{"search"}, check.MissingSteps)

	tracker.RecordSuccess(llm.ToolCall{Name: "search", Args: json.RawMessage(`{"query":"forge"}`)})
	check = enforcer.Check([]llm.ToolCall{{Name: "agent_response", Args: json.RawMessage(`{"text":"done"}`)}}, tracker)

	require.True(t, check.OK)
}

func TestCompactMessagesDropsOldNudgesAndKeepsRecentStep(t *testing.T) {
	tracker := NewStepTracker()
	tracker.RecordSuccess(llm.ToolCall{Name: "search", ID: "call-search", Args: json.RawMessage(`{"query":"forge"}`)})
	messages := []HarnessMessage{
		{Message: llm.Message{Role: "system", Content: "system"}, Meta: MessageMeta{Type: MessageTypePrompt}},
		{Message: llm.Message{Role: "user", Content: "current request"}, Meta: MessageMeta{Type: MessageTypePrompt}},
		{Message: llm.Message{Role: "assistant", Content: "old text answer"}, Meta: MessageMeta{Type: MessageTypeAssistant, StepIndex: 0}},
		{Message: llm.Message{Role: "user", Content: "old retry nudge"}, Meta: MessageMeta{Type: MessageTypeNudge, StepIndex: 0}},
		{Message: llm.Message{
			Role: "assistant",
			ToolCalls: []llm.ToolCall{{
				Name: "search",
				ID:   "call-search",
				Args: json.RawMessage(`{"query":"forge"}`),
			}},
			ThoughtSignature: "sig",
		}, Meta: MessageMeta{Type: MessageTypeAssistant, StepIndex: 0}},
		{Message: llm.Message{Role: "tool", ToolID: "call-search", Content: strings.Repeat("result ", 200)}, Meta: MessageMeta{Type: MessageTypeTool, StepIndex: 0, ToolName: "search", ToolCallID: "call-search"}},
		{Message: llm.Message{Role: "assistant", Content: "recent text"}, Meta: MessageMeta{Type: MessageTypeAssistant, StepIndex: 1}},
	}

	result := CompactMessages(messages, CompactConfig{
		Enabled:             true,
		KeepRecentSteps:     1,
		ContextWindowTokens: 100,
		PhaseThresholds:     []float64{0.01, 0.02, 0.03},
		PerMessageRunes:     128,
	}, tracker)

	require.True(t, result.Changed)
	require.Equal(t, 3, result.Phase)
	require.Equal(t, 1, result.DroppedNudges)
	require.Equal(t, 1, result.CompactedToolResults)
	require.Equal(t, 1, result.CompactedAssistantMessages)
	require.Equal(t, "system", result.Messages[0].Message.Content)
	require.Equal(t, "current request", result.Messages[1].Message.Content)
	require.NotEqual(t, MessageTypeCompact, result.Messages[2].Meta.Type)

	var sawOldNudge bool
	var sawCompactedTool bool
	var sawRecentText bool
	var sawToolCallSkeleton bool
	for _, message := range result.Messages {
		if message.Message.Content == "old retry nudge" {
			sawOldNudge = true
		}
		if strings.Contains(message.Message.Content, "[COMPACTED tool result: search id=call-search]") {
			sawCompactedTool = true
		}
		if message.Message.Content == "recent text" {
			sawRecentText = true
		}
		if len(message.Message.ToolCalls) == 1 && message.Message.ToolCalls[0].ID == "call-search" && message.Message.ThoughtSignature == "sig" {
			sawToolCallSkeleton = true
		}
	}
	require.False(t, sawOldNudge)
	require.True(t, sawCompactedTool)
	require.True(t, sawRecentText)
	require.True(t, sawToolCallSkeleton)
}

func TestCompactMessagesKeepsRuntimeContextOnCurrentPrompt(t *testing.T) {
	tracker := NewStepTracker()
	messages := []HarnessMessage{
		{Message: llm.Message{Role: "system", Content: "system"}, Meta: MessageMeta{Type: MessageTypePrompt}},
		{Message: llm.Message{Role: "user", Content: "prior request"}, Meta: MessageMeta{Type: MessageTypePrompt}},
		{Message: llm.Message{Role: "user", Content: "[RUNTIME CONTEXT]\nruntime memory\n\ncurrent request"}, Meta: MessageMeta{Type: MessageTypePrompt}},
		{Message: llm.Message{Role: "assistant", Content: strings.Repeat("old answer ", 200)}, Meta: MessageMeta{Type: MessageTypeAssistant, StepIndex: 0}},
		{Message: llm.Message{Role: "tool", ToolID: "call-search", Content: strings.Repeat("result ", 200)}, Meta: MessageMeta{Type: MessageTypeTool, StepIndex: 0}},
	}

	result := CompactMessages(messages, CompactConfig{
		Enabled:             true,
		KeepRecentSteps:     0,
		ContextWindowTokens: 80,
		PhaseThresholds:     []float64{0.01, 0.02, 0.03},
		PerMessageRunes:     64,
	}, tracker)

	require.True(t, result.Changed)
	require.GreaterOrEqual(t, len(result.Messages), 3)
	require.Equal(t, "system", result.Messages[0].Message.Content)
	var current string
	for _, message := range result.Messages {
		if message.Meta.Type == MessageTypePrompt && message.Message.Role == "user" && strings.Contains(message.Message.Content, "current request") {
			current = message.Message.Content
			break
		}
	}
	require.Contains(t, current, "[RUNTIME CONTEXT]")
	require.Contains(t, current, "runtime memory")
	require.Contains(t, current, "current request")
}

func TestCompactMessagesDoesNotEraseAuthoritativeStepState(t *testing.T) {
	tracker := NewStepTracker()
	tracker.RecordSuccess(llm.ToolCall{Name: "search", ID: "call-search", Args: json.RawMessage(`{"url":"https://example.com"}`)})
	messages := []HarnessMessage{
		{Message: llm.Message{Role: "user", Content: "fetch it"}, Meta: MessageMeta{Type: MessageTypePrompt}},
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: "search", ID: "call-search", Args: json.RawMessage(`{"url":"https://example.com"}`)}}}, Meta: MessageMeta{Type: MessageTypeAssistant, StepIndex: 0}},
		{Message: llm.Message{Role: "tool", ToolID: "call-search", Content: strings.Repeat("large ", 200)}, Meta: MessageMeta{Type: MessageTypeTool, StepIndex: 0, ToolName: "search", ToolCallID: "call-search"}},
	}

	_ = CompactMessages(messages, CompactConfig{
		Enabled:             true,
		KeepRecentSteps:     0,
		ContextWindowTokens: 80,
		PhaseThresholds:     []float64{0.01, 0.02, 0.03},
	}, tracker)
	check := NewStepEnforcer(WorkflowConfig{
		ToolPrerequisites: map[string][]Prerequisite{
			"fetch": {{Tool: "search", MatchArg: "url"}},
		},
	}).Check([]llm.ToolCall{{Name: "fetch", Args: json.RawMessage(`{"url":"https://example.com"}`)}}, tracker)

	require.True(t, check.OK)
}

func TestStepEnforcerChecksNameOnlyPrerequisite(t *testing.T) {
	enforcer := NewStepEnforcer(WorkflowConfig{
		ToolPrerequisites: map[string][]Prerequisite{
			"summarize": {{Tool: "search"}},
		},
	})

	check := enforcer.Check([]llm.ToolCall{{Name: "summarize", Args: json.RawMessage(`{}`)}}, NewStepTracker())

	require.False(t, check.OK)
	require.Equal(t, ValidationReasonPrerequisiteMissing, check.Reason)

	tracker := NewStepTracker()
	tracker.RecordSuccess(llm.ToolCall{Name: "search", Args: json.RawMessage(`{}`)})
	check = enforcer.Check([]llm.ToolCall{{Name: "summarize", Args: json.RawMessage(`{}`)}}, tracker)
	require.True(t, check.OK)
}

func TestStepEnforcerChecksArgMatchedPrerequisiteAgainstPreBatchState(t *testing.T) {
	enforcer := NewStepEnforcer(WorkflowConfig{
		ToolPrerequisites: map[string][]Prerequisite{
			"fetch": {{Tool: "search", MatchArg: "url"}},
		},
	})
	tracker := NewStepTracker()
	tracker.RecordSuccess(llm.ToolCall{Name: "search", Args: json.RawMessage(`{"url":"https://example.com/a"}`)})

	check := enforcer.Check([]llm.ToolCall{{Name: "fetch", Args: json.RawMessage(`{"url":"https://example.com/b"}`)}}, tracker)
	require.False(t, check.OK)

	check = enforcer.Check([]llm.ToolCall{{Name: "fetch", Args: json.RawMessage(`{"url":"https://example.com/a"}`)}}, tracker)
	require.True(t, check.OK)

	emptyTracker := NewStepTracker()
	check = enforcer.Check([]llm.ToolCall{
		{Name: "search", Args: json.RawMessage(`{"url":"https://example.com/a"}`)},
		{Name: "fetch", Args: json.RawMessage(`{"url":"https://example.com/a"}`)},
	}, emptyTracker)
	require.False(t, check.OK, "batch prerequisites should be checked before any batch call is recorded")
}

func TestDetectToolErrorPayload(t *testing.T) {
	tests := []struct {
		name          string
		payload       []byte
		wantErr       bool
		wantMessage   string
		wantPolicyHit bool
	}{
		{name: "ok false", payload: []byte(`{"ok":false,"error":"bad args"}`), wantErr: true, wantMessage: "bad args"},
		{name: "error only", payload: []byte(`{"error":"tool not found"}`), wantErr: true, wantMessage: "tool not found"},
		{name: "policy", payload: []byte(`{"ok":false,"error":"tool call blocked by policy","policy_id":"p1"}`), wantErr: true, wantMessage: "tool call blocked by policy", wantPolicyHit: true},
		{name: "ok true", payload: []byte(`{"ok":true,"error":"warning"}`), wantErr: false},
		{name: "not json", payload: []byte(`plain text`), wantErr: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := DetectToolErrorPayload(test.payload)
			require.Equal(t, test.wantErr, ok)
			require.Equal(t, test.wantMessage, got.Message)
			require.Equal(t, test.wantPolicyHit, got.PolicyBlocked)
		})
	}
}

func TestToolErrorTrackerResetsOnSuccessAndExhausts(t *testing.T) {
	tracker := NewToolErrorTracker(2)

	count, err := tracker.RecordFailure("flaky", ToolError{Message: "first"})
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, 1, tracker.Consecutive())

	tracker.RecordSuccess()
	require.Equal(t, 0, tracker.Consecutive())

	count, err = tracker.RecordFailure("flaky", ToolError{Message: "second"})
	require.NoError(t, err)
	require.Equal(t, 1, count)
	count, err = tracker.RecordFailure("flaky", ToolError{Message: "third"})

	require.ErrorIs(t, err, ErrToolErrorsExhausted)
	require.Equal(t, 2, count)
	var exhausted ToolErrorsExhaustedError
	require.ErrorAs(t, err, &exhausted)
	require.Equal(t, "flaky", exhausted.ToolName)
	require.Equal(t, "third", exhausted.Last.Message)
}

func TestCompactBudgetMatchesEngineBudget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cfg  CompactConfig
		want int
	}{
		{name: "default reserve is clamped on a small window", cfg: CompactConfig{ContextWindowTokens: 32_000, ReserveTokens: 25_000}, want: 24_000},
		{name: "reserve below the clamp is kept", cfg: CompactConfig{ContextWindowTokens: 128_000, ReserveTokens: 25_000}, want: 103_000},
		{name: "tool schemas come out of the budget", cfg: CompactConfig{ContextWindowTokens: 32_000, ReserveTokens: 25_000, OverheadTokens: 3_000}, want: 21_000},
		{name: "no window means no budget", cfg: CompactConfig{ReserveTokens: 25_000}, want: 0},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, compactBudgetTokens(tt.cfg), tt.name)
	}
}

// Reproduces premature compaction: ~14k tokens of history on a 32k model used
// to exceed the 7k budget and have its tool results rewritten.
func TestCompactLeavesHistoryThatFitsTheModel(t *testing.T) {
	t.Parallel()
	var messages []HarnessMessage
	messages = append(messages, HarnessMessage{Message: llm.Message{Role: "user", Content: "investigate"}, Meta: MessageMeta{Type: MessageTypePrompt}})
	for i := range 6 {
		id := string(rune('a' + i))
		messages = append(messages,
			HarnessMessage{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: id, Name: "search", Args: json.RawMessage(`{}`)}}}, Meta: MessageMeta{Type: MessageTypeAssistant, StepIndex: i + 1}},
			HarnessMessage{Message: llm.Message{Role: "tool", ToolID: id, Content: strings.Repeat("r", 9_000)}, Meta: MessageMeta{Type: MessageTypeTool, StepIndex: i + 1, ToolName: "search", ToolCallID: id}},
		)
	}
	result := CompactMessages(messages, CompactConfig{Enabled: true, ContextWindowTokens: 32_000, ReserveTokens: 25_000}, NewStepTracker())
	require.Equal(t, 24_000, result.BudgetTokens)
	require.Zero(t, result.CompactedToolResults)
}

func TestRescueOnlyTreatsKnownToolsAsCalls(t *testing.T) {
	t.Parallel()
	schemas := []llm.ToolSchema{{Name: "lookup"}}
	tests := []struct {
		name     string
		content  string
		schemas  []llm.ToolSchema
		wantCall string
	}{
		{name: "bare object naming a tool", content: `{"name":"lookup","arguments":{"q":"forge"}}`, schemas: schemas, wantCall: "lookup"},
		{name: "fenced object naming a tool", content: "Calling it now:\n```json\n{\"tool\":\"lookup\",\"args\":{}}\n```", schemas: schemas, wantCall: "lookup"},
		{name: "package.json answer", content: "Here is your package.json:\n```json\n{\"name\":\"my-app\",\"version\":\"1.0.0\"}\n```", schemas: schemas},
		{name: "inline JSON data", content: `The API returned {"name":"Ada","tool":"lathe"} for that user.`, schemas: schemas},
		{name: "no tools offered", content: `{"name":"lookup","arguments":{}}`},
		{name: "explicit tool_calls list is kept for the validator", content: `{"tool_calls":[{"name":"missing","arguments":{}}]}`, schemas: schemas, wantCall: "missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			msg, rescued := RescueEmbeddedToolCalls(llm.Message{Role: "assistant", Content: tt.content}, true, tt.schemas)
			if tt.wantCall == "" {
				require.False(t, rescued)
				require.Equal(t, tt.content, msg.Content)
				require.Empty(t, msg.ToolCalls)
				return
			}
			require.True(t, rescued)
			require.Len(t, msg.ToolCalls, 1)
			require.Equal(t, tt.wantCall, msg.ToolCalls[0].Name)
		})
	}
}

// A JSON answer used to be rescued into a call to a tool named after its
// "name" field, rejected as unknown, and retried until the run failed.
func TestRunInferenceAcceptsJSONAnswerWithRescueEnabled(t *testing.T) {
	answer := "Here is your package.json:\n```json\n{\"name\":\"my-app\",\"version\":\"1.0.0\"}\n```"
	provider := &scriptedProvider{responses: []llm.Message{{Role: "assistant", Content: answer}}}
	cfg := RunConfig{Mode: ModeGuardedChat, RescueEnabled: true}

	result, err := RunInference(context.Background(), inferenceRequest(provider, WrapMessages([]llm.Message{{Role: "user", Content: "show my package.json"}}), []llm.ToolSchema{{Name: "lookup"}}, cfg))

	require.NoError(t, err)
	require.Equal(t, 1, result.Attempts)
	require.Equal(t, answer, result.Message.Content)
	require.Empty(t, result.Message.ToolCalls)
}

func TestCompactMessagesKeepsPrefixBetweenBatches(t *testing.T) {
	t.Parallel()
	tracker := NewStepTracker()
	history := WrapMessages([]llm.Message{
		{Role: "system", Content: strings.Repeat("s", 2600)},
		{Role: "user", Content: "current request"},
	})
	appendStep := func(msgs []HarnessMessage, step, size int) []HarnessMessage {
		id := fmt.Sprintf("step-%d", step)
		call := llm.ToolCall{ID: id, Name: "lookup"}
		tracker.RecordSuccess(call)
		return append(msgs,
			HarnessMessage{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{call}}, Meta: MessageMeta{Type: MessageTypeAssistant, StepIndex: step}},
			HarnessMessage{Message: llm.Message{Role: "tool", ToolID: id, Content: strings.Repeat("r", size)}, Meta: MessageMeta{Type: MessageTypeTool, StepIndex: step, ToolName: "lookup", ToolCallID: id}},
		)
	}
	for step := range 5 {
		history = appendStep(history, step, 700)
	}
	cfg := CompactConfig{Enabled: true, ContextWindowTokens: 2000}
	first := CompactMessages(history, cfg, tracker)
	require.Equal(t, 1, first.CompactedToolResults)

	second := CompactMessages(appendStep(first.Messages, 5, 700), cfg, tracker)
	require.Equal(t, 2, second.Phase, "the second call still has high-watermark pressure")
	require.False(t, second.Changed)
	require.Equal(t, first.Messages, second.Messages[:len(first.Messages)])
}
