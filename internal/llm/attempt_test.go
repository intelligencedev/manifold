package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

func TestProviderWireAttempts(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(429)
		}
	}))
	defer server.Close()
	rec := signalstest.New(t, nil)
	root := signals.Correlation{RunID: "root", Operation: signals.OperationChat}.ChildSpan()
	ctx := signals.WithRecorder(signals.WithCorrelation(t.Context(), root), rec)
	estimate := signals.Composition{Estimated: true, ToolSchemas: 900, FreshToolResults: 12}
	ctx, span := StartRequestSpan(signals.WithComposition(ctx, estimate), "OpenAI ChatStream", "model", 0, 1)
	base := server.Client()
	client := ObserveClient(base, signals.ProviderOpenAI)
	require.NotSame(t, base, client)
	for _, path := range []string{"/v1/chat/completions", "/v1/chat/completions", "/tokenize"} {
		req, err := http.NewRequestWithContext(ctx, "POST", server.URL+path, nil)
		require.NoError(t, err)
		res, err := client.Do(req)
		require.NoError(t, err)
		_, err = io.Copy(io.Discard, res.Body)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
	}
	target := &fakeHandler{}
	stream := ObserveDeltas(ctx, target)
	for _, s := range []string{"", "a", "b"} {
		stream.OnDelta(s)
	}
	require.Equal(t, []string{"", "a", "b"}, target.deltas)
	RecordTokenAttributes(span, 3, 2, 5)
	RecordUsageDetails(span, 2, 1)
	RecordUsageDetails(span, 4, -1)
	span.End()
	span.End()
	require.Equal(t, []signals.Name{signals.NameAttemptStarted, signals.NameAttemptEnded, signals.NameAttemptStarted, signals.NameAttemptFirstContent, signals.NameAttemptEnded}, rec.Names())
	ends := signalstest.Of[signals.AttemptEnded](rec)
	require.Equal(t, signals.ErrProviderRateLimited, ends[0].Error)
	require.True(t, ends[0].Retryable)
	require.False(t, ends[0].Attempt.DirectAPI)
	require.Equal(t, signals.UsageUnavailable, ends[0].Usage.Kind())
	require.Equal(t, ends[0].Attempt.Call, ends[1].Attempt.Call)
	require.Equal(t, 2, ends[1].Attempt.Try)
	for _, end := range ends {
		require.Equal(t, estimate, end.Composition, "every try carries the call's request estimate")
	}
	require.Equal(t, signals.Usage{State: signals.UsageMeasured, Input: 3, Output: 2, Cached: 2, Reasoning: 1}, ends[1].Usage)
	require.Equal(t, root.SpanID, rec.Entries()[0].Correlation.ParentSpanID)
	require.NotEqual(t, rec.Entries()[0].Correlation.SpanID, rec.Entries()[2].Correlation.SpanID)
}

func TestAttemptCancelledOrRejected(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want signals.Outcome
	}{
		{context.Canceled, signals.OutcomeCancelled},
		{context.DeadlineExceeded, signals.OutcomeTimeout},
		{errors.New("secret provider response"), signals.OutcomeFailed},
	} {
		t.Run(string(tc.want), func(t *testing.T) {
			rec := signalstest.New(t, nil)
			ctx, span := StartRequestSpan(signals.WithRecorder(t.Context(), rec), "Anthropic Chat", "model", 0, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
			defer server.Close()
			client := ObserveClient(server.Client(), signals.ProviderAnthropic)
			req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/v1/messages", nil)
			require.NoError(t, err)
			res, err := client.Do(req)
			require.NoError(t, err)
			res.Body.Close()
			MarkUsageEstimated(span)
			RecordTokenAttributes(span, 1, 2, 3)
			RecordUsageDetails(span, 1, 2)
			span.RecordError(tc.err)
			span.End()
			end := signalstest.Of[signals.AttemptEnded](rec)
			require.Len(t, end, 1)
			require.Equal(t, tc.want, end[0].Outcome)
			require.Equal(t, signals.UsageEstimated, end[0].Usage.Kind())
			require.Zero(t, end[0].Usage.Cached)
			require.Zero(t, end[0].Usage.Reasoning)
		})
	}
}

func TestDirectProviderAPI(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		family signals.ProviderFamily
		target string
		direct bool
	}{
		{signals.ProviderOpenAI, "https://api.openai.com/v1/responses", true},
		{signals.ProviderGoogle, "https://generativelanguage.googleapis.com:443", true},
		{signals.ProviderAnthropic, "https://api.anthropic.com/v1/messages", true},
		{signals.ProviderOpenAI, "http://api.openai.com", false},
		{signals.ProviderOpenAI, "https://chatgpt.com/backend-api/codex", false},
		{signals.ProviderOpenAI, "https://api.openai.com:8443", false},
		{signals.ProviderOpenAI, "https://api.openai.com.invalid", false},
		{signals.ProviderOther, "https://api.openai.com", false},
		{signals.ProviderAnthropic, "https://api.openai.com", false},
	} {
		req := httptest.NewRequest("POST", tc.target, nil)
		require.Equal(t, tc.direct, directProviderAPI(req, tc.family), tc.target)
	}
}

// The incident's failures were recorded as "unknown" with no shape. An
// output-limit failure now has its own code, its usage and its sizes.
func TestAttemptRecordsOutputLimitDetail(t *testing.T) {
	t.Parallel()
	rec := signalstest.New(t, nil)
	root := signals.Correlation{RunID: "root", Operation: signals.OperationChat}.ChildSpan()
	ctx := signals.WithRecorder(signals.WithCorrelation(t.Context(), root), rec)
	ctx = WithInferenceRecovery(ctx, &InferenceRecovery{Step: 14, StepTry: 3})
	ctx, span := StartRequestSpan(ctx, "OpenAI Responses ChatStream", "model", 2, 5)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	client := ObserveClient(server.Client(), signals.ProviderOpenAI)
	send := func() {
		req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/v1/responses", nil)
		require.NoError(t, err)
		res, err := client.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
	}

	send()
	limit := &OutputLimitError{Kind: OutputLimitToolArguments, OutputTokens: 16384, ReasoningTokens: 900, ReasoningKnown: true}
	RecordAttemptDetail(ctx, span, AttemptReport{
		Try: 1, InputTokens: 31645, OutputTokens: 16384, ReasoningTokens: 900, ReasoningKnown: true,
		ToolArgBytes: 61000, PendingToolCalls: 1, TerminalEvent: "response.incomplete", StopReason: "max_output_tokens",
		SinceLastEvent: 2 * time.Second, OutputLimit: limit, Err: limit, WillRetry: true,
	})
	span.RecordError(limit)
	send()
	RecordAttemptDetail(ctx, span, AttemptReport{Try: 2, Strategy: RecoverySplitToolCalls, TerminalEvent: "response.completed", StopReason: "completed", TextChars: 12})
	RecordTokenAttributes(span, 31700, 300, 32000)
	span.End()

	ends := signalstest.Of[signals.AttemptEnded](rec)
	require.Len(t, ends, 2)
	failed := ends[0]
	require.Equal(t, signals.OutcomeFailed, failed.Outcome)
	require.Equal(t, signals.ErrOutputLimit, failed.Error)
	require.Equal(t, signals.RecoverOpenModelSettings, failed.Error.RecoveryAction())
	require.Equal(t, signals.Usage{State: signals.UsageMeasured, Input: 31645, Output: 16384, Reasoning: 900}, failed.Usage)
	require.Equal(t, signals.AttemptDetail{
		Step: 15, StepTry: 3, PendingToolCalls: 1, ToolArgumentBytes: 61000,
		Terminal: signals.TerminalIncomplete, Stop: signals.StopMaxOutputTokens,
		Limit: signals.LimitToolArguments, Idle: 2 * time.Second,
	}, failed.Detail)
	recovered := ends[1]
	require.Equal(t, signals.OutcomeSuccess, recovered.Outcome)
	require.Equal(t, signals.StrategySplitToolCalls, recovered.Detail.Recovery)
	require.Equal(t, 4, recovered.Detail.StepTry)
	require.EqualValues(t, 12, recovered.Detail.VisibleChars)
	require.EqualValues(t, 300, recovered.Usage.Output)
	// Provider wording never becomes a value.
	require.Equal(t, signals.StopOther, stopReason("some provider sentence"))
	require.Empty(t, terminalEvent("response.unknown"))
}

func TestAttemptNamesDialFailure(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()
	rec := signalstest.New(t, nil)
	ctx, span := StartRequestSpan(signals.WithRecorder(t.Context(), rec), "OpenAI ChatStream", "model", 0, 1)
	req, err := http.NewRequestWithContext(ctx, "POST", url+"/v1/responses", nil)
	require.NoError(t, err)
	res, err := ObserveClient(&http.Client{}, signals.ProviderOpenAI).Do(req)
	if res != nil {
		res.Body.Close()
	}
	require.Error(t, err)
	span.End()
	end := signalstest.Of[signals.AttemptEnded](rec)
	require.Len(t, end, 1)
	require.Equal(t, signals.ErrProviderUnavailable, end[0].Error)
}
