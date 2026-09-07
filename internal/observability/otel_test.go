package observability

import "testing"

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
