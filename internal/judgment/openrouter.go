package judgment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	jev "github.com/stumble/jev-go"
)

const (
	openRouterDecisionsURL = "https://openrouter.ai/api/alpha/decisions"
	openRouterDefaultModel = "~typesafe/jev-latest"
	openRouterMaxResponse  = 4 << 20
)

// openRouterClient is the application-owned transport for OpenRouter's Jev
// Decisions endpoint. The jev-go SDK supports TypeSafe and Vercel transports,
// but OpenRouter uses a third endpoint while retaining Jev's request/response
// schema.
type openRouterClient struct {
	protocol   string
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
	timeout    time.Duration
	maxRetries int
}

func newOpenRouterClient(cfg Config) (*openRouterClient, error) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = openRouterDecisionsURL
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && (u.Scheme != "http" || !loopbackHost(u.Hostname()))) {
		return nil, fmt.Errorf("judgment: OpenRouter base URL must be HTTPS or loopback HTTP, with no credentials, query, or fragment")
	}
	if strings.ContainsAny(cfg.APIKey, "\r\n") {
		return nil, fmt.Errorf("judgment: API key must not contain newlines")
	}
	if cfg.Timeout < 0 {
		return nil, fmt.Errorf("judgment: timeout cannot be negative")
	}
	apiKey := strings.TrimSpace(cfg.APIKey)
	basePath := strings.TrimRight(u.Path, "/")
	if basePath == "" || basePath == "/api" || basePath == "/api/v1" {
		baseURL = strings.TrimRight(baseURL, "/") + "/api/alpha/decisions"
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" || strings.EqualFold(model, "jev-latest") {
		model = openRouterDefaultModel
	}
	client := http.DefaultClient
	clientCopy := *client
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &openRouterClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		model:      model,
		httpClient: &clientCopy,
		timeout:    timeout,
		maxRetries: cfg.MaxRetries,
	}, nil
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *openRouterClient) Evaluate(ctx context.Context, request jev.Request) (jev.Response, error) {
	return c.evaluateMedia(ctx, request, Media{})
}

func (c *openRouterClient) evaluateMedia(ctx context.Context, request jev.Request, media Media) (result jev.Response, err error) {
	started := time.Now()
	var lastRequestID string
	var lastStatus int
	defer func() {
		provider := c.protocol
		if provider == "" {
			provider = "openrouter"
		}
		fields := log.With().
			Str("provider", provider).
			Str("model", request.Model).
			Str("request_id", lastRequestID).
			Int("question_count", len(request.Questions)).
			Int64("duration_ms", time.Since(started).Milliseconds()).
			Int("http_status", lastStatus)
		logger := fields.Logger()
		if err != nil {
			logger.Warn().Err(err).Msg("openrouter_jev_evaluation_failed")
			return
		}
		fields = fields.
			Str("response_model", result.Model).
			Int("answer_count", len(result.Answers)).
			Int("input_tokens", result.Usage.InputTokens).
			Int("output_tokens", result.Usage.OutputTokens).
			Interface("answers", summarizeOpenRouterAnswers(result.Answers))
		logger = fields.Logger()
		logger.Info().Msg("openrouter_jev_evaluation_succeeded")
	}()
	if ctx == nil {
		return result, errors.New("judgment: context cannot be nil")
	}
	if request.Model == "" {
		request.Model = c.model
	}
	var body []byte
	if c.protocol == "openai" {
		body, err = encodeOpenAIDecision(request)
	} else {
		body, err = json.Marshal(request)
	}
	if err == nil && !media.empty() {
		body, err = addMedia(body, media)
	}
	if err != nil {
		return result, fmt.Errorf("judgment: encode OpenRouter request: %w", err)
	}

	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, c.timeout)
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, c.baseURL, bytes.NewReader(body))
		if err != nil {
			cancel()
			return result, fmt.Errorf("judgment: create OpenRouter request: %w", err)
		}
		if c.apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+c.apiKey)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.httpClient.Do(req)
		var data []byte
		if err == nil {
			data, err = io.ReadAll(io.LimitReader(res.Body, openRouterMaxResponse+1))
			closeErr := res.Body.Close()
			if err == nil {
				err = closeErr
			}
		}
		cancel()

		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			if attempt >= c.maxRetries {
				return result, fmt.Errorf("judgment: OpenRouter request failed: %w", err)
			}
			if err := waitOpenRouter(ctx, openRouterBackoff(attempt)); err != nil {
				return result, err
			}
			continue
		}
		if len(data) > openRouterMaxResponse {
			return result, errors.New("judgment: OpenRouter response exceeds 4 MiB")
		}

		requestID := openRouterRequestID(res.Header)
		lastRequestID = requestID
		lastStatus = res.StatusCode
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			if attempt >= c.maxRetries || !openRouterRetryable(res.StatusCode) {
				return result, openRouterAPIError(res.StatusCode, requestID, data)
			}
			if err := waitOpenRouter(ctx, openRouterRetryDelay(attempt, res.Header)); err != nil {
				return result, err
			}
			continue
		}

		if c.protocol == "openai" {
			err = decodeOpenAIDecision(data, &result)
		} else {
			err = json.Unmarshal(data, &result)
		}
		if err != nil {
			return jev.Response{}, fmt.Errorf("judgment: decode OpenRouter response: %w", err)
		}
		if result.Model == "" || result.Answers == nil {
			return jev.Response{}, errors.New("judgment: OpenRouter response is missing model or answers")
		}
		if err := validateOpenRouterAnswers(request, result); err != nil {
			return jev.Response{}, err
		}
		if requestID == "" {
			var metadata struct {
				ID           string `json:"id"`
				GenerationID string `json:"generation_id"`
			}
			if err := json.Unmarshal(data, &metadata); err == nil {
				requestID = strings.TrimSpace(metadata.ID)
				if requestID == "" {
					requestID = strings.TrimSpace(metadata.GenerationID)
				}
			}
		}
		result.RequestID = requestID
		lastRequestID = requestID
		return result, nil
	}
}

// summarizeOpenRouterAnswers records only typed judgment outputs. State and
// question instructions can contain user conversation content, so they are
// intentionally excluded from request logs.
func summarizeOpenRouterAnswers(answers map[string]jev.Answer) map[string]any {
	summary := make(map[string]any, len(answers))
	for name, answer := range answers {
		item := map[string]any{"type": string(answer.Type)}
		switch answer.Type {
		case jev.QuestionNoul:
			item["noul"] = answer.Noul
		case jev.QuestionChoice:
			item["choice"] = answer.Choice
			if answer.HasConfidence {
				item["confidence"] = answer.Confidence
			}
		case jev.QuestionScore:
			item["score"] = answer.Score
			if answer.HasConfidence {
				item["confidence"] = answer.Confidence
			}
		}
		summary[name] = item
	}
	return summary
}

func validateOpenRouterAnswers(request jev.Request, response jev.Response) error {
	for name, question := range request.Questions {
		answer, ok := response.Answers[name]
		if !ok || answer.Type != question.Type {
			return fmt.Errorf("judgment: OpenRouter response is missing or mismatches question %q", name)
		}
	}
	if len(response.Answers) != len(request.Questions) {
		return errors.New("judgment: OpenRouter response contains unexpected answers")
	}
	return nil
}

func openRouterRequestID(headers http.Header) string {
	for _, name := range []string{"X-Generation-ID", "X-Request-ID", "X-TypeSafe-Request-ID"} {
		if value := strings.TrimSpace(headers.Get(name)); value != "" {
			return value
		}
	}
	return ""
}

func openRouterAPIError(status int, requestID string, data []byte) *jev.APIError {
	apiErr := &jev.APIError{
		StatusCode: status,
		RequestID:  requestID,
		Message:    http.StatusText(status),
		Body:       data,
	}
	var envelope struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  string          `json:"detail"`
		Code    string          `json:"code"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		return apiErr
	}
	if envelope.Message != "" {
		apiErr.Message = envelope.Message
	} else if envelope.Detail != "" {
		apiErr.Message = envelope.Detail
	}
	apiErr.Code = envelope.Code
	if len(envelope.Error) > 0 {
		var message string
		if json.Unmarshal(envelope.Error, &message) == nil && message != "" {
			apiErr.Message = message
		} else {
			var nested struct {
				Message string `json:"message"`
				Code    string `json:"code"`
			}
			if json.Unmarshal(envelope.Error, &nested) == nil {
				if nested.Message != "" {
					apiErr.Message = nested.Message
				}
				if nested.Code != "" {
					apiErr.Code = nested.Code
				}
			}
		}
	}
	return apiErr
}

func openRouterRetryable(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500 && status <= 599
}

func openRouterBackoff(attempt int) time.Duration {
	delay := 500 * time.Millisecond
	for range attempt {
		delay *= 2
		if delay >= 5*time.Second {
			return 5 * time.Second
		}
	}
	return delay
}

func openRouterRetryDelay(attempt int, headers http.Header) time.Duration {
	if raw := strings.TrimSpace(headers.Get("Retry-After-Ms")); raw != "" {
		if ms, err := strconv.ParseInt(raw, 10, 64); err == nil && ms >= 0 && ms <= 60_000 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	if raw := strings.TrimSpace(headers.Get("Retry-After")); raw != "" {
		if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil && seconds >= 0 && seconds <= 60 {
			return time.Duration(seconds) * time.Second
		}
		if date, err := http.ParseTime(raw); err == nil {
			if delay := time.Until(date); delay >= 0 && delay <= time.Minute {
				return delay
			}
		}
	}
	return openRouterBackoff(attempt)
}

func waitOpenRouter(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
