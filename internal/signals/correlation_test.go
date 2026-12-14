package signals

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testTrace = "82e9f3a754a640d281ea218a78ccd594"
	testSpan  = "aa03d22c1ef27b02"
)

func TestCorrelationTravelsInContext(t *testing.T) {
	t.Parallel()

	want := Correlation{
		RunID: "r_51", TaskID: "t_91", Attempt: 2, Operation: OperationChat,
		TraceID: testTrace, SpanID: testSpan, ParentSpanID: "00000000000000a1",
	}
	ctx := WithCorrelation(t.Context(), want)

	assert.Equal(t, want, CorrelationFrom(ctx))
	// A derived context still carries it, also after cancellation.
	child, cancel := context.WithCancel(ctx)
	cancel()
	assert.Equal(t, want, CorrelationFrom(child))
}

func TestCorrelationFromContextWithoutOne(t *testing.T) {
	t.Parallel()

	var none context.Context
	assert.Equal(t, Correlation{}, CorrelationFrom(none))
	assert.Equal(t, Correlation{}, CorrelationFrom(t.Context()))
}

// An identifier is opaque. Anything that could carry text, a path, a secret
// or a line break is dropped before it can reach a sink.
func TestWithCorrelationDropsUnsafeIdentifiers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   Correlation
		want Correlation
	}{
		{"spaces", Correlation{RunID: "summarize my notes"}, Correlation{}},
		{"line break", Correlation{RunID: "r_1\n{\"level\":\"error\"}"}, Correlation{}},
		{"path", Correlation{TaskID: "/Users/someone/secret.txt"}, Correlation{}},
		{"query", Correlation{TaskID: "t?token=FAKE-SECRET"}, Correlation{}},
		{"not ASCII", Correlation{RunID: "r_é"}, Correlation{}},
		{"malformed UTF-8", Correlation{RunID: "r_\xff\xfe"}, Correlation{}},
		{"too long", Correlation{RunID: strings.Repeat("a", maxIDLen+1)}, Correlation{}},
		{"longest", Correlation{RunID: strings.Repeat("a", maxIDLen)}, Correlation{RunID: strings.Repeat("a", maxIDLen)}},
		{"uuid", Correlation{RunID: "6f1c2f7e-58a1-4d0b-9d3c-0c1c3f6f8a11"}, Correlation{RunID: "6f1c2f7e-58a1-4d0b-9d3c-0c1c3f6f8a11"}},
		{"negative attempt", Correlation{Attempt: -1}, Correlation{}},
		{"huge attempt", Correlation{Attempt: maxAttempt + 1}, Correlation{}},
		{"unknown operation", Correlation{Operation: "rm -rf"}, Correlation{}},
		{"uppercase trace", Correlation{TraceID: strings.ToUpper(testTrace), SpanID: testSpan}, Correlation{}},
		{"short trace", Correlation{TraceID: "abc", SpanID: testSpan}, Correlation{}},
		{"all-zero trace", Correlation{TraceID: strings.Repeat("0", 32), SpanID: testSpan}, Correlation{}},
		{"bad span keeps trace", Correlation{TraceID: testTrace, SpanID: "nope"}, Correlation{TraceID: testTrace}},
		{"bad parent keeps span", Correlation{TraceID: testTrace, SpanID: testSpan, ParentSpanID: "x"}, Correlation{TraceID: testTrace, SpanID: testSpan}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, test.want, CorrelationFrom(WithCorrelation(t.Context(), test.in)))
		})
	}
}

func TestChildSpan(t *testing.T) {
	t.Parallel()

	root := Correlation{RunID: "r_1", Operation: OperationChat}.ChildSpan()
	require.True(t, isLowerHex(root.TraceID, 32))
	require.True(t, isLowerHex(root.SpanID, 16))
	assert.Empty(t, root.ParentSpanID, "the first span of a trace has no parent")

	child := root.ChildSpan()
	assert.Equal(t, root.TraceID, child.TraceID)
	assert.Equal(t, root.SpanID, child.ParentSpanID)
	assert.NotEqual(t, root.SpanID, child.SpanID)
	assert.Equal(t, "r_1", child.RunID)
	assert.Equal(t, child, child.clean(), "minted identifiers pass the safety check")

	// A span without a trace cannot be a parent.
	orphan := Correlation{SpanID: testSpan}.ChildSpan()
	assert.Empty(t, orphan.ParentSpanID)
}

func TestCarrierRoundTrip(t *testing.T) {
	t.Parallel()

	sent := Correlation{
		RunID: "r_51", TaskID: "t_91", Attempt: 3, Operation: OperationChat,
		TraceID: testTrace, SpanID: testSpan, ParentSpanID: "00000000000000a1",
	}
	carrier := sent.Carrier()
	assert.Equal(t, map[string]string{
		"run_id": "r_51", "task_id": "t_91", "attempt": "3", "operation": "chat",
		"trace_id": testTrace, "span_id": testSpan,
	}, carrier)

	got := FromCarrier(carrier)
	sent.ParentSpanID = "" // the receiver derives its own parent
	assert.Equal(t, sent, got)

	next := got.ChildSpan()
	assert.Equal(t, testTrace, next.TraceID)
	assert.Equal(t, testSpan, next.ParentSpanID)
}

func TestCarrierLeavesOutEmptyValues(t *testing.T) {
	t.Parallel()

	assert.Empty(t, Correlation{}.Carrier())
	assert.Equal(t, map[string]string{"run_id": "r_1"}, Correlation{RunID: "r_1", TaskID: "not safe"}.Carrier())
}

func TestFromCarrierTreatsInputAsUntrusted(t *testing.T) {
	t.Parallel()

	got := FromCarrier(map[string]string{
		"run_id":        "r_1",
		"task_id":       "Bearer FAKE-TOKEN",
		"attempt":       "2; drop table",
		"operation":     "chat\n",
		"trace_id":      "../../etc/passwd",
		"span_id":       testSpan,
		"authorization": "Bearer FAKE-TOKEN",
	})
	assert.Equal(t, Correlation{RunID: "r_1"}, got)
	assert.Equal(t, Correlation{}, FromCarrier(nil))
}

func TestNewID(t *testing.T) {
	t.Parallel()

	a, b := NewID("call"), NewID("call")
	assert.Regexp(t, `^call_[0-9a-f]{16}$`, a)
	assert.NotEqual(t, a, b)
	assert.True(t, ValidID(a))
}

func TestValidID(t *testing.T) {
	t.Parallel()

	assert.True(t, ValidID("dtask_0a1b2c"))
	assert.True(t, ValidID("a.b:c-d_E9"))
	assert.False(t, ValidID(""))
	assert.False(t, ValidID("a b"))
	assert.False(t, ValidID("a/b"))
	assert.False(t, ValidID("a=b"))
}
