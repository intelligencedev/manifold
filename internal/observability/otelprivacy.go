package observability

import (
	"slices"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"manifold/internal/signals"
)

func allowedDimension(kv attribute.KeyValue) bool {
	if kv.Value.Type() != attribute.STRING {
		return false
	}
	return slices.Contains(signals.Dimension(kv.Key).Values(), kv.Value.AsString())
}

// The batch processor receives only the approved span view. The existing
// in-process LLM processor still consumes its own usage fields independently.
type privateProcessor struct{ sdktrace.SpanProcessor }

func (p privateProcessor) OnEnd(s sdktrace.ReadOnlySpan) {
	p.SpanProcessor.OnEnd(privateSpan{s})
}

type privateSpan struct{ sdktrace.ReadOnlySpan }

func (s privateSpan) Name() string {
	name := s.ReadOnlySpan.Name()
	if signals.Operation(name).Valid() {
		return name
	}
	switch s.ReadOnlySpan.InstrumentationScope().Name {
	case "internal/llm":
		return "provider.request"
	case "tools/cli":
		return "tool.command"
	case "manifold/internal/agent/memory/magma":
		return "memory.operation"
	default:
		return "runtime.operation"
	}
}

func (s privateSpan) InstrumentationScope() instrumentation.Scope {
	return instrumentation.Scope{Name: "manifold"}
}

func (s privateSpan) InstrumentationLibrary() instrumentation.Scope { return s.InstrumentationScope() }

func (s privateSpan) Attributes() []attribute.KeyValue { return nil }

func (s privateSpan) Events() []sdktrace.Event { return nil }

func (s privateSpan) Links() []sdktrace.Link { return nil }

func (s privateSpan) Status() sdktrace.Status {
	return sdktrace.Status{Code: s.ReadOnlySpan.Status().Code}
}

func (s privateSpan) SpanContext() trace.SpanContext {
	return s.ReadOnlySpan.SpanContext().WithTraceState(trace.TraceState{})
}

func (s privateSpan) Parent() trace.SpanContext {
	return s.ReadOnlySpan.Parent().WithTraceState(trace.TraceState{})
}
