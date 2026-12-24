package runindex

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
)

var began = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

func at(seconds float64) time.Time {
	return began.Add(time.Duration(seconds * float64(time.Second)))
}

func chatEvent(seconds float64, kind string, fields map[string]any) durable.Event {
	fields["type"] = kind
	return durable.Event{Name: "chat." + kind, OccurredAt: at(seconds), Payload: map[string]any{"event": fields}}
}

func agentStart(seconds float64, name, call, parent string) durable.Event {
	return chatEvent(seconds, "agent_start", map[string]any{"agent": name, "call_id": call, "parent_call_id": parent, "content": "# Find the cause\nQuickly", "model": "m"})
}

func agentEnd(seconds float64, call string) durable.Event {
	return chatEvent(seconds, "agent_final", map[string]any{"call_id": call, "parent_call_id": "x"})
}

type part struct {
	lane       int
	start, end float64
	wait       bool
	from, to   int
}

func parts(trace Trace) []part {
	out := []part{}
	for _, span := range trace.Spans {
		p := part{span.Lane, span.Start, span.End, span.Wait, -1, -1}
		if span.From != nil {
			p.from = *span.From
		}
		if span.To != nil {
			p.to = *span.To
		}
		out = append(out, p)
	}
	return out
}

func TestBuildTrace(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		events []durable.Event
		lanes  []string
		want   []part
	}{
		"one agent": {
			lanes: []string{"orchestrator"},
			want:  []part{{0, 0, 10, false, -1, -1}},
		},
		"one helper": {
			events: []durable.Event{agentStart(2, "debugger", "a", "t1"), agentEnd(6, "a")},
			lanes:  []string{"orchestrator", "debugger"},
			want:   []part{{0, 0, 2, false, -1, -1}, {0, 2, 6, true, -1, -1}, {0, 6, 10, false, -1, -1}, {1, 2, 6, false, 0, 0}},
		},
		"helpers side by side share one wait": {
			events: []durable.Event{agentStart(2, "debugger", "a", "t1"), agentStart(3, "tester", "b", "t2"), agentEnd(5, "a"), agentEnd(8, "b")},
			lanes:  []string{"orchestrator", "debugger", "tester"},
			want:   []part{{0, 0, 2, false, -1, -1}, {0, 2, 5, true, -1, -1}, {0, 5, 8, true, -1, -1}, {0, 8, 10, false, -1, -1}, {1, 2, 5, false, 0, 0}, {2, 3, 8, false, 0, 0}},
		},
		"a second call keeps the lane, an overlapping one does not": {
			events: []durable.Event{agentStart(1, "coder", "a", "t1"), agentEnd(2, "a"), agentStart(3, "coder", "b", "t2"), agentStart(4, "coder", "c", "t3"), agentEnd(5, "b"), agentEnd(5, "c")},
			lanes:  []string{"orchestrator", "coder", "coder"},
			want:   []part{{0, 0, 1, false, -1, -1}, {0, 1, 2, true, -1, -1}, {0, 2, 3, false, -1, -1}, {0, 3, 5, true, -1, -1}, {0, 5, 10, false, -1, -1}, {1, 1, 2, false, 0, 0}, {1, 3, 5, false, 0, 0}, {2, 4, 5, false, 0, 0}},
		},
		"a helper's helper folds back to it": {
			events: []durable.Event{agentStart(1, "lead-dev", "a", "t1"), agentStart(2, "tester", "b", "a"), agentEnd(3, "b"), agentEnd(4, "a")},
			lanes:  []string{"orchestrator", "lead-dev", "tester"},
			want:   []part{{0, 0, 1, false, -1, -1}, {0, 1, 4, true, -1, -1}, {0, 4, 10, false, -1, -1}, {1, 1, 4, false, 0, 0}, {2, 2, 3, false, 1, 1}},
		},
		"a helper that never reported back": {
			events: []durable.Event{agentStart(4, "debugger", "a", "t1")},
			lanes:  []string{"orchestrator", "debugger"},
			want:   []part{{0, 0, 4, false, -1, -1}, {0, 4, 10, true, -1, -1}, {1, 4, 10, false, 0, -1}},
		},
		"talking to an agent directly": {
			events: []durable.Event{agentStart(0, "minifold", "a", "")},
			lanes:  []string{"minifold"},
			want:   []part{{0, 0, 10, false, -1, -1}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			trace := BuildTrace(tc.events, "", began, at(10))
			assert.Equal(t, tc.lanes, trace.Lanes)
			assert.Equal(t, tc.want, parts(trace))
			assert.InDelta(t, 10, trace.Length, 0.001)
		})
	}
}

func TestBuildTraceKeepsStepsWithTheWorkTheyBelongTo(t *testing.T) {
	t.Parallel()
	events := []durable.Event{
		chatEvent(1, "tool_start", map[string]any{"tool_name": "file_read", "tool_id": "1", "args": `{"path":"a.go"}`}),
		chatEvent(1.5, "tool_result", map[string]any{"tool_id": "1", "data": "ok"}),
		agentStart(2, "tester", "a", "t"),
		chatEvent(3, "agent_tool_start", map[string]any{"call_id": "a", "parent_call_id": "t", "tool_name": "run_cli", "tool_title": "Run the tests", "tool_id": "2"}),
		chatEvent(5, "agent_tool_result", map[string]any{"call_id": "a", "parent_call_id": "t", "tool_id": "2", "data": `{"ok":false,"exit_code":1}`}),
		agentEnd(6, "a"),
		{Name: "warpp.node_started", OccurredAt: at(7), Payload: map[string]any{"node_path": "intro"}},
		{Name: "warpp.node_completed", OccurredAt: at(9), Payload: map[string]any{"node_path": "intro"}},
	}
	trace := BuildTrace(events, "lead", began, at(10))
	require.Len(t, trace.Spans, 4)
	require.Len(t, trace.Spans[0].Steps, 1)
	assert.Equal(t, "file_read", trace.Spans[0].Steps[0].Tool)
	assert.InDelta(t, 0.5, trace.Spans[0].Steps[0].Seconds, 0.001)
	require.Len(t, trace.Spans[2].Steps, 1)
	assert.Equal(t, "intro", trace.Spans[2].Steps[0].Title)
	helper := trace.Spans[3]
	assert.Equal(t, "Find the cause", helper.Asked)
	require.Len(t, helper.Steps, 1)
	assert.Equal(t, "Run the tests", helper.Steps[0].Title)
	assert.True(t, helper.Steps[0].Failed)

	outline := trace.Outline()
	assert.Empty(t, outline.Spans[3].Steps)
	assert.Len(t, trace.Spans[3].Steps, 1, "an outline leaves the trace alone")
}

func TestFirstLine(t *testing.T) {
	t.Parallel()
	for input, want := range map[string]string{
		"":                       "",
		"\n\n## **Fix** `it`\nx": "Fix it",
		"- one\n- two":           "one",
		"a very long line":       "a very…",
	} {
		assert.Equal(t, want, firstLine(input, 8), input)
	}
}
