package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	rs "github.com/openai/openai-go/v3/responses"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"manifold/internal/config"
	"manifold/internal/llm"
)

type recoveryStreamHandler struct {
	testStreamHandler
	calls []llm.ToolCall
}

func (h *recoveryStreamHandler) OnToolCall(call llm.ToolCall) {
	h.calls = append(h.calls, call)
}

func TestResponsesStreamRecovery(t *testing.T) {
	t.Parallel()
	toolStart := `{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"call_1","name":"lookup","arguments":""}}`
	incomplete := `{"type":"response.incomplete","response":{"id":"resp_limit","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":10,"output_tokens":16384,"total_tokens":16394,"output_tokens_details":{"reasoning_tokens":16384}}}}`
	toolDone := `{"type":"response.function_call_arguments.done","output_index":0,"arguments":"{}"}`
	for _, tc := range []struct {
		name         string
		firstEvents  []string
		failures     int32
		wantAttempts int32
		wantSuccess  bool
	}{
		{"output limit recovers", []string{incomplete}, 1, 2, true},
		{"output limit exhausted", []string{incomplete}, 3, 3, false},
		{"progress before output limit recovers", []string{`{"type":"response.reasoning_summary_text.delta","summary_index":0,"delta":"Progress"}`, incomplete}, 1, 2, true},
		{"reasoning before output limit recovers", []string{`{"type":"response.reasoning_text.delta","delta":"Progress"}`, incomplete}, 1, 2, true},
		{"output limit after text continues", []string{`{"type":"response.output_text.delta","delta":"Working"}`, incomplete}, 1, 2, true},
		{"output limit keeps completed tool", []string{toolStart, toolDone, incomplete}, 1, 1, true},
		{"unfinished tool at output limit recovers", []string{toolStart, `{"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"unfinished\":"}`, incomplete}, 1, 2, true},
		{"truncated arguments marked done recover", []string{toolStart, `{"type":"response.function_call_arguments.done","output_index":0,"arguments":"{\"unfinished\":"}`, incomplete}, 1, 2, true},
		{"filter not retried", []string{`{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"content_filter"}}}`}, 1, 1, false},
		{"empty EOF recovers", nil, 1, 2, true},
		{"second retry recovers", nil, 2, 3, true},
		{"exhausted", nil, 3, 3, false},
		{"partial arguments discarded", []string{toolStart, `{"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"unfinished\":"}`}, 1, 2, true},
		{"text is not replayed", []string{`{"type":"response.output_text.delta","delta":"Working"}`}, 1, 1, false},
		{"reasoning is not replayed", []string{`{"type":"response.reasoning_summary_text.delta","summary_index":0,"delta":"Thinking"}`}, 1, 1, false},
		{"signature is not replayed", []string{`{"type":"response.output_item.done","output_index":0,"item":{"id":"rs_1","type":"reasoning","encrypted_content":"signature","summary":[]}}`}, 1, 1, false},
		{"tool call is not replayed", []string{toolStart, toolDone}, 1, 1, false},
		{"provider failure is not retried", []string{`{"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"server_error","message":"failed"}}}`}, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
				}
				if body["max_output_tokens"] != float64(16384) {
					t.Errorf("configured limit changed during recovery: %v", body["max_output_tokens"])
				}
				attempt := attempts.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_%d\",\"status\":\"in_progress\"}}\n\n", attempt)
				if attempt <= tc.failures {
					for _, event := range tc.firstEvents {
						_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
					}
					return
				}
				for _, event := range []string{toolStart, toolDone, `{"type":"response.completed","response":{"id":"resp_ok","status":"completed"}}`} {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
				}
			}))
			defer server.Close()
			httpClient, err := openAICloudTestClient(server.URL)
			require.NoError(t, err)
			client := New(config.OpenAIConfig{APIKey: "test", BaseURL: config.OpenAIAPIV1BaseURL, Model: "m", API: "responses", ExtraParams: map[string]any{"max_output_tokens": 16384}}, httpClient)
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			defer func() { require.NoError(t, provider.Shutdown(context.Background())) }()
			ctx, span := provider.Tracer("test").Start(t.Context(), "request")
			log := zerolog.Nop()
			policy := client.responsesContextPolicy("m")
			handler := &recoveryStreamHandler{}
			ok, err := client.runResponsesStreamAttempts(ctx, client.responsesStreamParams(nil, nil, "m", policy), nil, nil, "m", handler, policy, 0, &log, span)
			span.End()
			require.Equal(t, tc.wantAttempts, attempts.Load())
			require.Equal(t, tc.wantSuccess, ok)
			ended := recorder.Ended()[0]
			if tc.wantSuccess {
				require.NoError(t, err)
				require.NotEqual(t, codes.Error, ended.Status().Code)
				require.Len(t, handler.calls, 1)
				require.Equal(t, "lookup", handler.calls[0].Name)
				require.JSONEq(t, `{}`, string(handler.calls[0].Args))
			} else {
				require.Error(t, err)
				require.Equal(t, codes.Error, ended.Status().Code)
			}
			require.LessOrEqual(t, len(handler.calls), 1)
			require.LessOrEqual(t, len(handler.deltas), 1)
			require.LessOrEqual(t, len(handler.thoughts), 1)
			require.LessOrEqual(t, len(handler.signatures), 1)
			attrs := map[string]string{}
			for _, attr := range ended.Attributes() {
				attrs[string(attr.Key)] = attr.Value.String()
			}
			require.Equal(t, fmt.Sprint(tc.wantAttempts-1), attrs["llm.stream.retry_count"])
			if tc.wantSuccess {
				require.Equal(t, "true", attrs["llm.stream.recovered"])
			}
			var recordedAttempts int
			for _, event := range ended.Events() {
				if event.Name == "responses_stream_attempt" {
					recordedAttempts++
				}
			}
			require.Equal(t, int(tc.wantAttempts), recordedAttempts)
		})
	}
}

func TestResponsesStreamRetryEligibility(t *testing.T) {
	t.Parallel()
	state := newResponsesStreamState()
	for _, err := range []error{io.EOF, io.ErrUnexpectedEOF, fmt.Errorf("wrapped: %w", io.ErrUnexpectedEOF), syscall.ECONNRESET} {
		require.True(t, state.shouldRetryStream(t.Context(), 0, err))
		require.False(t, state.shouldRetryStream(t.Context(), responsesStreamMaxAttempts-1, err))
	}
	require.False(t, state.shouldRetryStream(t.Context(), 0, context.DeadlineExceeded))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.False(t, state.shouldRetryStream(ctx, 0, io.ErrUnexpectedEOF))
}

func TestResponsesStreamRetryWaitCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- waitResponsesStreamRetry(ctx, time.Hour) }()
	cancel()
	select {
	case err := <-finished:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("retry backoff did not stop on cancellation")
	}
}

func TestResponsesOutputLimitAfterProgress(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/input_tokens") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"input_tokens":10}`)
			return
		}
		var body struct {
			Instructions    string          `json:"instructions"`
			Input           json.RawMessage `json:"input"`
			MaxOutputTokens *int            `json:"max_output_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		attempt := attempts.Add(1)
		if body.MaxOutputTokens != nil || !strings.Contains(string(body.Input), "existing context") ||
			!strings.HasPrefix(body.Instructions, "Original instructions") ||
			strings.Contains(body.Instructions, "output limit") != (attempt > 1) {
			t.Errorf("unexpected request on attempt %d: %+v", attempt, body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string) { _, _ = fmt.Fprintf(w, "data: %s\n\n", event) }
		if attempt == 1 {
			send(`{"type":"response.reasoning_summary_text.delta","summary_index":0,"delta":"Preparing changes"}`)
			send(`{"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"discard"}}`)
			send(`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","name":"write","call_id":"unfinished","arguments":""}}`)
			send(`{"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"content\":\"partial"}`)
			send(`{"type":"response.incomplete","response":{"id":"resp_limit","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":31645,"output_tokens":16384,"total_tokens":48029}}}`)
			return
		}
		send(`{"type":"response.output_text.delta","delta":"Recovered"}`)
		send(`{"type":"response.completed","response":{"id":"resp_ok","status":"completed"}}`)
	}))
	defer server.Close()
	httpClient, err := openAICloudTestClient(server.URL)
	require.NoError(t, err)
	client := New(config.OpenAIConfig{APIKey: "test", BaseURL: config.OpenAIAPIV1BaseURL, Model: "m", API: "responses"}, httpClient)
	handler := &recoveryStreamHandler{}
	err = client.ChatStream(t.Context(), []llm.Message{{Role: "system", Content: "Original instructions"}, {Role: "user", Content: "existing context"}}, nil, "m", handler)
	require.NoError(t, err)
	require.EqualValues(t, 2, attempts.Load())
	require.Equal(t, []string{"Recovered"}, handler.deltas)
	require.Empty(t, handler.calls)
	require.Empty(t, handler.signatures)
}

func TestResponsesDeferredFunctionArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, correction, want string
	}{
		{"corrected before completion", "{}", "{}"},
		{"validation on completed response", "", "{"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := newResponsesStreamState()
			handler := &recoveryStreamHandler{}
			state.startToolCall(0, "lookup", "call_1", "{")
			state.finishFunctionCall(0, "", handler)
			require.Empty(t, handler.calls)
			if tc.correction != "" {
				state.finishFunctionCall(0, tc.correction, handler)
			}
			var completed rs.ResponseStreamEventUnion
			require.NoError(t, json.Unmarshal([]byte(`{"type":"response.completed","response":{"status":"completed"}}`), &completed))
			state.handleEvent(completed, handler)
			require.Len(t, handler.calls, 1)
			require.Equal(t, tc.want, string(handler.calls[0].Args))
		})
	}
}
