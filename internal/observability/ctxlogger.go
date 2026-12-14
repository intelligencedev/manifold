package observability

import (
	"context"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// LoggerWithTrace carries signal correlation or the current SDK span.
// A new tracing context after resume does not replace the root run ID.
func LoggerWithTrace(ctx context.Context) *zerolog.Logger {
	c := logCorrelation(ctx)
	l := log.Logger.With()
	if c.TraceID != "" {
		l = l.Str("trace_id", c.TraceID).Str("span_id", c.SpanID).Str("parent_span_id", c.ParentSpanID)
	}
	if c.RunID != "" {
		l = l.Str("run_id", opaque("run", c.RunID))
	}
	if c.TaskID != "" {
		l = l.Str("task_id", opaque("task", c.TaskID))
	}
	if c.Attempt > 0 {
		l = l.Int("attempt", c.Attempt)
	}
	if c.Operation != "" {
		l = l.Str("operation", string(c.Operation))
	}
	logger := l.Logger()
	return &logger
}
