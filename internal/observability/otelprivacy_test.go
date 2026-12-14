package observability

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/log/global"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"manifold/internal/config"
)

func TestConflictingOTLPConfigurationStaysLocal(t *testing.T) {
	for _, key := range []string{"OTEL_SERVICE_NAME", "OTEL_RESOURCE_ATTRIBUTES", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "OTEL_EXPORTER_OTLP_HEADERS"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "fixture-secret")
			stop, err := InitOTel(t.Context(), config.ObsConfig{OTLP: "http://127.0.0.1:9/fixture-secret"})
			require.Error(t, err)
			assert.Nil(t, stop)
			assert.NotContains(t, err.Error(), "fixture-secret")
			assert.ErrorContains(t, err, "environment")
		})
	}
}

func TestTracePrivacyAtBatchBoundary(t *testing.T) {
	t.Parallel()
	sink := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithResource(resource.Empty()), sdktrace.WithSpanProcessor(privateProcessor{sink}))
	defer provider.Shutdown(context.Background())
	state, err := trace.ParseTraceState("marker=fixture-secret")
	require.NoError(t, err)
	parent := trace.NewSpanContext(trace.SpanContextConfig{TraceFlags: trace.FlagsSampled, TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1}, TraceState: state})
	ctx := trace.ContextWithSpanContext(t.Context(), parent)
	for scope, name := range map[string]string{"fixture-secret": "runtime.operation", "internal/llm": "provider.request", "tools/cli": "tool.command", "manifold/internal/agent/memory/magma": "memory.operation"} {
		_, span := provider.Tracer(scope).Start(ctx, "https://fixture-secret.invalid", trace.WithAttributes(attribute.String("llm.prompt_raw", "fixture-secret")), trace.WithLinks(trace.Link{SpanContext: parent}))
		span.SetStatus(codes.Error, "fixture-secret")
		span.RecordError(errors.New("fixture-secret"))
		span.End()
		records := sink.Ended()
		require.Len(t, records, 1)
		got := records[0]
		assert.Equal(t, name, got.Name())
		assert.Equal(t, "manifold", got.InstrumentationScope().Name)
		assert.Equal(t, got.InstrumentationScope(), got.(privateSpan).InstrumentationLibrary())
		assert.Empty(t, got.Attributes())
		assert.Empty(t, got.Links())
		assert.Empty(t, got.Events())
		assert.Equal(t, sdktrace.Status{Code: codes.Error}, got.Status())
		assert.Equal(t, parent.TraceID(), got.SpanContext().TraceID())
		assert.Empty(t, got.SpanContext().TraceState().String())
		assert.Empty(t, got.Parent().TraceState().String())
		sink.Reset()
	}
}

func TestExportDimensionsAreFixed(t *testing.T) {
	t.Parallel()
	assert.True(t, allowedDimension(attribute.String("provider", "openai")))
	assert.False(t, allowedDimension(attribute.String("provider", "fixture-secret")))
	assert.False(t, allowedDimension(attribute.String("http.url", "https://fixture-secret.invalid")))
	assert.False(t, allowedDimension(attribute.Int("attempt", 1)))
}

func TestUnrelatedEnvironmentDoesNotBlockOTLP(t *testing.T) {
	tp, mp, lp, propagator := otel.GetTracerProvider(), otel.GetMeterProvider(), global.GetLoggerProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(tp)
		otel.SetMeterProvider(mp)
		global.SetLoggerProvider(lp)
		otel.SetTextMapPropagator(propagator)
	})
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(key, "OTEL_") {
			t.Setenv(key, "")
		}
	}
	for _, key := range []string{"OTEL_EXPORTER_OTLP_UNRELATED", "OTEL_EXPORTER_OTLP_LOGS_UNRELATED", "OTEL_EXPORTER_OTLP_EVENTS_ENDPOINT", "OTEL_UNRELATED", "SOME_OTEL_SERVICE_NAME"} {
		t.Setenv(key, "fixture")
	}
	assert.False(t, ambientOTLP())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	stop, err := InitOTel(t.Context(), config.ObsConfig{OTLP: server.URL})
	require.NoError(t, err)
	require.NotNil(t, stop)
	require.NoError(t, stop(t.Context()))
	require.NoError(t, stop(t.Context()))
}
