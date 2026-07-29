package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// sseTransportWrapper wraps an HTTP transport for self-hosted OpenAI-compatible
// servers (llama.cpp, mlx_lm, etc.). It injects the Accept: text/event-stream
// header for streaming requests, since some self-hosted servers require it for
// proper chunked transfer encoding.
//
// It also retries requests that fail before a connection is ever established.
// Local model servers are typically reached over a LAN, where routing tables
// can briefly disagree about which interface owns the destination IP -- e.g. a
// VM bridge racing the physical interface for the same address -- producing a
// transient "no route to host" or "connection refused" on the very first
// attempt that then succeeds moments later. Because these errors occur during
// the dial itself, no request bytes were ever sent, so retrying is always safe
// regardless of HTTP method or whether the call is a streaming request.
type sseTransportWrapper struct {
	inner      http.RoundTripper
	baseURL    string
	isSelfHost bool
}

// selfHostedDialRetryDelays are the backoff delays between retry attempts for a
// self-hosted request that failed before a connection was established. This is
// the only retry path for requests built outside the OpenAI SDK's own request
// machinery (see chatStreamSSEFallback in chat_sse.go), so it needs enough
// budget on its own to ride out a brief local network hiccup.
var selfHostedDialRetryDelays = []time.Duration{300 * time.Millisecond, 900 * time.Millisecond}

func (t *sseTransportWrapper) RoundTrip(req *http.Request) (*http.Response, error) {
	if !(t.isSelfHost && strings.HasPrefix(req.URL.String(), t.baseURL)) {
		return t.inner.RoundTrip(req)
	}

	bodyBytes, err := bufferRequestBody(req)
	if err != nil {
		return nil, err
	}
	if isStreamingChatRequest(req, bodyBytes) {
		req.Header.Set("Accept", "text/event-stream")
	}

	return t.roundTripWithDialRetry(req, bodyBytes)
}

// bufferRequestBody reads req.Body into memory (if present) and replaces it
// with a fresh reader over the same bytes, so both stream detection and dial
// retries below can consume it without disturbing the caller.
func bufferRequestBody(req *http.Request) ([]byte, error) {
	if req.Body == nil {
		return nil, nil
	}
	bodyBytes, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	return bodyBytes, nil
}

func isStreamingChatRequest(req *http.Request, bodyBytes []byte) bool {
	if req.URL.Query().Get("stream") == "true" {
		return true
	}
	if len(bodyBytes) == 0 {
		return false
	}
	var payload map[string]any
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		return false
	}
	stream, _ := payload["stream"].(bool)
	return stream
}

// roundTripWithDialRetry retries req while the underlying transport reports a
// dial failure, replaying the buffered body on each attempt. It gives up
// immediately on any error that is not a dial failure -- once bytes may have
// reached the server, retrying is no longer unconditionally safe.
func (t *sseTransportWrapper) roundTripWithDialRetry(req *http.Request, bodyBytes []byte) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		if attempt > 0 {
			if bodyBytes != nil {
				req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			}
			if !sleepRespectingContext(req.Context(), selfHostedDialRetryDelays[attempt-1]) {
				return nil, req.Context().Err()
			}
		}
		resp, err := t.inner.RoundTrip(req)
		if err == nil || !isRetryableDialError(err) || attempt >= len(selfHostedDialRetryDelays) {
			return resp, err
		}
	}
}

// isRetryableDialError reports whether err represents a failure to establish a
// connection at all (DNS failure, connection refused, no route to host, dial
// timeout, ...). All of these share net.OpError.Op == "dial", which is exactly
// the property that makes them safe to retry unconditionally: nothing was
// written to the wire.
func isRetryableDialError(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

func sleepRespectingContext(ctx context.Context, d time.Duration) bool {
	if ctx == nil {
		time.Sleep(d)
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
