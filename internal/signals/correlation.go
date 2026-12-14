package signals

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strconv"
)

// Correlation says where an observation belongs. The identifiers are opaque:
// they join records of one installation and mean nothing outside it. They are
// never metric labels.
type Correlation struct {
	// RunID is the stable identifier of one accepted root operation. Child
	// agents, retries, reconnects and resumed checkpoints keep the RunID of
	// their root. Launch and setup have none.
	RunID string
	// TaskID identifies the unit of work inside the run that is executing now,
	// such as a queued task or a delegated call.
	TaskID string
	// Attempt is the 1-based try of the unit named by TaskID, or 0 when that
	// unit is not retried. A provider request has its own identity; see
	// [AttemptRef].
	Attempt int
	// Operation is the kind of root work.
	Operation Operation
	// TraceID, SpanID and ParentSpanID are lowercase hexadecimal, 32, 16 and
	// 16 characters. A resumed execution keeps RunID and starts a new trace.
	TraceID      string
	SpanID       string
	ParentSpanID string
}

type correlationKey struct{}

// WithCorrelation returns a context that carries c. Identifiers that are not
// safe to print are dropped, so a value read back with [CorrelationFrom] can
// be written to a log as is.
func WithCorrelation(ctx context.Context, c Correlation) context.Context {
	return context.WithValue(ctx, correlationKey{}, c.clean())
}

// CorrelationFrom returns the correlation carried by ctx, or the zero value.
func CorrelationFrom(ctx context.Context) Correlation {
	if ctx == nil {
		return Correlation{}
	}
	c, _ := ctx.Value(correlationKey{}).(Correlation)
	return c
}

// ChildSpan returns c with a new span whose parent is the current span. It
// starts a trace when c has none.
func (c Correlation) ChildSpan() Correlation {
	if c.TraceID == "" {
		c.TraceID = randomHex(16)
		c.SpanID = ""
	}
	c.ParentSpanID = c.SpanID
	c.SpanID = randomHex(8)
	return c
}

// Carrier keys. They are the names the same values have in a log record.
const (
	carrierRunID     = "run_id"
	carrierTaskID    = "task_id"
	carrierAttempt   = "attempt"
	carrierOperation = "operation"
	carrierTraceID   = "trace_id"
	carrierSpanID    = "span_id"
)

// Carrier returns c as short strings for a queue header, a checkpoint or an
// IPC message. It holds identifiers only. Empty values are left out.
func (c Correlation) Carrier() map[string]string {
	c = c.clean()
	out := make(map[string]string, 6)
	put := func(key, value string) {
		if value != "" {
			out[key] = value
		}
	}
	put(carrierRunID, c.RunID)
	put(carrierTaskID, c.TaskID)
	if c.Attempt > 0 {
		out[carrierAttempt] = strconv.Itoa(c.Attempt)
	}
	put(carrierOperation, string(c.Operation))
	put(carrierTraceID, c.TraceID)
	put(carrierSpanID, c.SpanID)
	return out
}

// FromCarrier reads what [Correlation.Carrier] wrote. The input is treated as
// untrusted: unknown keys are ignored and unsafe values are dropped. The
// receiver continues the trace with [Correlation.ChildSpan], or clears TraceID
// first when it resumes work after an interruption.
func FromCarrier(carrier map[string]string) Correlation {
	attempt, err := strconv.Atoi(carrier[carrierAttempt])
	if err != nil {
		attempt = 0
	}
	return Correlation{
		RunID:     carrier[carrierRunID],
		TaskID:    carrier[carrierTaskID],
		Attempt:   attempt,
		Operation: Operation(carrier[carrierOperation]),
		TraceID:   carrier[carrierTraceID],
		SpanID:    carrier[carrierSpanID],
	}.clean()
}

// NewID returns a new opaque identifier such as "call_9f2c41d07ab3e655". The
// prefix must be a short lowercase word; it is for people reading a record.
func NewID(prefix string) string {
	return prefix + "_" + randomHex(8)
}

// maxAttempt bounds the attempt number a correlation may carry.
const maxAttempt = 1 << 20

func (c Correlation) clean() Correlation {
	if !ValidID(c.RunID) {
		c.RunID = ""
	}
	if !ValidID(c.TaskID) {
		c.TaskID = ""
	}
	if c.Attempt < 0 || c.Attempt > maxAttempt {
		c.Attempt = 0
	}
	if !c.Operation.Valid() {
		c.Operation = ""
	}
	if !isLowerHex(c.TraceID, 32) {
		c.TraceID, c.SpanID, c.ParentSpanID = "", "", ""
	}
	if !isLowerHex(c.SpanID, 16) {
		c.SpanID = ""
	}
	if !isLowerHex(c.ParentSpanID, 16) {
		c.ParentSpanID = ""
	}
	return c
}

// maxIDLen bounds an opaque identifier.
const maxIDLen = 96

// ValidID reports whether id may be used as an opaque identifier: 1 to 96
// ASCII letters, digits, '.', '_', ':' or '-'. Anything else could carry
// text, so it is refused.
func ValidID(id string) bool {
	if id == "" || len(id) > maxIDLen {
		return false
	}
	for i := range len(id) {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == ':', c == '-':
		default:
			return false
		}
	}
	return true
}

func isLowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	zero := true
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
		if c != '0' {
			zero = false
		}
	}
	return !zero
}

func randomHex(n int) string {
	buf := make([]byte, n)
	// crypto/rand.Read does not fail on supported platforms; it aborts the
	// program instead of returning short or predictable data.
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
