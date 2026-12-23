package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/llm/openai"
	"manifold/internal/llm/providers"
	"manifold/internal/signals"
)

// Only these messages cross the desktop boundary. Provider responses, URLs
// and transport errors can all carry credentials or sensitive text.
type probeFailure struct {
	code    signals.ErrorCode
	message string
}

func (e *probeFailure) Error() string           { return e.message }
func (e *probeFailure) InferenceRequired() bool { return e == listingUnsupported }

var listingUnsupported = &probeFailure{signals.ErrProviderRejected, "This provider does not list models. Enter a model and approve a small test request to verify it."}

func validateSetupEndpoint(p config.ProviderDefault, endpoint, key string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return errors.New("Enter the provider base URL without credentials, query parameters or a fragment.")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	loopback := strings.EqualFold(host, "localhost") || ip.IsLoopback()
	privateLAN := ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
	if u.Scheme != "https" && !(u.Scheme == "http" && (loopback || (p.Auth == "optional" && (key == "" || privateLAN)))) {
		return errors.New("Use HTTPS for this endpoint, or HTTP only for a server on this computer. For a server elsewhere on your network without a key, choose llama.cpp or Local.")
	}
	switch p.Auth {
	case "oauth":
		if key != "" || endpoint != p.BaseURL {
			return errors.New("Use the built-in account endpoint and sign in again.")
		}
	case "key":
		if key == "" {
			return errors.New("Enter the API key for the selected provider.")
		}
	}
	return nil
}

func probeTransportError(err error) error {
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return &probeFailure{signals.ErrInterrupted, "Connection check cancelled."}
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
		return &probeFailure{signals.ErrProviderTimeout, "Connection timed out. Check the endpoint and retry."}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &probeFailure{signals.ErrProviderUnavailable, "Connection refused. Start the model server and check its port."}
	case llm.LocalNetworkBlocked(err):
		return &probeFailure{signals.ErrNetworkUnreachable, "Could not reach the server. " + llm.LocalNetworkAdvice}
	default:
		return &probeFailure{signals.ErrNetworkUnreachable, "Could not connect. Check your network, endpoint and certificate."}
	}
}

func (a *app) setupModelsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req setupCompleteRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeError(w, 400, errors.New("Invalid model list request."))
			return
		}
		a.settingsMu.Lock()
		err := a.useStoredKey(r.Context(), &req)
		a.settingsMu.Unlock()
		if err != nil {
			writeError(w, 400, err)
			return
		}
		p, ok := config.ProviderDefaults(req.Provider)
		if !ok {
			writeError(w, 400, errors.New("Choose a supported provider."))
			return
		}
		endpoint := firstNonEmptyTrimmed(req.BaseURL, p.BaseURL)
		if err := validateSetupEndpoint(p, endpoint, strings.TrimSpace(req.APIKey)); err != nil {
			writeError(w, 400, err)
			return
		}
		client := config.LLMClientConfig{Provider: p.Value}
		client.SetActiveBaseURL(endpoint)
		client.SetActiveAPIKey(strings.TrimSpace(req.APIKey))
		trace := signals.Correlation{Operation: signals.OperationSetup}.ChildSpan()
		models, err := a.listSetupModels(r.Context(), trace, client)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error(), "inferenceRequired": errors.Is(err, listingUnsupported)})
			return
		}
		writeJSON(w, 200, map[string]any{"models": models})
	}
}

// The client shares connection pooling only. No cookies, redirects, implicit
// environment key or credential from an earlier endpoint may follow the probe.
func (a *app) probeClient() *http.Client {
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if a.httpClient != nil {
		c.Transport = a.httpClient.Transport
	}
	return c
}

func (a *app) listSetupModels(ctx context.Context, trace signals.Correlation, client config.LLMClientConfig) (models []string, err error) {
	start := time.Now()
	defer func() { a.recordSetupStep(ctx, trace, signals.StepConnection, start, err) }()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	pd, ok := config.ProviderDefaults(client.Provider)
	if !ok {
		return nil, errSetupInvalid
	}
	key := client.ActiveAPIKey()
	endpoint := client.ActiveBaseURL()
	if err := validateSetupEndpoint(pd, endpoint, key); err != nil {
		return nil, &probeFailure{signals.ErrSettingsInvalid, err.Error()}
	}
	c := a.probeClient()
	if pd.Auth == "oauth" {
		c, err = a.providerAuth.HTTPClient(pd.Value, c)
		if err != nil {
			return nil, &probeFailure{signals.ErrProviderAuth, "Sign in to your account again."}
		}
	}
	suffix := "/models"
	switch pd.Backend {
	case "anthropic":
		suffix = "/v1/models"
	case "google":
		suffix = "/v1beta/models"
	}
	if pd.Value == "openai-account" {
		suffix += "?client_version=" + openai.CodexProtocolClientVersion
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint, "/")+suffix, nil)
	if err != nil {
		return nil, errSetupInvalid
	}
	req.Header.Set("Accept", "application/json")
	if pd.Backend == "anthropic" {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	if key != "" {
		switch pd.Backend {
		case "anthropic":
			req.Header.Set("x-api-key", key)
		case "google":
			req.Header.Set("x-goog-api-key", key)
		default:
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, probeTransportError(err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, &probeFailure{signals.ErrProviderAuth, "Authentication failed. Check the key or sign in again."}
	case http.StatusForbidden:
		return nil, &probeFailure{signals.ErrProviderAuth, "Permission denied. Check model access for this account."}
	case http.StatusTooManyRequests:
		return nil, &probeFailure{signals.ErrProviderRateLimited, "Provider rate limit reached. Wait before retrying."}
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return nil, listingUnsupported
	default:
		if res.StatusCode >= 500 {
			return nil, &probeFailure{signals.ErrProviderUnavailable, "The model server is unavailable. Retry when it is running."}
		}
		return nil, &probeFailure{signals.ErrProviderRejected, "Check the API endpoint and protocol. Redirects are disabled."}
	}
	const limit = 4 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, probeTransportError(err)
	}
	var data struct {
		Data   []struct{ ID string }
		Models []struct{ Name, Slug string }
	}
	if len(b) > limit || json.Unmarshal(b, &data) != nil || (data.Data == nil && data.Models == nil) {
		return nil, &probeFailure{signals.ErrProviderRejected, "Incompatible response. Check the provider and API base URL."}
	}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && len(id) <= 256 && !strings.ContainsAny(id, "\r\n\x00") {
			models = append(models, id)
		}
	}
	for _, row := range data.Data {
		add(row.ID)
	}
	for _, row := range data.Models {
		add(firstNonEmptyTrimmed(row.Slug, strings.TrimPrefix(row.Name, "models/")))
	}
	if len(models) == 0 {
		return nil, &probeFailure{signals.ErrModelNotFound, "No models found. Load a model or check your account permissions."}
	}
	slices.Sort(models)
	return slices.Compact(models), nil
}

func (a *app) verifySetup(ctx context.Context, trace signals.Correlation, client config.LLMClientConfig, allowInference bool) (err error) {
	models, err := a.listSetupModels(ctx, trace, client)
	if err != nil && !(allowInference && errors.Is(err, listingUnsupported)) {
		return err
	}
	start := time.Now()
	defer func() { a.recordSetupStep(ctx, trace, signals.StepModelValidation, start, err) }()
	if err == nil {
		if !slices.Contains(models, client.ActiveModel()) {
			return &probeFailure{signals.ErrModelNotFound, "This server does not list that model. Click Find models and choose one of its models."}
		}
		return nil
	}
	// Only an explicit request, after explaining cost, permits inference.
	probe, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	httpClient := a.probeClient()
	target, _ := url.Parse(client.ActiveBaseURL())
	httpClient.Transport = &testRequestTransport{base: httpClient.Transport, target: target}
	provider, err := providers.BuildWithAuth(client, httpClient, a.providerAuth)
	if err != nil {
		return &probeFailure{signals.ErrProviderRejected, "Could not prepare the selected provider."}
	}
	reply, err := provider.Chat(probe, []llm.Message{{Role: "user", Content: "Reply only with OK."}}, nil, client.ActiveModel())
	if probe.Err() != nil {
		return probeTransportError(probe.Err())
	}
	if err != nil || strings.TrimSpace(reply.Content) == "" {
		return &probeFailure{signals.ErrProviderRejected, "Test request failed. Check the model, endpoint and credentials."}
	}
	return nil
}

// Permit a single inference POST. A provider SDK can otherwise retry,
// or ask a second endpoint to tokenize a response missing usage data.
type testRequestTransport struct {
	base   http.RoundTripper
	target *url.URL
	sent   atomic.Bool
}

func (t *testRequestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != t.target.Scheme || r.URL.Host != t.target.Host || r.Method != http.MethodPost || !t.sent.CompareAndSwap(false, true) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, errors.New("additional setup request refused")
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(r)
}
