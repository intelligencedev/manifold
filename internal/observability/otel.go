package observability

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"manifold/internal/config"

	"go.opentelemetry.io/contrib/instrumentation/host"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/log/global"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/exemplar"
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
	var probeURL string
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

// Even WithResource merges resource.Environment in all three SDKs. Match
// only metadata and HTTP exporter settings used by the pinned SDKs. Do not
// read the entire environment, or block unrelated instrumentation.
func ambientOTLP() bool {
	for _, key := range []string{"OTEL_RESOURCE_ATTRIBUTES", "OTEL_SERVICE_NAME", "OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE", "OTEL_EXPORTER_OTLP_METRICS_DEFAULT_HISTOGRAM_AGGREGATION"} {
		if os.Getenv(key) != "" {
			return true
		}
	}
	for _, scope := range []string{"", "LOGS_", "TRACES_", "METRICS_"} {
		for _, suffix := range []string{"ENDPOINT", "HEADERS", "CERTIFICATE", "CLIENT_CERTIFICATE", "CLIENT_KEY", "INSECURE", "COMPRESSION", "TIMEOUT"} {
			if os.Getenv("OTEL_EXPORTER_OTLP_"+scope+suffix) != "" {
				return true
			}
		}
	}
	return false
}

// InitOTel configures tracing and metrics exporters. Returns a shutdown func.
func InitOTel(ctx context.Context, obs config.ObsConfig) (func(context.Context) error, error) {
	if obs.OTLP == "" {
		return nil, errors.New("otlp endpoint is required")
	}
	if ambientOTLP() {
		return nil, errors.New("OTLP export disabled because the environment supplies collector settings. Local diagnostics are available")
	}
	if err := probeOTLPEndpoint(ctx, obs.OTLP); err != nil {
		return nil, errors.New("OTLP collector is unreachable. Local diagnostics are available")
	}
	res := resource.NewWithAttributes(semconv.SchemaURL, semconv.ServiceName("manifold"), semconv.ServiceVersion(appVersion), semconv.ServiceInstanceID(bootID))

	trExp, err := otlptracehttp.New(ctx, traceExporterOptions(obs.OTLP)...)
	if err != nil {
		return nil, errors.New("OTLP trace exporter could not start. Local diagnostics are available")
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(privateProcessor{sdktrace.NewBatchSpanProcessor(trExp)}),
		sdktrace.WithResource(res),
	)

	mExp, err := otlpmetrichttp.New(ctx, metricExporterOptions(obs.OTLP)...)
	if err != nil {
		_ = tp.Shutdown(ctx)
		return nil, errors.New("OTLP metrics exporter could not start. Local diagnostics are available")
	}
	reader := metric.NewPeriodicReader(mExp, metric.WithInterval(10*time.Second))
	mp := metric.NewMeterProvider(
		metric.WithReader(reader),
		metric.WithExemplarFilter(exemplar.AlwaysOffFilter),
		metric.WithView(metric.NewView(metric.Instrument{Name: "*"}, metric.Stream{AttributeFilter: allowedDimension})),
		metric.WithResource(res),
	)

	logExp, err := otlploghttp.New(ctx, logExporterOptions(obs.OTLP)...)
	if err != nil {
		_ = mp.Shutdown(ctx)
		_ = tp.Shutdown(ctx)
		return nil, errors.New("OTLP log exporter could not start. Local diagnostics are available")
	}
	lp := sdklog.NewLoggerProvider(
		sdklog.WithProcessor(sdklog.NewBatchProcessor(logExp)),
		sdklog.WithResource(res),
	)
	var once sync.Once
	var shutdownErr error
	stop := func(ctx context.Context) error {
		once.Do(func() {
			if errors.Join(lp.Shutdown(ctx), mp.Shutdown(ctx), tp.Shutdown(ctx)) != nil {
				shutdownErr = errors.New("OTLP exporter shutdown failed")
			}
		})
		return shutdownErr
	}
	if err := host.Start(host.WithMeterProvider(mp)); err != nil {
		_ = stop(ctx)
		return nil, errors.New("OTLP host metrics could not start. Local diagnostics are available")
	}
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	global.SetLoggerProvider(lp)
	return stop, nil
}
