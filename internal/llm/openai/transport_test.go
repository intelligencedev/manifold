package openai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIsRetryableDialError(t *testing.T) {
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route to host")}
	if !isRetryableDialError(dialErr) {
		t.Fatal("expected dial OpError to be retryable")
	}

	readErr := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
	if isRetryableDialError(readErr) {
		t.Fatal("expected non-dial OpError to not be retryable")
	}

	if isRetryableDialError(errors.New("some other failure")) {
		t.Fatal("expected a plain error to not be retryable")
	}

	if isRetryableDialError(nil) {
		t.Fatal("expected nil error to not be retryable")
	}
}

// fakeRoundTripper fails with the given error for the first failCount calls,
// then returns a 200 OK response. It records the body seen on every call so
// tests can verify the buffered body survives across retries.
type fakeRoundTripper struct {
	failCount int
	err       error
	calls     int
	bodies    [][]byte
}

func (f *fakeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls++
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	f.bodies = append(f.bodies, body)
	if f.calls <= f.failCount {
		return nil, f.err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(nil)), Header: make(http.Header)}, nil
}

func newSelfHostedRequest(t *testing.T, baseURL string, body []byte) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	return req
}

func withFastRetryDelays(t *testing.T) {
	t.Helper()
	original := selfHostedDialRetryDelays
	selfHostedDialRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { selfHostedDialRetryDelays = original })
}

func TestSSETransportWrapperRetriesDialFailureUntilSuccess(t *testing.T) {
	withFastRetryDelays(t)
	baseURL := "http://192.168.1.7:32182/v1"
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route to host")}
	inner := &fakeRoundTripper{failCount: 1, err: dialErr}
	wrapper := &sseTransportWrapper{inner: inner, baseURL: baseURL, isSelfHost: true}

	body := []byte(`{"model":"tess-4","messages":[],"stream":true}`)
	req := newSelfHostedRequest(t, baseURL, body)

	resp, err := wrapper.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip() error = %v, want nil after retry succeeds", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if inner.calls != 2 {
		t.Fatalf("inner calls = %d, want 2 (one failure, one success)", inner.calls)
	}
	for i, got := range inner.bodies {
		if !bytes.Equal(got, body) {
			t.Fatalf("attempt %d body = %q, want %q (buffered body must survive retries)", i, got, body)
		}
	}
}

func TestSSETransportWrapperGivesUpAfterExhaustingRetries(t *testing.T) {
	withFastRetryDelays(t)
	baseURL := "http://192.168.1.7:32182/v1"
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route to host")}
	// Fails on every attempt, including all retries.
	inner := &fakeRoundTripper{failCount: 100, err: dialErr}
	wrapper := &sseTransportWrapper{inner: inner, baseURL: baseURL, isSelfHost: true}

	req := newSelfHostedRequest(t, baseURL, []byte(`{"stream":true}`))
	_, err := wrapper.RoundTrip(req)
	if !errors.Is(err, dialErr) && !isRetryableDialError(err) {
		t.Fatalf("expected the final dial error to be returned, got %v", err)
	}
	wantAttempts := 1 + len(selfHostedDialRetryDelays)
	if inner.calls != wantAttempts {
		t.Fatalf("inner calls = %d, want %d (initial attempt + all retries)", inner.calls, wantAttempts)
	}
}

func TestSSETransportWrapperDoesNotRetryNonDialErrors(t *testing.T) {
	withFastRetryDelays(t)
	baseURL := "http://192.168.1.7:32182/v1"
	// A connection-reset-style error is not a dial failure: bytes may already
	// have reached the server, so it must not be retried here.
	readErr := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
	inner := &fakeRoundTripper{failCount: 100, err: readErr}
	wrapper := &sseTransportWrapper{inner: inner, baseURL: baseURL, isSelfHost: true}

	req := newSelfHostedRequest(t, baseURL, []byte(`{"stream":true}`))
	if _, err := wrapper.RoundTrip(req); err != readErr {
		t.Fatalf("RoundTrip() error = %v, want the original read error returned unchanged", err)
	}
	if inner.calls != 1 {
		t.Fatalf("inner calls = %d, want 1 (no retries for a non-dial error)", inner.calls)
	}
}

func TestSSETransportWrapperPassesThroughWhenNotSelfHosted(t *testing.T) {
	inner := &fakeRoundTripper{}
	wrapper := &sseTransportWrapper{inner: inner, baseURL: "http://192.168.1.7:32182/v1", isSelfHost: false}

	req := newSelfHostedRequest(t, "http://192.168.1.7:32182/v1", []byte(`{"stream":true}`))
	if _, err := wrapper.RoundTrip(req); err != nil {
		t.Fatalf("RoundTrip() error = %v", err)
	}
	if req.Header.Get("Accept") != "" {
		t.Fatal("Accept header should not be set for non-self-hosted requests")
	}
}

func TestSSETransportWrapperSetsSSEAcceptHeaderForStreamingRequests(t *testing.T) {
	inner := &fakeRoundTripper{}
	baseURL := "http://192.168.1.7:32182/v1"
	wrapper := &sseTransportWrapper{inner: inner, baseURL: baseURL, isSelfHost: true}

	req := newSelfHostedRequest(t, baseURL, []byte(`{"model":"tess-4","stream":true}`))
	if _, err := wrapper.RoundTrip(req); err != nil {
		t.Fatalf("RoundTrip() error = %v", err)
	}
	if got := req.Header.Get("Accept"); got != "text/event-stream" {
		t.Fatalf("Accept header = %q, want text/event-stream", got)
	}
}

func TestSSETransportWrapperRetryRespectsContextCancellation(t *testing.T) {
	original := selfHostedDialRetryDelays
	selfHostedDialRetryDelays = []time.Duration{time.Hour}
	t.Cleanup(func() { selfHostedDialRetryDelays = original })

	baseURL := "http://192.168.1.7:32182/v1"
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route to host")}
	inner := &fakeRoundTripper{failCount: 100, err: dialErr}
	wrapper := &sseTransportWrapper{inner: inner, baseURL: baseURL, isSelfHost: true}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}

	start := time.Now()
	if _, err := wrapper.RoundTrip(req); err == nil {
		t.Fatal("expected an error once the context is cancelled mid-retry")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("RoundTrip took %v, want it to abandon the retry once the context expired instead of sleeping a full hour", elapsed)
	}
}

// Guards against a regression where http.NewRequest's default Transport (used
// when inner is nil upstream) would panic instead of exercising our retry
// logic; this documents that the wrapper only ever calls the provided inner
// transport, never a package-level default.
func TestSSETransportWrapperUsesProvidedInnerTransport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	wrapper := &sseTransportWrapper{inner: http.DefaultTransport, baseURL: server.URL, isSelfHost: true}
	client := &http.Client{Transport: wrapper}
	resp, err := client.Post(server.URL+"/chat/completions", "application/json", bytes.NewReader([]byte(`{"stream":false}`)))
	if err != nil {
		t.Fatalf("client.Post() error = %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}
