package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	codexResponsesLiteHeader = "X-OpenAI-Internal-Codex-Responses-Lite"
	// This is the Codex protocol version whose request format Manifold implements.
	// The backend uses it to select compatible entries from the model catalog.
	codexProtocolClientVersion = "0.146.0"
	codexCatalogTTL            = 15 * time.Minute
	codexCatalogTimeout        = 3 * time.Second
	codexCatalogMaxBytes       = 4 << 20
)

type codexTransport struct {
	base    http.RoundTripper
	baseURL string

	catalogMu      sync.Mutex
	catalog        map[string]codexModelInfo
	catalogExpires time.Time
}

type codexModelsResponse struct {
	Models []codexModelInfo `json:"models"`
}

type codexModelInfo struct {
	Slug                              string `json:"slug"`
	UseResponsesLite                  bool   `json:"use_responses_lite"`
	SupportVerbosity                  bool   `json:"support_verbosity"`
	DefaultVerbosity                  string `json:"default_verbosity"`
	SupportsParallelToolCalls         bool   `json:"supports_parallel_tool_calls"`
	SupportsReasoningSummaryParameter *bool  `json:"supports_reasoning_summary_parameter"`
}

func newCodexTransport(base http.RoundTripper, baseURL string) *codexTransport {
	if base == nil {
		base = http.DefaultTransport
	}
	return &codexTransport{
		base:    base,
		baseURL: strings.TrimSuffix(strings.TrimSpace(baseURL), "/"),
	}
}

func (t *codexTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !isCodexResponsesRequest(req) {
		return t.base.RoundTrip(req)
	}

	body, err := requestBody(req)
	if err != nil {
		return nil, fmt.Errorf("read Codex Responses request: %w", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode Codex Responses request: %w", err)
	}

	model, _ := payload["model"].(string)
	info := t.modelInfo(req.Context(), model)
	rewriteCodexResponsesPayload(payload, info)

	rewritten, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode Codex Responses request: %w", err)
	}
	clone := req.Clone(req.Context())
	clone.Header = req.Header.Clone()
	setRequestBody(clone, rewritten)
	if info.UseResponsesLite {
		clone.Header.Set(codexResponsesLiteHeader, "true")
	} else {
		clone.Header.Del(codexResponsesLiteHeader)
	}
	return t.base.RoundTrip(clone)
}

func isCodexResponsesRequest(req *http.Request) bool {
	if req == nil || req.Method != http.MethodPost || req.URL == nil {
		return false
	}
	return strings.HasSuffix(strings.TrimSuffix(req.URL.Path, "/"), "/responses")
}

func requestBody(req *http.Request) ([]byte, error) {
	if req == nil || req.Body == nil {
		return nil, nil
	}
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		defer body.Close()
		return io.ReadAll(body)
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	setRequestBody(req, body)
	return body, nil
}

func setRequestBody(req *http.Request, body []byte) {
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(body)), nil
	}
}

func rewriteCodexResponsesPayload(payload map[string]any, info codexModelInfo) {
	tools, _ := payload["tools"].([]any)
	hasTools := len(tools) > 0

	payload["tool_choice"] = "auto"
	payload["parallel_tool_calls"] = hasTools && info.SupportsParallelToolCalls && !info.UseResponsesLite
	payload["store"] = false
	ensureStringListValue(payload, "include", "reasoning.encrypted_content")

	if info.SupportVerbosity && strings.TrimSpace(info.DefaultVerbosity) != "" {
		text, _ := payload["text"].(map[string]any)
		if text == nil {
			text = map[string]any{}
		}
		if _, exists := text["verbosity"]; !exists {
			text["verbosity"] = info.DefaultVerbosity
		}
		payload["text"] = text
	}

	reasoning, _ := payload["reasoning"].(map[string]any)
	if reasoning == nil {
		reasoning = map[string]any{}
	}
	if info.SupportsReasoningSummaryParameter != nil && !*info.SupportsReasoningSummaryParameter {
		delete(reasoning, "summary")
	}

	if !info.UseResponsesLite {
		if len(reasoning) > 0 {
			payload["reasoning"] = reasoning
		}
		return
	}

	reasoning["context"] = "all_turns"
	payload["reasoning"] = reasoning

	input, _ := payload["input"].([]any)
	prefix := []any{
		map[string]any{
			"type":  "additional_tools",
			"role":  "developer",
			"tools": tools,
		},
	}
	if instructions, _ := payload["instructions"].(string); strings.TrimSpace(instructions) != "" {
		prefix = append(prefix, map[string]any{
			"type": "message",
			"role": "developer",
			"content": []any{
				map[string]any{
					"type": "input_text",
					"text": instructions,
				},
			},
		})
	}
	payload["input"] = append(prefix, input...)
	payload["instructions"] = ""
	delete(payload, "tools")
}

func ensureStringListValue(payload map[string]any, key, value string) {
	items, _ := payload[key].([]any)
	for _, item := range items {
		if item == value {
			return
		}
	}
	payload[key] = append(items, value)
}

func (t *codexTransport) modelInfo(ctx context.Context, model string) codexModelInfo {
	model = strings.TrimSpace(model)
	if model == "" {
		return fallbackCodexModelInfo(model)
	}
	if catalog := t.loadCatalog(ctx); catalog != nil {
		if info, ok := catalog[model]; ok {
			return info
		}
	}
	return fallbackCodexModelInfo(model)
}

func (t *codexTransport) loadCatalog(ctx context.Context) map[string]codexModelInfo {
	t.catalogMu.Lock()
	defer t.catalogMu.Unlock()

	if time.Now().Before(t.catalogExpires) {
		return t.catalog
	}
	t.catalogExpires = time.Now().Add(codexCatalogTTL)
	catalog, err := t.fetchCatalog(ctx)
	if err != nil {
		return t.catalog
	}
	t.catalog = catalog
	return t.catalog
}

func (t *codexTransport) fetchCatalog(ctx context.Context) (map[string]codexModelInfo, error) {
	if t.baseURL == "" {
		return nil, fmt.Errorf("Codex backend base URL is empty")
	}
	modelsURL, err := url.Parse(t.baseURL + "/models")
	if err != nil {
		return nil, err
	}
	query := modelsURL.Query()
	query.Set("client_version", codexProtocolClientVersion)
	modelsURL.RawQuery = query.Encode()

	fetchCtx, cancel := context.WithTimeout(ctx, codexCatalogTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, modelsURL.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, fmt.Errorf("Codex model catalog returned %s", resp.Status)
	}

	var response codexModelsResponse
	decoder := json.NewDecoder(io.LimitReader(resp.Body, codexCatalogMaxBytes))
	if err := decoder.Decode(&response); err != nil {
		return nil, err
	}
	catalog := make(map[string]codexModelInfo, len(response.Models))
	for _, info := range response.Models {
		if slug := strings.TrimSpace(info.Slug); slug != "" {
			catalog[slug] = info
		}
	}
	return catalog, nil
}

func fallbackCodexModelInfo(model string) codexModelInfo {
	info := codexModelInfo{
		Slug:                      model,
		SupportsParallelToolCalls: true,
	}
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna":
		info.UseResponsesLite = true
		info.SupportVerbosity = true
		info.DefaultVerbosity = "low"
	}
	return info
}
