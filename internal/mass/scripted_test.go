package mass

import (
	"context"
	"encoding/json"
	"sync"

	"manifold/internal/llm"
)

// scriptedCall is one scripted response for a provider call.
type scriptedCall struct {
	// content is the assistant text reply.
	content string
	// toolCalls issues tool calls instead of a plain reply.
	toolCalls []llm.ToolCall
}

// scriptedProvider replays fixed replies in order. It is the
// deterministic test double for the whole loop, following the pattern of
// engine_skillstate_test.go fixtures.
type scriptedProvider struct {
	mu       sync.Mutex
	calls    []scriptedCall
	received [][]llm.Message
}

func newScriptedProvider(calls ...scriptedCall) *scriptedProvider {
	return &scriptedProvider{calls: calls}
}

func (p *scriptedProvider) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.received = append(p.received, msgs)
	if len(p.calls) == 0 {
		return llm.Message{Role: "assistant", Content: "ok"}, nil
	}
	call := p.calls[0]
	p.calls = p.calls[1:]
	return call.message(), nil
}

func (p *scriptedProvider) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolSchema, model string, h llm.StreamHandler) error {
	msg, err := p.Chat(ctx, msgs, tools, model)
	if err != nil {
		return err
	}
	h.OnDelta(msg.Content)
	for _, tc := range msg.ToolCalls {
		h.OnToolCall(tc)
	}
	return nil
}

func (c scriptedCall) message() llm.Message {
	return llm.Message{Role: "assistant", Content: c.content, ToolCalls: c.toolCalls}
}

// toolCallJSON builds a tool call whose args come from a JSON literal.
func toolCallJSON(name, args string) llm.ToolCall {
	return llm.ToolCall{Name: name, Args: json.RawMessage(args), ID: name + "-1"}
}

// fixtureWorkflow is a two-role toy workflow used across tests.
func fixtureWorkflow() WorkflowSpec {
	return WorkflowSpec{
		ID:      "toy",
		Version: 1,
		Roles: []Role{
			{
				Name:           "analyst",
				Responsibility: "analyze the data",
				Instruction:    "Compute the summary statistics.",
				Contracts: []ContractCheck{
					{Name: "has_summary", Kind: ContractBool, Description: "summary computed", Required: true},
				},
			},
			{
				Name:           "reviewer",
				Responsibility: "review the output",
				Instruction:    "Check the analysis for errors.",
				Contracts: []ContractCheck{
					{Name: "no_future_leakage", Kind: ContractBool, Required: true},
				},
			},
		},
		Hops: []Hop{
			{From: "orchestrator", To: "analyst"},
			{From: "analyst", To: "reviewer"},
			{From: "reviewer", To: "orchestrator"},
		},
	}
}
