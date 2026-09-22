package observability

import (
	"context"
	cryptorand "crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"manifold/internal/config"

	"go.opentelemetry.io/contrib/instrumentation/host"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/log/global"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.34.0"
)

func hasScheme(endpoint string) bool {
	return strings.Contains(strings.TrimSpace(endpoint), "://")
}

func otlpSignalEndpoint(endpoint, signal string) string {
	endpoint = strings.TrimSpace(endpoint)
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return endpoint
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/v1/" + signal
	return parsed.String()
}

func traceExporterOptions(endpoint string) []otlptracehttp.Option {
	endpoint = strings.TrimSpace(endpoint)
	if hasScheme(endpoint) {
		return []otlptracehttp.Option{otlptracehttp.WithEndpointURL(otlpSignalEndpoint(endpoint, "traces"))}
	}
	return []otlptracehttp.Option{otlptracehttp.WithEndpoint(endpoint), otlptracehttp.WithInsecure()}
}

func metricExporterOptions(endpoint string) []otlpmetrichttp.Option {
	endpoint = strings.TrimSpace(endpoint)
	if hasScheme(endpoint) {
		return []otlpmetrichttp.Option{otlpmetrichttp.WithEndpointURL(otlpSignalEndpoint(endpoint, "metrics"))}
	}
	return []otlpmetrichttp.Option{otlpmetrichttp.WithEndpoint(endpoint), otlpmetrichttp.WithInsecure()}
}

func logExporterOptions(endpoint string) []otlploghttp.Option {
	endpoint = strings.TrimSpace(endpoint)
	if hasScheme(endpoint) {
		return []otlploghttp.Option{otlploghttp.WithEndpointURL(otlpSignalEndpoint(endpoint, "logs"))}
	}
	return []otlploghttp.Option{otlploghttp.WithEndpoint(endpoint), otlploghttp.WithInsecure()}
}

const otlpProbeTimeout = 2 * time.Second

// probeOTLPEndpoint performs one cheap reachability check before any OTLP
// exporters are installed. Exporter constructors are lazy and do not contact
// the collector, so without this check a dead collector causes the SDK's
// periodic readers to retry and log the same upload failure indefinitely.
//
// A non-2xx response still proves that the host and HTTP service are reachable
// (the metrics endpoint commonly rejects GET with 405); only transport-level
// failures disable OTLP for this process.
func probeOTLPEndpoint(ctx context.Context, endpoint string) error {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return errors.New("otlp endpoint is empty")
	}
	probeURL := endpoint
	if hasScheme(endpoint) {
		probeURL = otlpSignalEndpoint(endpoint, "metrics")
	} else {
		probeURL = "http://" + strings.TrimRight(endpoint, "/") + "/v1/metrics"
	}
	probeCtx := ctx
	if probeCtx == nil {
		probeCtx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(probeCtx, otlpProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		return fmt.Errorf("create OTLP reachability probe: %w", err)
	}
	resp, err := (&http.Client{Timeout: otlpProbeTimeout}).Do(req)
	if err != nil {
		return fmt.Errorf("OTLP collector is unreachable: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	return nil
}

// newServiceInstanceID generates a per-process service.instance.id from the
// hostname, PID, and random entropy.
func newServiceInstanceID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown-host"
	}
	var buf [8]byte
	if _, err := cryptorand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%s-%d", host, os.Getpid())
	}
	return fmt.Sprintf("%s-%d-%x", host, os.Getpid(), buf[:])
}

// InitOTel configures tracing and metrics exporters. Returns a shutdown func.
func InitOTel(ctx context.Context, obs config.ObsConfig) (func(context.Context) error, error) {
	if obs.OTLP == "" {
		return nil, errors.New("otlp endpoint is required")
	}
	if err := probeOTLPEndpoint(ctx, obs.OTLP); err != nil {
		return nil, fmt.Errorf("check OTLP collector before exporter setup: %w", err)
	}

	res, err := resource.New(ctx,
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
		resource.WithProcess(),
		resource.WithOS(),
		resource.WithAttributes(
			semconv.ServiceName(obs.ServiceName),
			semconv.ServiceVersion(obs.ServiceVersion),
			attribute.String("deployment.environment", obs.Environment),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("init resource: %w", err)
	}

	// service.instance.id is never derived automatically but is needed for
	// per-instance telemetry and is part of the ClickHouse trace selector;
	// generate one unless OTEL_RESOURCE_ATTRIBUTES already provides it.
	if _, ok := res.Set().Value(semconv.ServiceInstanceIDKey); !ok {
		withInstance, mergeErr := resource.Merge(res, resource.NewWithAttributes(res.SchemaURL(), semconv.ServiceInstanceID(newServiceInstanceID())))
		if mergeErr != nil {
			return nil, fmt.Errorf("init resource: %w", mergeErr)
		}
		res = withInstance
	}

	trExp, err := otlptracehttp.New(ctx, traceExporterOptions(obs.OTLP)...)
	if err != nil {
		return nil, fmt.Errorf("init trace exporter: %w", err)
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(trExp),
		sdktrace.WithResource(res),
	)

	mExp, err := otlpmetrichttp.New(ctx, metricExporterOptions(obs.OTLP)...)
	if err != nil {
		return nil, fmt.Errorf("init metrics exporter: %w", err)
	}
	reader := metric.NewPeriodicReader(mExp, metric.WithInterval(10*time.Second))
	mp := metric.NewMeterProvider(
		metric.WithReader(reader),
		metric.WithResource(res),
	)

	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagation.TraceContext{})

	logExp, err := otlploghttp.New(ctx, logExporterOptions(obs.OTLP)...)
	if err != nil {
		return nil, fmt.Errorf("init log exporter: %w", err)
	}
	lp := sdklog.NewLoggerProvider(
		sdklog.WithProcessor(sdklog.NewBatchProcessor(logExp)),
		sdklog.WithResource(res),
	)
	global.SetLoggerProvider(lp)

	if err := host.Start(host.WithMeterProvider(mp)); err != nil {
		return nil, fmt.Errorf("failed to start host metrics: %w", err)
	}

	return func(ctx context.Context) error {
		var first error
		if err := lp.Shutdown(ctx); err != nil {
			first = err
		}
		if err := mp.Shutdown(ctx); err != nil && first == nil {
			first = err
		}
		if err := tp.Shutdown(ctx); err != nil && first == nil {
			first = err
		}
		return first
	}, nil
}
