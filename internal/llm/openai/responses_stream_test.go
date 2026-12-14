package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	rs "github.com/openai/openai-go/v3/responses"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"manifold/internal/browser"
	"manifold/internal/config"
	"manifold/internal/llm"
)

func TestChatStreamResponsesLlamaKeepalive(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/responses", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ":\n\n")
		w.(http.Flusher).Flush()
		fmt.Fprintln(w, `data: {"type":"response.output_text.delta","delta":"Hello"}`)
		fmt.Fprint(w, "\n: keepalive\r\n\r\n")
		fmt.Fprintln(w, `data: {"type":"response.output_text.delta","delta":" there."}`)
		fmt.Fprint(w, "\n")
		fmt.Fprintln(w, `data: {"type":"response.completed","response":{"id":"resp_local","status":"completed"}}`)
		fmt.Fprint(w, "\n")
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client := New(config.OpenAIConfig{BaseURL: server.URL + "/v1", Model: "local", API: "responses"}, server.Client())
	handler := &testStreamHandler{}
	err := client.ChatStream(t.Context(), []llm.Message{{Role: "user", Content: "Hello"}}, nil, "local", handler)
	require.NoError(t, err)
	require.Equal(t, "Hello there.", strings.Join(handler.deltas, ""))
}

func TestResponsesStreamTerminalOutcome(t *testing.T) {
	t.Parallel()
	created := `{"type":"response.created","response":{"id":"resp_test","status":"in_progress"}}`
	delta := `{"type":"response.output_text.delta","delta":"Still working"}`
	completed := `{"type":"response.completed","response":{"id":"resp_test","status":"completed","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`
	for _, tc := range []struct {
		name       string
		events     []string
		wantError  string
		wantReason string
	}{
		{"completed", []string{created, delta, completed}, "", "completed"},
		{"explicit empty completion", []string{created, completed}, "", "completed"},
		{"empty EOF", nil, "without response.completed", "missing_terminal_event"},
		{"EOF after created", []string{created}, "without response.completed", "missing_terminal_event"},
		{"EOF after partial text", []string{created, delta}, "without response.completed", "missing_terminal_event"},
		{"done marker alone", []string{created, "[DONE]"}, "without response.completed", "missing_terminal_event"},
		{"failed", []string{created, `{"type":"response.failed","response":{"id":"resp_test","status":"failed","error":{"code":"server_error","message":"upstream timed out"}}}`}, "server_error: upstream timed out", "server_error"},
		{"error event", []string{created, `{"type":"error","code":"server_error","message":"upstream timed out"}`}, "server_error: upstream timed out", "server_error"},
		{"output limit", []string{created, delta, `{"type":"response.incomplete","response":{"id":"resp_test","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`}, "max_output_tokens", "max_output_tokens"},
		{"content filter", []string{created, `{"type":"response.incomplete","response":{"id":"resp_test","status":"incomplete","incomplete_details":{"reason":"content_filter"}}}`}, "content_filter", "content_filter"},
		{"EOF during tool arguments", []string{created, `{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"call_1","name":"file_write","arguments":""}}`, `{"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"path\":"}`}, "without response.completed", "missing_terminal_event"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range tc.events {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
				}
			}))
			defer server.Close()
			httpClient, err := openAICloudTestClient(server.URL)
			require.NoError(t, err)
			client := New(config.OpenAIConfig{APIKey: "test", BaseURL: config.OpenAIAPIV1BaseURL, Model: "m", API: "responses"}, httpClient)
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			defer func() { require.NoError(t, provider.Shutdown(context.Background())) }()
			ctx, span := provider.Tracer("test").Start(t.Context(), "request")
			log := zerolog.Nop()
			policy := client.responsesContextPolicy("m")
			ok, err := client.runResponsesStreamAttempts(ctx, client.responsesStreamParams(nil, nil, "m", policy), nil, nil, "m", &testStreamHandler{}, policy, 0, &log, span)
			span.End()
			if tc.wantError == "" {
				require.NoError(t, err)
				require.True(t, ok)
			} else {
				require.ErrorContains(t, err, tc.wantError)
				require.False(t, ok)
				require.Equal(t, codes.Error, recorder.Ended()[0].Status().Code)
				require.Contains(t, recorder.Ended()[0].Status().Description, tc.wantError)
			}
			attrs := map[string]string{}
			for _, attr := range recorder.Ended()[0].Attributes() {
				attrs[string(attr.Key)] = attr.Value.String()
			}
			require.Equal(t, tc.wantReason, attrs["llm.stop_reason"])
			if len(tc.events) > 0 {
				require.Equal(t, "resp_test", attrs["llm.response_id"])
			}
			require.Equal(t, strings.Contains(strings.Join(tc.events, ""), "Still working"), attrs["llm.stream.saw_text"] == "true")
		})
	}
}

func TestResponsesStreamErrorPreservesCause(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	deadline, cancelDeadline := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	transportErr := errors.New("transport failed")
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		err    error
		want   error
		reason string
	}{
		{"canceled", canceled, nil, context.Canceled, "canceled"},
		{"deadline", deadline, nil, context.DeadlineExceeded, "deadline_exceeded"},
		{"transport", t.Context(), transportErr, transportErr, "stream_error"},
		{"EOF", t.Context(), nil, io.ErrUnexpectedEOF, "missing_terminal_event"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			state := newResponsesStreamState()
			require.ErrorIs(t, state.streamError(tc.ctx, tc.err), tc.want)
			require.Equal(t, tc.reason, state.stopReason)
		})
	}
}

func TestResponsesStreamReportsUnfinishedOutput(t *testing.T) {
	t.Parallel()
	state := newResponsesStreamState()
	handler := &testStreamHandler{}
	for _, raw := range []string{
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","name":"file_write","call_id":"call_1","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"content\":\"partial"}`,
		`{"type":"response.incomplete","response":{"id":"resp_limit","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":100,"output_tokens":32768,"total_tokens":32868,"output_tokens_details":{"reasoning_tokens":12000}}}}`,
	} {
		var event rs.ResponseStreamEventUnion
		require.NoError(t, json.Unmarshal([]byte(raw), &event))
		state.handleEvent(event, handler)
	}
	require.False(t, state.sawToolCall, "unfinished calls must not be delivered")
	pending, argumentBytes := state.pendingToolOutput()
	require.Equal(t, 1, pending)
	require.Equal(t, len(`{"content":"partial`), argumentBytes)
	var output bytes.Buffer
	log := zerolog.New(&output)
	logger := state.logger(&log, "test", 1, time.Second)
	logger.Error().Msg("probe")
	var payload map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &payload))
	require.Equal(t, float64(12000), payload["reasoning_tokens"])
	require.Equal(t, true, payload["reasoning_tokens_reported"])
	require.Equal(t, float64(1), payload["pending_tool_calls"])
	require.Equal(t, float64(argumentBytes), payload["tool_argument_bytes"])
	require.Equal(t, float64(1), payload["event_types"].(map[string]any)["response.function_call_arguments.delta"])
	require.NotContains(t, output.String(), "partial", "do not log generated argument contents")

	state.captureResponse(rs.Response{})
	require.False(t, state.reasoningTokensKnown, "missing reasoning usage must not be reported as known zero")
}

func TestResponsesStreamCompletedFunctionItem(t *testing.T) {
	t.Parallel()
	added := `{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","name":"lookup","call_id":"call_1","arguments":""}}`
	delta := `{"type":"response.function_call_arguments.delta","output_index":1,"delta":"{"}`
	argsDone := `{"type":"response.function_call_arguments.done","output_index":1,"arguments":"{\"label\":\"birch\"}"}`
	itemDone := `{"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","status":"completed","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"label\":\"birch\"}"}}`
	for name, events := range map[string][]string{
		"item after delta":     {added, delta, itemDone},
		"both terminal events": {added, delta, argsDone, itemDone},
		"item only":            {itemDone},
	} {
		t.Run(name, func(t *testing.T) {
			state := newResponsesStreamState()
			handler := &recoveryStreamHandler{}
			for _, raw := range events {
				var event rs.ResponseStreamEventUnion
				require.NoError(t, json.Unmarshal([]byte(raw), &event))
				state.handleEvent(event, handler)
			}
			require.Len(t, handler.calls, 1)
			call := handler.calls[0]
			require.Equal(t, "lookup", call.Name)
			require.Equal(t, "call_1", call.ID)
			require.JSONEq(t, `{"label":"birch"}`, string(call.Args))
		})
	}
}

func TestResponsesStreamReasoningDisplay(t *testing.T) {
	t.Parallel()
	raw := `{"type":"response.reasoning_text.delta","delta":"go"}`
	summary := `{"type":"response.reasoning_summary_text.delta","summary_index":0,"delta":"Checking"}`
	summaryDone := `{"type":"response.reasoning_summary_text.done","summary_index":0,"text":"Checked"}`
	for _, tc := range []struct {
		name   string
		events []string
		want   []string
	}{
		{"raw deltas", []string{raw, raw}, []string{"go", "gogo"}},
		{"new output item", []string{raw, `{"type":"response.reasoning_text.delta","output_index":1,"delta":"next"}`}, []string{"go", "next"}},
		{"summary only", []string{summary, summaryDone}, []string{"Checking", "Checked"}},
		{"summary takes precedence", []string{raw, summary, raw, summaryDone}, []string{"go", "Checking", "Checked"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newResponsesStreamState()
			h := &testStreamHandler{}
			for _, event := range tc.events {
				var v rs.ResponseStreamEventUnion
				require.NoError(t, json.Unmarshal([]byte(event), &v))
				s.handleEvent(v, h)
			}
			require.Equal(t, tc.want, h.thoughts)
			require.Empty(t, h.deltas)
			require.False(t, s.shouldRetryStream(t.Context(), 0, io.ErrUnexpectedEOF))
		})
	}
}

func TestBrowserFragmentedArguments(t *testing.T) {
	cmd := browser.Command{Action: "select", Document: "doc", Ref: "item", Values: []string{"a \"quoted\"", "", "one\\two", "é"}}
	args, _ := json.Marshal(cmd)
	state := newResponsesStreamState()
	h := &recoveryStreamHandler{}
	send := func(raw string) {
		var event rs.ResponseStreamEventUnion
		require.NoError(t, json.Unmarshal([]byte(raw), &event))
		state.handleEvent(event, h)
	}
	send(`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","name":"browser","call_id":"call_1","arguments":""}}`)
	for _, r := range string(args) {
		send(fmt.Sprintf(`{"type":"response.function_call_arguments.delta","output_index":1,"delta":%q}`, string(r)))
	}
	send(fmt.Sprintf(`{"type":"response.function_call_arguments.done","output_index":1,"arguments":%q}`, args))
	require.Len(t, h.calls, 1)
	got, err := browser.Decode(h.calls[0].Args)
	require.NoError(t, err)
	require.Equal(t, cmd, got)
}

func TestResponsesStreamCLIArgv(t *testing.T) {
	for _, args := range []string{`{"command": "osascript", "timeout_seconds": 10}`, `{"command":"osascript","args":["-e","tell application \"Safari\" to activate"],"timeout_seconds":10}`} {
		state := newResponsesStreamState()
		h := &recoveryStreamHandler{}
		for _, raw := range []string{
			`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","name":"run_cli","call_id":"call_1","arguments":""}}`,
			fmt.Sprintf(`{"type":"response.function_call_arguments.delta","output_index":1,"delta":%q}`, args),
			fmt.Sprintf(`{"type":"response.function_call_arguments.done","output_index":1,"arguments":%q}`, args),
		} {
			var event rs.ResponseStreamEventUnion
			require.NoError(t, json.Unmarshal([]byte(raw), &event))
			state.handleEvent(event, h)
		}
		require.Len(t, h.calls, 1)
		require.Equal(t, args, string(h.calls[0].Args))
	}
}
