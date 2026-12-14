package agentd

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"manifold/internal/config"
	"manifold/internal/observability"

	"golang.org/x/net/http/httpguts"
)

// Tuning can contain private application headers and vendor-defined data.
// Keep the payload encrypted and bind it to the verified destination.
type providerOptions struct {
	ExtraParams  map[string]any                     `json:"extraParams"`
	ExtraHeaders map[string]string                  `json:"extraHeaders,omitempty"`
	MaxTokens    int64                              `json:"maxTokens,omitempty"`
	PromptCache  *config.AnthropicPromptCacheConfig `json:"promptCache,omitempty"`
	Timeout      int                                `json:"timeoutSeconds,omitempty"`
	ContextCache *config.GoogleContextCacheConfig   `json:"contextCache,omitempty"`
}

func activeOptions(c config.LLMClientConfig) providerOptions {
	switch c.Backend() {
	case "anthropic":
		return providerOptions{ExtraParams: c.Anthropic.ExtraParams, MaxTokens: c.Anthropic.MaxTokens, PromptCache: &c.Anthropic.PromptCache}
	case "google":
		return providerOptions{ExtraParams: c.Google.ExtraParams, Timeout: c.Google.Timeout, ContextCache: &c.Google.ContextCache}
	default:
		return providerOptions{ExtraParams: c.OpenAI.ExtraParams, ExtraHeaders: c.OpenAI.ExtraHeaders}
	}
}

func (o providerOptions) apply(c *config.LLMClientConfig) error {
	for name, value := range o.ExtraHeaders {
		if !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) {
			return errors.New("Invalid provider header.")
		}
		switch strings.ToLower(name) {
		case "authorization", "host", "proxy-authorization", "cookie", "x-api-key", "content-length", "connection", "transfer-encoding":
			return errors.New("This header is managed by Manifold.")
		}
	}
	if o.Timeout < 0 || o.MaxTokens < 0 {
		return errors.New("Token limits and timeouts cannot be negative.")
	}
	switch c.Backend() {
	case "anthropic":
		c.Anthropic.ExtraParams = o.ExtraParams
		c.Anthropic.MaxTokens = o.MaxTokens
		if o.PromptCache != nil {
			c.Anthropic.PromptCache = *o.PromptCache
		}
	case "google":
		c.Google.ExtraParams = o.ExtraParams
		c.Google.Timeout = o.Timeout
		if o.ContextCache != nil {
			c.Google.ContextCache = *o.ContextCache
		}
	default:
		c.OpenAI.ExtraParams = o.ExtraParams
		c.OpenAI.ExtraHeaders = o.ExtraHeaders
	}
	return nil
}

func maskedHeaders(headers map[string]string) map[string]string {
	if headers == nil {
		return nil
	}
	out := make(map[string]string, len(headers))
	for name := range headers {
		out[name] = observability.RedactedValue
	}
	return out
}

func (a *app) projectDesktopProvider(settings *agentdSettings, cfg *config.Config) {
	if a.desktopSettings == nil {
		return
	}
	settings.DisconnectPending = a.desktopSettings.current.Disconnected && !a.cfg.LLMClient.Disconnected
	if !a.desktopSettings.current.BeforeSetup {
		settings.ProviderRevision = a.desktopSettings.current.Revision
	}
	settings.LLMAPIKey = ""
	settings.EmbedAPIKey = ""
	settings.EmbedAPIHeaders = nil
	cfg.Embedding.APIKey = ""
	cfg.Embedding.Headers = nil
	cfg.LLMClient.OpenAI.ExtraHeaders = maskedHeaders(cfg.LLMClient.OpenAI.ExtraHeaders)
	cfg.Summary.LLMClient.OpenAI.ExtraHeaders = maskedHeaders(cfg.Summary.LLMClient.OpenAI.ExtraHeaders)
	if settings.ProviderRevision != 0 {
		options := activeOptions(cfg.LLMClient)
		settings.ProviderOptions = &options
	}
}

func (a *app) saveProviderOptions(w http.ResponseWriter, revision uint64, patch any) {
	d := a.desktopSettings
	if d == nil || d.current.BeforeSetup || revision == 0 || revision != d.current.Revision {
		writeError(w, http.StatusConflict, errStaleRevision)
		return
	}
	fields, ok := patch.(map[string]any)
	if !ok {
		writeError(w, 400, errSetupInvalid)
		return
	}
	candidate := cloneSetupLLMClient(a.cfg.LLMClient)
	original := activeOptions(candidate)
	raw, err := json.Marshal(original)
	var current map[string]any
	if err != nil || json.Unmarshal(raw, &current) != nil {
		writeError(w, 500, errSetupInvalid)
		return
	}
	restoreRedactedConfigValues(fields, current)
	raw, err = json.Marshal(fields)
	if err != nil || len(raw) > 128<<10 {
		writeError(w, 400, errors.New("Provider options are too large."))
		return
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var options providerOptions
	if err := dec.Decode(&options); err != nil {
		writeError(w, 400, errors.New("Invalid provider options."))
		return
	}
	if err := options.apply(&candidate); err != nil {
		writeError(w, 400, err)
		return
	}
	next, connection, err := buildPrimary(candidate, a.httpClient, a.providerAuth)
	if err != nil {
		writeError(w, 400, errors.New("Could not prepare this provider."))
		return
	}
	if err := d.commitOptions(revision, candidate, &options); err != nil {
		writeError(w, 500, errors.New("Could not save provider options. Check storage and retry."))
		return
	}
	a.cfg.LLMClient = candidate
	a.llm, a.primaryConnection = next, connection
	if a.engine != nil {
		a.engine.LLM = next
	}
	writeJSON(w, 200, a.currentAgentdSettings())
}
