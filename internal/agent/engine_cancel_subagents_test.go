package agent

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/tools"
)

type cancelTestProvider struct {
	calls atomic.Int32
}

func (p *cancelTestProvider) Chat(_ context.Context, _ []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	if p.calls.Add(1) == 1 {
		return llm.Message{
			Role: "assistant",
			ToolCalls: []llm.ToolCall{
				{ID: "tc-1", Name: "ask_agent", Args: []byte(`{"to":"worker-1","prompt":"first"}`)},
				{ID: "tc-2", Name: "ask_agent", Args: []byte(`{"to":"worker-2","prompt":"second"}`)},
			},
		}, nil
	}
	return llm.Message{Role: "assistant", Content: "unexpected second step"}, nil
}

func (p *cancelTestProvider) ChatStream(ctx context.Context, msgs []llm.Message, schemas []llm.ToolSchema, model string, handler llm.StreamHandler) error {
	msg, err := p.Chat(ctx, msgs, schemas, model)
	if err != nil {
		return err
	}
	for _, tc := range msg.ToolCalls {
		handler.OnToolCall(tc)
	}
	if msg.Content != "" {
		handler.OnDelta(msg.Content)
	}
	return nil
}

type cancelTestDelegator struct {
	started    chan string
	cancelled  chan string
	invokedCnt atomic.Int32
}

func (d *cancelTestDelegator) Run(ctx context.Context, req DelegateRequest, _ AgentTracer) (string, error) {
	d.invokedCnt.Add(1)
	d.started <- req.AgentName
	<-ctx.Done()
	d.cancelled <- req.AgentName
	return "", ctx.Err()
}

type noopAskAgentTool struct{}

func (noopAskAgentTool) Name() string               { return "ask_agent" }
func (noopAskAgentTool) JSONSchema() map[string]any { return map[string]any{"type": "object"} }
func (noopAskAgentTool) Call(context.Context, json.RawMessage) (any, error) {
	return nil, errors.New("unexpected direct tool call")
}

func TestEngineCancelStopsRunningSubagentsAndSkipsQueuedOnes(t *testing.T) {
	t.Parallel()

	reg := tools.NewRegistry()
	reg.Register(noopAskAgentTool{})
	provider := &cancelTestProvider{}
	delegator := &cancelTestDelegator{
		started:   make(chan string, 2),
		cancelled: make(chan string, 2),
	}

	eng := &Engine{
		LLM:                provider,
		Tools:              reg,
		Delegator:          delegator,
		MaxSteps:           4,
		MaxToolParallelism: 1,
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := eng.RunStream(ctx, "delegate two jobs", nil)
		done <- err
	}()

	// Wait until the first subagent starts, then simulate clicking Stop.
	select {
	case name := <-delegator.started:
		require.Equal(t, "worker-1", name)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first subagent to start")
	}

	cancel()

	select {
	case name := <-delegator.cancelled:
		require.Equal(t, "worker-1", name)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first subagent to observe cancellation")
	}

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for parent engine to exit after cancel")
	}

	require.Equal(t, int32(1), delegator.invokedCnt.Load(), "queued second subagent must not start after cancel")
	require.Equal(t, int32(1), provider.calls.Load(), "parent engine must not invoke a second LLM step after cancel")
}
