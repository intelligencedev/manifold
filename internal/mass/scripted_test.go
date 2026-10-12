package mass

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"manifold/internal/llm"
)

// scriptedCall is one scripted response for a provider call.
type scriptedCall struct {
	// match is a substring of the last user/tool message; empty matches any.
	match string
	// content is the assistant text reply.
	content string
	// toolCalls issues tool calls instead of a plain reply.
	toolCalls []llm.ToolCall
}

// scriptedProvider replays fixed replies in order (or by match). It is the
// deterministic test double for the whole loop, following the pattern of
// engine_skillstate_test.go fixtures.
type scriptedProvider struct {
	mu    sync.Mutex
	calls []scriptedCall
	// byMatch routes replies by substring; used when order is nondeterministic.
	byMatch  map[string][]scriptedCall
	received [][]llm.Message
}

func newScriptedProvider(calls ...scriptedCall) *scriptedProvider {
	return &scriptedProvider{calls: calls, byMatch: map[string][]scriptedCall{}}
}

func (p *scriptedProvider) onMatch(match string, calls ...scriptedCall) *scriptedProvider {
	p.byMatch[match] = append(p.byMatch[match], calls...)
	return p
}

func (p *scriptedProvider) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.received = append(p.received, msgs)

	last := ""
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" || msgs[i].Role == "tool" {
			last = msgs[i].Content
			break
		}
	}
	for match, queue := range p.byMatch {
		if strings.Contains(last, match) && len(queue) > 0 {
			call := queue[0]
			p.byMatch[match] = queue[1:]
			return call.message(), nil
		}
	}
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

// teamScript builds a scripted provider that plays a full team run: the
// orchestrator calls both subagents in hop order and submits a workspace, and
// each subagent submits contract-satisfying checks.
func teamScript() *scriptedProvider {
	orchestrator1 := scriptedCall{toolCalls: []llm.ToolCall{
		toolCallJSON(CallSubagentToolName, `{"role":"analyst","request":"analyze"}`),
	}}
	orchestrator2 := scriptedCall{toolCalls: []llm.ToolCall{
		toolCallJSON(CallSubagentToolName, `{"role":"reviewer","request":"review"}`),
	}}
	orchestrator3 := scriptedCall{toolCalls: []llm.ToolCall{
		toolCallJSON(SubmitWorkspaceToolName, `{"report":"final report","artifacts":["summary.md"],"checks":{"has_summary":true}}`),
	}}
	analyst := scriptedCall{toolCalls: []llm.ToolCall{
		toolCallJSON(SubmitToolName, `{"checks":{"has_summary":true},"artifacts":["summary.md"]}`),
	}}
	reviewer := scriptedCall{toolCalls: []llm.ToolCall{
		toolCallJSON(SubmitToolName, `{"checks":{"no_future_leakage":true}}`),
	}}
	// Orchestrator turns and subagent turns interleave; route by match.
	p := newScriptedProvider()
	p.onMatch("submit", orchestrator3)
	p.onMatch("team workflow", orchestrator1)
	p.onMatch("Contract: has_summary", analyst)
	p.onMatch("Contract: no_future_leakage", reviewer)
	p.onMatch("submission recorded", orchestrator2)
	p.onMatch("Role reviewer submission", orchestrator3)
	return p
}
