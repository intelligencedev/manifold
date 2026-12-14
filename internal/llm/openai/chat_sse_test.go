package openai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

// dialFlakyRoundTripper simulates a local network server whose first
// connection attempt fails before a socket is ever established (e.g. a LAN
// routing hiccup), then succeeds on the next attempt.
type dialFlakyRoundTripper struct {
	failCount   int
	calls       int
	sseResponse string
}

func (r *dialFlakyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r.calls++
	if r.calls <= r.failCount {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route to host")}
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(bytes.NewReader([]byte(r.sseResponse))),
	}, nil
}

// This is the exact bug reported against a "local" provider: the first attempt
// against a self-hosted server fails with a dial-level network error before
// any bytes reach the server, and the whole chat turn used to surface that
// error to the user immediately instead of trying again. ChatStream must now
// recover transparently within the same call.
func TestChatStreamSelfHostedRecoversFromTransientDialFailure(t *testing.T) {
	withFastRetryDelays(t)

	// The final chunk reports usage so the client doesn't fall back to extra
	// /tokenize calls, which would otherwise inflate the call count this test
	// checks below.
	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2,\"total_tokens\":7}}\n\n" +
		"data: [DONE]\n\n"
	fake := &dialFlakyRoundTripper{failCount: 1, sseResponse: sse}

	client := New(config.OpenAIConfig{
		BaseURL: "http://192.168.1.7:32182/v1",
		Model:   "tess-4",
		API:     "completions",
	}, &http.Client{Transport: fake})

	handler := &testStreamHandler{}
	rec := signalstest.New(t, nil)
	err := client.ChatStream(llm.WithAttemptRecorder(t.Context(), rec), []llm.Message{{Role: "user", Content: "hi"}}, nil, "tess-4", handler)
	if err != nil {
		t.Fatalf("ChatStream() error = %v, want the transient dial failure to be retried transparently", err)
	}
	require.Equal(t, []signals.Name{signals.NameAttemptStarted, signals.NameAttemptEnded, signals.NameAttemptStarted, signals.NameAttemptFirstContent, signals.NameAttemptEnded}, rec.Names())
	ends := signalstest.Of[signals.AttemptEnded](rec)
	require.Equal(t, ends[0].Attempt.Call, ends[1].Attempt.Call)
	require.Equal(t, signals.OutcomeFailed, ends[0].Outcome)
	require.Equal(t, signals.OutcomeSuccess, ends[1].Outcome)
	require.Equal(t, signals.Usage{State: signals.UsageMeasured, Input: 5, Output: 2}, ends[1].Usage)
	if fake.calls != 2 {
		t.Fatalf("inner transport calls = %d, want 2 (one dial failure, one success)", fake.calls)
	}
	if got := joinDeltas(handler.deltas); got != "hello" {
		t.Fatalf("streamed content = %q, want %q", got, "hello")
	}
}

func TestChatStreamSelfHostedFailsWhenServerStaysUnreachable(t *testing.T) {
	withFastRetryDelays(t)

	fake := &dialFlakyRoundTripper{failCount: 100}
	client := New(config.OpenAIConfig{
		BaseURL: "http://192.168.1.7:32182/v1",
		Model:   "tess-4",
		API:     "completions",
	}, &http.Client{Transport: fake})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := client.ChatStream(ctx, []llm.Message{{Role: "user", Content: "hi"}}, nil, "tess-4", &testStreamHandler{})
	if err == nil {
		t.Fatal("expected ChatStream() to eventually report the error when the server never becomes reachable")
	}
	if !isRetryableDialError(err) {
		t.Fatalf("expected the surfaced error to still be the dial error, got %v", err)
	}
}

func joinDeltas(deltas []string) string {
	var sb bytes.Buffer
	for _, d := range deltas {
		sb.WriteString(d)
	}
	return sb.String()
}
