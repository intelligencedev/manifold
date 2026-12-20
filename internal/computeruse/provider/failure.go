package provider

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// These diagnostics can reach both the chat transcript and the desktop
// journal. Never include the raw URL, body, provider message, or model text.
var ErrTokenLimit = errors.New("model response truncated at the output token limit")

func temporary(reason string) error { return &RetryableError{Err: errors.New(reason)} }

func TransportError(stage string, err error) error {
	var wrapper *url.Error
	if errors.As(err, &wrapper) {
		err = wrapper.Err
	}
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var op *net.OpError
	var errno syscall.Errno
	var n net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, ErrEgressDenied):
		return ErrEgressDenied
	case errors.Is(err, ErrRedirectDenied):
		return ErrRedirectDenied
	case errors.As(err, &cert):
		return errors.New("TLS certificate verification failed")
	case errors.As(err, &dns):
		if dns.IsNotFound {
			return errors.New("DNS host not found")
		}
		return temporary("DNS lookup failed")
	case errors.As(err, &n) && n.Timeout():
		if errors.As(err, &op) && op.Op == "dial" {
			return temporary("connection timed out")
		}
		return temporary(stage + " timed out")
	case errors.As(err, &errno):
		return temporary(stage + " failed: " + errno.Error())
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return temporary(stage + " interrupted: unexpected EOF")
	case strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		return errors.New("TLS endpoint returned plain HTTP")
	case strings.Contains(err.Error(), "connection reset"):
		return temporary(stage + " failed: connection reset")
	default:
		return temporary(fmt.Sprintf("%s failed (%T)", stage, err))
	}
}

// Only known machine-readable values can leave the provider boundary.
type apiProblem struct {
	Code  string
	Type  string
	Param string
}

func (p apiProblem) detail() string {
	for _, key := range []string{p.Code, p.Type} {
		switch key {
		case "context_length_exceeded", "invalid_api_key", "insufficient_quota", "model_not_found", "rate_limit_exceeded", "server_error", "overloaded_error", "invalid_image", "unsupported_image", "invalid_json_schema", "content_filter", "unsupported_parameter", "unsupported_value", "invalid_request_error", "authentication_error", "permission_error", "invalid_model", "model_not_loaded", "timeout", "bad_request":
			return key
		}
	}
	return ""
}

func HTTPFailure(resp *http.Response) error {
	var envelope struct{ Error apiProblem }
	_ = json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&envelope)
	se := &StatusError{Code: resp.StatusCode, Body: "[redacted]", Detail: envelope.Error.detail()}
	switch envelope.Error.Param {
	case "messages", "response_format", "temperature", "model", "max_tokens", "max_output_tokens", "input", "text.format":
		se.Detail = strings.TrimSpace(se.Detail + " " + envelope.Error.Param)
	}
	if v := resp.Header.Get("Retry-After"); v != "" {
		if secs, e := strconv.ParseUint(v, 10, 32); e == nil {
			se.RetryAfter = time.Duration(secs) * time.Second
		} else if at, e := http.ParseTime(v); e == nil {
			se.RetryAfter = time.Until(at)
		}
	}
	if envelope.Error.detail() == "insufficient_quota" {
		return se
	}
	switch code := resp.StatusCode; {
	case code == 408, code == 425, code == 429, code >= 500 && code < 600 && code != 501 && code != 505:
		return &RetryableError{Err: se}
	}
	return se
}

func decodeEnvelope(raw []byte, out any) error {
	if len(raw) > 8<<20 {
		return errors.New("provider response exceeded 8 MiB")
	}
	if len(raw) == 0 {
		return temporary("empty HTTP response body")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		var syn *json.SyntaxError
		if errors.As(err, &syn) {
			return temporary(fmt.Sprintf("invalid provider JSON at byte %d", syn.Offset))
		}
		return temporary("unexpected provider response format")
	}
	return nil
}

func (p apiProblem) failure() error {
	switch code := p.detail(); code {
	case "server_error", "overloaded_error", "rate_limit_exceeded", "timeout":
		return temporary("provider reported " + code)
	case "":
		return errors.New("provider returned an error object without a recognized code")
	default:
		return errors.New("provider reported " + code)
	}
}
