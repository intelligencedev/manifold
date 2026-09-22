package httpapi

import (
	"net/http"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"
)

// Tracing wraps an HTTP handler with OpenTelemetry server instrumentation.
//
// It extracts incoming trace context (e.g. the W3C traceparent header) through
// the global propagator so inbound requests continue an existing trace, starts
// a server span per request, and records http.server.* metrics via otelhttp.
// Span names use the matched route pattern when the router records one on the
// request (http.Request.Pattern), falling back to method plus path.
func Tracing(next http.Handler) http.Handler {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		// The router fills r.Pattern only while dispatching; adopt it for the
		// final span name so IDs in concrete paths do not create span-name
		// cardinality.
		if span := trace.SpanFromContext(r.Context()); span.IsRecording() {
			span.SetName(requestSpanName(r))
		}
	})
	return otelhttp.NewHandler(inner, "http.request",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return requestSpanName(r)
		}),
	)
}

func requestSpanName(r *http.Request) string {
	pattern := strings.TrimSpace(r.Pattern)
	if pattern == "" {
		pattern = strings.TrimSpace(r.URL.Path)
	}
	if pattern == "" {
		return r.Method
	}
	if strings.Contains(pattern, " ") {
		// Pattern already includes the method (e.g. "GET /api/x").
		return pattern
	}
	return r.Method + " " + pattern
}
