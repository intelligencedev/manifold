package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
	"manifold/internal/tools"
)

// wireProvider sends each call through the observed provider transport, as
// the real clients do, so the attempt record is made by internal/llm.
type wireProvider struct {
	client *http.Client
	url    string
}

func (p wireProvider) send(ctx context.Context, operation string, msgs []llm.Message, schemas []llm.ToolSchema) error {
	ctx, span := llm.StartRequestSpan(ctx, operation, "fixture-model", len(schemas), len(msgs))
	defer span.End()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url+"/v1/chat/completions", strings.NewReader("{}"))
	if err != nil {
		return err
	}
	res, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(io.Discard, res.Body)
	return err
}

func (p wireProvider) Chat(ctx context.Context, msgs []llm.Message, schemas []llm.ToolSchema, _ string) (llm.Message, error) {
	return llm.Message{Role: "assistant", Content: "done"}, p.send(ctx, "OpenAI Chat", msgs, schemas)
}

func (p wireProvider) ChatStream(ctx context.Context, msgs []llm.Message, schemas []llm.ToolSchema, _ string, h llm.StreamHandler) error {
	if err := p.send(ctx, "OpenAI ChatStream", msgs, schemas); err != nil {
		return err
	}
	h.OnDelta("done")
	return nil
}

func TestProviderAttemptCarriesRequestEstimates(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(server.Close)
	for _, tc := range []struct {
		name    string
		harness bool
		stream  bool
	}{{"loop", false, false}, {"stream", false, true}, {"harness", true, false}, {"harness stream", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := tools.NewRegistry()
			reg.Register(countingTool{calls: new(int)})
			eng := &Engine{
				LLM:            wireProvider{client: llm.ObserveClient(server.Client(), signals.ProviderOpenAI), url: server.URL},
				Tools:          reg,
				MaxSteps:       1,
				HarnessEnabled: tc.harness,
			}
			rec := signalstest.New(t, nil)
			ctx := signals.WithRecorder(signals.WithCorrelation(t.Context(), signals.Correlation{RunID: "run", Operation: signals.OperationChat}.ChildSpan()), rec)
			run := eng.Run
			if tc.stream {
				run = eng.RunStream
			}
			final, err := run(ctx, "hello", nil)
			require.NoError(t, err)
			require.Equal(t, "done", final)

			ends := signalstest.Of[signals.AttemptEnded](rec)
			require.Len(t, ends, 1)
			got := ends[0].Composition
			require.True(t, got.Estimated, "the request estimate reached the attempt record")
			require.Equal(t, int64(llm.EstimateToolSchemaTokens(reg.Schemas())), got.ToolSchemas)
			require.Positive(t, got.ToolSchemas)
		})
	}
}
