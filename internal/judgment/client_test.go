package judgment

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	jev "github.com/stumble/jev-go"
)

func TestClientEvaluateUsesTypedSDKRequest(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/v1/systemone", r.URL.Path)
		var request struct {
			State     map[string]any            `json:"state"`
			Questions map[string]map[string]any `json:"questions"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		require.Equal(t, "text", request.State["candidate"])
		require.Equal(t, "noul", request.Questions["useful"]["type"])
		_, _ = io.WriteString(w, `{"model":"jev-test","answers":{"useful":{"type":"noul","noul":0.9}},"usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer server.Close()

	client, err := New(Config{APIKey: "test", BaseURL: server.URL, Timeout: time.Second})
	require.NoError(t, err)
	response, err := client.Evaluate(context.Background(), map[string]any{"candidate": "text"}, map[string]Question{
		"useful": Noul("Does the candidate directly support the query?"),
	})
	require.NoError(t, err)
	require.Equal(t, 0.9, response.Answers["useful"].Noul)
}

func TestClientEvaluateUsesOpenRouterDecisionsEndpoint(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/api/alpha/decisions", r.URL.Path)
		require.Equal(t, "Bearer openrouter-test-key", r.Header.Get("Authorization"))
		var request struct {
			Model     string                    `json:"model"`
			State     map[string]any            `json:"state"`
			Questions map[string]map[string]any `json:"questions"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		require.Equal(t, "~typesafe/jev-latest", request.Model)
		require.Equal(t, "text", request.State["candidate"])
		require.Equal(t, "noul", request.Questions["useful"]["type"])
		w.Header().Set("X-Generation-ID", "generation-123")
		_, _ = io.WriteString(w, `{"model":"typesafe/jev-1.13","provider":"TypeSafe","answers":{"useful":{"type":"noul","noul":0.9}},"usage":{"input_tokens":3,"output_tokens":0,"cost":0}}`)
	}))
	defer server.Close()

	client, err := New(Config{Provider: "openrouter", APIKey: "openrouter-test-key", BaseURL: server.URL, Timeout: time.Second})
	require.NoError(t, err)
	response, err := client.Evaluate(context.Background(), map[string]any{"candidate": "text"}, map[string]Question{
		"useful": Noul("Does the candidate directly support the query?"),
	})
	require.NoError(t, err)
	require.Equal(t, 0.9, response.Answers["useful"].Noul)
	require.Equal(t, "generation-123", response.RequestID)
	require.Equal(t, 3, response.Usage.InputTokens)
}

func TestNewRejectsMissingCredentialsAndInvalidProvider(t *testing.T) {
	t.Parallel()
	_, err := New(Config{})
	require.ErrorContains(t, err, "API key")
	_, err = New(Config{APIKey: "test", Provider: "unknown"})
	require.ErrorContains(t, err, "unsupported provider")
}

func TestNewOpenRouterUsesDefaultEndpointAndModel(t *testing.T) {
	t.Parallel()
	client, err := New(Config{Provider: "openrouter", APIKey: "test"})
	require.NoError(t, err)
	require.Equal(t, "~typesafe/jev-latest", client.model)
	openRouter, ok := client.evaluator.(*openRouterClient)
	require.True(t, ok)
	require.Equal(t, openRouterDecisionsURL, openRouter.baseURL)
}

func TestEvaluateRejectsNilContext(t *testing.T) {
	t.Parallel()
	client, err := New(Config{APIKey: "test", BaseURL: "http://127.0.0.1:1"})
	require.NoError(t, err)
	_, err = client.Evaluate(nil, nil, map[string]Question{"x": Noul("x")}) //nolint:staticcheck // a nil context is the case under test
	require.ErrorContains(t, err, "nil context")
}

func TestClientPreservesAPIErrorForStructuredHandling(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-TypeSafe-Request-ID", "req-zeromem")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid question","code":"invalid_request"}}`)
	}))
	defer server.Close()

	client, err := New(Config{APIKey: "test", BaseURL: server.URL, Timeout: time.Second})
	require.NoError(t, err)
	_, err = client.Evaluate(context.Background(), "state", map[string]Question{
		"support": Noul("Does this support the query?"),
	})
	var apiErr *jev.APIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, http.StatusUnprocessableEntity, apiErr.StatusCode)
	require.Equal(t, "req-zeromem", apiErr.RequestID)
	require.Equal(t, "invalid_request", apiErr.Code)
}

func TestOpenRouterPreservesAPIErrorForStructuredHandling(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/alpha/decisions", r.URL.Path)
		w.Header().Set("X-Generation-ID", "generation-error")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid question","code":"invalid_request"}}`)
	}))
	defer server.Close()

	client, err := New(Config{Provider: "openrouter", APIKey: "test", BaseURL: server.URL + "/api/alpha/decisions", Timeout: time.Second})
	require.NoError(t, err)
	_, err = client.Evaluate(context.Background(), "state", map[string]Question{
		"support": Noul("Does this support the query?"),
	})
	var apiErr *jev.APIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, http.StatusUnprocessableEntity, apiErr.StatusCode)
	require.Equal(t, "generation-error", apiErr.RequestID)
	require.Equal(t, "invalid_request", apiErr.Code)
}

func TestClientPreservesContextCancellation(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Errorf("request should not be sent after cancellation")
	}))
	defer server.Close()

	client, err := New(Config{APIKey: "test", BaseURL: server.URL, Timeout: time.Second})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.Evaluate(ctx, "state", map[string]Question{"support": Noul("support?")})
	require.Error(t, err)
	require.True(t, errors.Is(err, context.Canceled), "error = %v", err)
}

func TestClientPreservesRateLimitAndInvalidResponseFailures(t *testing.T) {
	t.Parallel()
	rateLimited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"message":"slow down"}}`)
	}))
	defer rateLimited.Close()
	client, err := New(Config{APIKey: "test", BaseURL: rateLimited.URL, Timeout: time.Second, MaxRetries: 0})
	require.NoError(t, err)
	_, err = client.Evaluate(context.Background(), "state", map[string]Question{"support": Noul("support?")})
	var apiErr *jev.APIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)

	invalid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer invalid.Close()
	client, err = New(Config{APIKey: "test", BaseURL: invalid.URL, Timeout: time.Second})
	require.NoError(t, err)
	_, err = client.Evaluate(context.Background(), "state", map[string]Question{"support": Noul("support?")})
	require.ErrorContains(t, err, "missing model or answers")
}
