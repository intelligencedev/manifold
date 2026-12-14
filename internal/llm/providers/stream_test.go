package providers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/llm/anthropic"
	"manifold/internal/llm/google"
	"manifold/internal/llm/openai"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"

	"github.com/stretchr/testify/require"
)

type capture struct {
	text  strings.Builder
	calls []llm.ToolCall
}

func (c *capture) OnDelta(delta string)         { c.text.WriteString(delta) }
func (c *capture) OnToolCall(call llm.ToolCall) { c.calls = append(c.calls, call) }
func (*capture) OnThoughtSignature(string)      {}
func (*capture) OnThoughtSummary(string)        {}
func (*capture) OnImage(llm.GeneratedImage)     {}
func (*capture) OnVideo(llm.GeneratedVideo)     {}

func providerFor(t *testing.T, kind string, s *httptest.Server) llm.Provider {
	t.Helper()
	switch kind {
	case "anthropic":
		return anthropic.New(config.AnthropicConfig{APIKey: "fixture", Model: "scripted", BaseURL: s.URL}, s.Client())
	case "google":
		c, err := google.New(config.GoogleConfig{APIKey: "fixture", Model: "scripted", BaseURL: s.URL}, s.Client())
		require.NoError(t, err)
		return c
	default:
		return openai.New(config.OpenAIConfig{APIKey: "fixture", Model: "scripted", API: kind, BaseURL: s.URL + "/v1"}, s.Client())
	}
}

// Each adapter owns the wire format. In particular, Google sends a complete
// function object, while the other streams split JSON across two fragments.
func TestProviderStreamContract(t *testing.T) {
	for _, kind := range []string{"completions", "responses", "google", "anthropic"} {
		raw, err := os.ReadFile("testdata/" + kind + ".sse")
		require.NoError(t, err)
		for _, scenario := range []string{"tool", "rejected", "cancel"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				t.Parallel()
				rec := signalstest.New(t, nil)
				ctx := signals.WithRecorder(signals.WithCorrelation(t.Context(), signals.Correlation{RunID: "run", Operation: signals.OperationChat}.ChildSpan()), rec)
				ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/tokenize") || strings.HasSuffix(r.URL.Path, "/input_tokens") {
						w.WriteHeader(404)
						return
					}
					switch scenario {
					case "cancel":
						// Do not race cancellation against a successful empty HTTP 200.
						_, _ = io.Copy(io.Discard, r.Body)
						cancel()
						select {
						case <-r.Context().Done():
						case <-time.After(2 * time.Second):
							t.Error("request did not close")
						}
						return
					case "rejected":
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadRequest)
						_, _ = io.WriteString(w, `{"error":{"message":"bad input","type":"invalid_request_error"}}`)
					case "tool":
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = w.Write(raw)
						_, _ = io.WriteString(w, "\n")
					}
				}))
				defer s.Close()
				provider := providerFor(t, kind, s)
				h := new(capture)
				err := provider.ChatStream(ctx, []llm.Message{{Role: "user", Content: "start"}}, []llm.ToolSchema{{Name: "lookup", Parameters: map[string]any{"type": "object"}}}, "", h)
				if scenario != "tool" {
					require.Error(t, err)
					require.Empty(t, h.calls)
					require.Empty(t, h.text.String())
					if scenario == "cancel" {
						require.ErrorIs(t, ctx.Err(), context.Canceled)
					}
					ends := signalstest.Of[signals.AttemptEnded](rec)
					require.Len(t, ends, 1)
					if scenario == "cancel" {
						require.Equal(t, signals.OutcomeCancelled, ends[0].Outcome)
					} else {
						require.Equal(t, signals.OutcomeFailed, ends[0].Outcome)
					}
					return
				}
				require.NoError(t, err)
				require.Equal(t, "ok", h.text.String())
				require.Len(t, h.calls, 1)
				require.Equal(t, "lookup", h.calls[0].Name)
				require.JSONEq(t, `{"x":3}`, string(h.calls[0].Args))
				ends := signalstest.Of[signals.AttemptEnded](rec)
				require.Len(t, ends, 1)
				require.Equal(t, signals.Usage{State: signals.UsageMeasured, Input: 11, Output: 7}, ends[0].Usage)
			})
		}
	}
}

type cancelAfterText struct {
	capture
	cancel context.CancelFunc
}

func (h *cancelAfterText) OnDelta(text string) {
	h.capture.OnDelta(text)
	h.cancel()
}

func TestLocalStreamInterruptedAfterDelta(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	rec := signalstest.New(t, nil)
	ctx = signals.WithRecorder(ctx, rec)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"partial"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			t.Error("stream not cancelled")
		}
	}))
	defer s.Close()
	h := &cancelAfterText{cancel: cancel}
	err := providerFor(t, "completions", s).ChatStream(ctx, []llm.Message{{Role: "user", Content: "ask"}}, nil, "", h)
	require.Equal(t, "partial", h.text.String())
	require.ErrorIs(t, err, context.Canceled)
	ends := signalstest.Of[signals.AttemptEnded](rec)
	require.Len(t, ends, 1)
	require.Equal(t, signals.OutcomeCancelled, ends[0].Outcome)
}
