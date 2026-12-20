package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

type Usage struct{ InputTokens, OutputTokens int }
type RetryableError struct{ Err error }

func (e *RetryableError) Error() string { return e.Err.Error() }
func (e *RetryableError) Unwrap() error { return e.Err }

type wireMessage struct {
	Refusal   json.RawMessage `json:"refusal"`
	Content   string
	ToolCalls []any `json:"tool_calls"`
}
type OpenAICompat struct {
	BaseURL      string
	APIKey       string
	DefaultModel string
	HTTP         *http.Client
}

type wireResponse struct {
	Error   *apiProblem
	Choices []struct {
		FinishReason string      `json:"finish_reason"`
		Message      wireMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// StatusError is a non-2xx response.
type StatusError struct {
	Code       int
	Body       string
	Detail     string
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	s := fmt.Sprintf("HTTP %d %s", e.Code, http.StatusText(e.Code))
	if e.Detail != "" {
		s += " (" + e.Detail + ")"
	}
	return strings.TrimSpace(s)
}

func Retryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, ErrEgressDenied) || errors.Is(err, ErrRedirectDenied) {
		return false
	}
	var temporary *RetryableError
	if errors.As(err, &temporary) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || strings.Contains(err.Error(), "connection reset")
}
