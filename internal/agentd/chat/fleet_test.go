package chat

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/fleet"
)

func TestAttachFleetCallbacksPreservesEngineCallbackAndPublishes(t *testing.T) {
	t.Parallel()

	bus := fleet.NewBus(4)
	eng := &agent.Engine{}
	called := false
	eng.OnToolStart = func(string, []byte, string) { called = true }

	AttachFleetCallbacks(bus, eng, FleetCallbackRequest{RunID: "run-1", SessionID: "sess-1", UserID: int64Ptr(9)})
	eng.OnToolStart("read_file", []byte(`{"path":"README.md"}`), "tool-1")

	if !called {
		t.Fatal("previous tool callback was not preserved")
	}
	events := bus.Recent(9)
	if len(events) != 1 || events[0].Kind != fleet.EventToolStart || events[0].RunID != "run-1" {
		t.Fatalf("events = %#v, want one run-1 tool-start event", events)
	}
}

func int64Ptr(value int64) *int64 {
	return &value
}

type traceCollector []agent.AgentTrace

func (c *traceCollector) Trace(ev agent.AgentTrace) { *c = append(*c, ev) }

func TestFleetCallbacksPreserveTraceAndDelegationScope(t *testing.T) {
	t.Parallel()
	bus := fleet.NewBus(8)
	var traces traceCollector
	var result string
	eng := &agent.Engine{AgentTracer: &traces, OnTool: func(_ string, _ []byte, data []byte, _ string) { result = string(data) }}
	AttachFleetCallbacks(bus, eng, FleetCallbackRequest{RunID: "root", SessionID: "chat", ProjectID: "project", ObjectiveID: "objective"})
	for _, kind := range []string{"agent_start", "agent_error", "agent_final"} {
		eng.AgentTracer.Trace(agent.AgentTrace{Type: kind, CallID: "child", ParentCallID: "parent", Agent: "research", Depth: 1})
	}
	eng.OnTool("search", nil, []byte("found"), "call")
	require.Equal(t, "found", result)
	require.Len(t, traces, 3)
	require.Empty(t, bus.Recent(99))
	events := bus.Recent(0)
	require.Len(t, events, 4)
	for i, want := range []fleet.EventKind{fleet.EventDelegation, fleet.EventError, fleet.EventRunFinished, fleet.EventToolResult} {
		event := events[i]
		require.Equal(t, want, event.Kind)
		require.Equal(t, "root", event.RunID)
		require.Equal(t, "chat", event.SessionID)
		require.Equal(t, "project", event.ProjectID)
		require.Equal(t, "objective", event.ObjectiveID)
		if i < 3 {
			require.Equal(t, "child", event.CallID)
			require.Equal(t, "parent", event.ParentCallID)
			require.Equal(t, traces[i].Type, event.Data["type"])
		}
	}
}
