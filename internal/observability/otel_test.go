package observability

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHasScheme(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		endpoint string
		want     bool
	}{
		{name: "bare host port", endpoint: "otel-collector:4318", want: false},
		{name: "http url", endpoint: "http://otel-collector:4318", want: true},
		{name: "https url", endpoint: "https://collector.example.com:4318", want: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := hasScheme(test.endpoint); got != test.want {
				t.Fatalf("hasScheme(%q) = %v, want %v", test.endpoint, got, test.want)
			}
		})
	}
}

func TestOTLPSignalEndpoint(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		endpoint string
		signal   string
		want     string
	}{
		{
			name:     "base URL",
			endpoint: "http://otel-lgtm.llm-observability.orb.local:4318",
			signal:   "metrics",
			want:     "http://otel-lgtm.llm-observability.orb.local:4318/v1/metrics",
		},
		{
			name:     "trailing slash",
			endpoint: "http://localhost:4318/",
			signal:   "traces",
			want:     "http://localhost:4318/v1/traces",
		},
		{
			name:     "path prefix and query",
			endpoint: "https://collector.example.com/otlp/?tenant=manifold",
			signal:   "logs",
			want:     "https://collector.example.com/otlp/v1/logs?tenant=manifold",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := otlpSignalEndpoint(test.endpoint, test.signal); got != test.want {
				t.Fatalf("otlpSignalEndpoint(%q, %q) = %q, want %q", test.endpoint, test.signal, got, test.want)
			}
		})
	}
}

// Run these probes serially. httptest.Server.Close closes idle connections
// in the default transport, which can interrupt another probe's first dial.
func TestProbeOTLPEndpointAcceptsReachableHTTPService(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/metrics" {
			t.Errorf("probe path = %q, want /v1/metrics", r.URL.Path)
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer server.Close()

	if err := probeOTLPEndpoint(context.Background(), server.URL); err != nil {
		t.Fatalf("probeOTLPEndpoint() error = %v", err)
	}
}

func TestProbeOTLPEndpointReportsTransportFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {}))
	endpoint := server.URL
	server.Close()

	err := probeOTLPEndpoint(context.Background(), endpoint)
	if err == nil {
		t.Fatal("probeOTLPEndpoint() error = nil, want transport failure")
	}
	if !strings.Contains(err.Error(), "OTLP collector is unreachable") {
		t.Fatalf("probeOTLPEndpoint() error = %v, want unreachable context", err)
	}
}

func TestProbeOTLPEndpointSupportsBareHostPort(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	if err := probeOTLPEndpoint(context.Background(), address); err != nil {
		t.Fatalf("probeOTLPEndpoint() error = %v", err)
	}
}
