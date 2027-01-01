package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ContentPart is one element of a multimodal chat message.
type ContentPart struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

// ImageURL carries an image reference or inline data URL for vision models.
type ImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

// TextPart returns a plain text content part.
func TextPart(text string) ContentPart {
	return ContentPart{Type: "text", Text: text}
}

// PNGImagePart encodes raw PNG bytes as an inline base64 data URL part.
func PNGImagePart(pngBytes []byte, detail string) ContentPart {
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	return ContentPart{Type: "image_url", ImageURL: &ImageURL{URL: url, Detail: detail}}
}

// MultimodalMessage preserves text-only string serialization when Parts is empty
// and encodes an array of ContentParts when multimodal parts are supplied.
type MultimodalMessage struct {
	Role  string
	Text  string
	Parts []ContentPart
}

func (m MultimodalMessage) MarshalJSON() ([]byte, error) {
	if len(m.Parts) == 0 {
		return json.Marshal(struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}{Role: m.Role, Content: m.Text})
	}
	return json.Marshal(struct {
		Role    string        `json:"role"`
		Content []ContentPart `json:"content"`
	}{Role: m.Role, Content: m.Parts})
}

// ResponseFormat requests structured JSON output from OpenAI-compatible servers.
type ResponseFormat struct {
	Type       string            `json:"type"`
	JSONSchema *JSONSchemaFormat `json:"json_schema,omitempty"`
}

// JSONSchemaFormat specifies a closed JSON schema for structured responses.
type JSONSchemaFormat struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema map[string]any `json:"schema"`
}

// StructuredRequest sends a tool-free multimodal or structured-output request.
// Inner computer-use model calls must never carry tool definitions.
type StructuredRequest struct {
	Model          string
	Messages       []MultimodalMessage
	ResponseFormat *ResponseFormat
	MaxTokens      int
	Temperature    *float64
	// Egress specifies policy/grant context for mandatory egress enforcement.
	// When nil, loopback-only policy with no redirects and no proxies is enforced.
	Egress *EgressContext
}

// StructuredResponse holds the assistant content and token usage.
type StructuredResponse struct {
	Content string
	Usage   Usage
}

type structuredWireRequest struct {
	Model          string              `json:"model"`
	Messages       []MultimodalMessage `json:"messages"`
	ResponseFormat *ResponseFormat     `json:"response_format,omitempty"`
	MaxTokens      int                 `json:"max_tokens,omitempty"`
	Temperature    *float64            `json:"temperature,omitempty"`
}

func requiredClasses(msgs []MultimodalMessage, extra []DataClass) []DataClass {
	seen := map[DataClass]bool{DataClassAXText: true}
	for _, cls := range extra {
		if cls != "" {
			seen[cls] = true
		}
	}
	for _, m := range msgs {
		for _, p := range m.Parts {
			if p.Type == "image_url" || p.ImageURL != nil {
				seen[DataClassPixels] = true
			}
		}
	}
	out := make([]DataClass, 0, len(seen))
	for cls := range seen {
		out = append(out, cls)
	}
	return out
}

// CompleteStructured calls POST {BaseURL}/chat/completions without tools and
// with mandatory egress enforcement on every request. Unrestricted HTTP clients
// are refused, and provider error bodies are redacted before returning.
// Existing text-only Complete requests continue to serialize wireMessage.Content
// as a plain string.
func (c OpenAICompat) CompleteStructured(ctx context.Context, req StructuredRequest) (StructuredResponse, error) {
	model := req.Model
	if model == "" {
		model = c.DefaultModel
	}
	if model == "" {
		return StructuredResponse{}, errors.New("provider: model is required")
	}
	base := strings.TrimRight(c.BaseURL, "/")
	var extraClasses []DataClass
	var policy EgressPolicy
	var grantFn func() *EgressGrant
	var sessionID string
	if req.Egress != nil {
		extraClasses = req.Egress.Classes
		policy = req.Egress.Policy
		sessionID = req.Egress.SessionID
		if req.Egress.GrantProvider != nil {
			grantFn = req.Egress.GrantProvider
		} else if req.Egress.Grant != nil {
			snap := cloneEgressGrant(req.Egress.Grant)
			grantFn = func() *EgressGrant { return snap }
		}
	}
	classes := requiredClasses(req.Messages, extraClasses)

	if isOmniWebSocketURL(base) {
		return c.completeStructuredOmni(ctx, req, model, base, classes, policy, grantFn, sessionID)
	}

	responses := strings.EqualFold(base, "https://api.openai.com/v1")
	endpoint := base + "/chat/completions"
	if responses {
		endpoint = base + "/responses"
	}

	client := c.HTTP
	if client == nil {
		var err error
		client, err = NewRestrictedHTTPClientWithProvider(endpoint, policy, grantFn, model, sessionID, classes)
		if err != nil {
			return StructuredResponse{}, err
		}
	} else {
		rt, ok := client.Transport.(*egressRoundTripper)
		if !ok {
			return StructuredResponse{}, fmt.Errorf("%w: unrestricted HTTP client is forbidden for structured desktop inference", ErrEgressDenied)
		}
		var overrideGrant *EgressGrant
		if grantFn != nil {
			overrideGrant = grantFn()
		}
		if err := rt.checkClassesAndOrigin(endpoint, model, sessionID, classes, overrideGrant); err != nil {
			return StructuredResponse{}, err
		}
	}

	wr := structuredWireRequest{
		Model:          model,
		Messages:       req.Messages,
		ResponseFormat: req.ResponseFormat,
		MaxTokens:      req.MaxTokens,
		Temperature:    req.Temperature,
	}
	var body []byte
	var err error
	if responses {
		body, err = encodeResponses(req, model)
	} else {
		body, err = json.Marshal(wr)
	}
	if err != nil {
		return StructuredResponse{}, errors.New("provider: encode structured request failed")
	}
	ctx = context.WithValue(ctx, requestScopeKey{}, requestScope{classes: classes, grant: grantFn})
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return StructuredResponse{}, fmt.Errorf("%w: invalid request endpoint", ErrEgressDenied)
	}
	hr.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		hr.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := client.Do(hr)
	if err != nil {
		return StructuredResponse{}, TransportError("inference request", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return StructuredResponse{}, HTTPFailure(resp)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if err != nil {
		return StructuredResponse{}, TransportError("response read", err)
	}
	if responses {
		return decodeResponses(raw, req.ResponseFormat != nil)
	}
	var out wireResponse
	if err := decodeEnvelope(raw, &out); err != nil {
		return StructuredResponse{}, err
	}
	if out.Error != nil {
		return StructuredResponse{}, out.Error.failure()
	}
	if len(out.Choices) != 1 {
		return StructuredResponse{}, temporary(fmt.Sprintf("expected one response choice, received %d", len(out.Choices)))
	}
	choice := out.Choices[0]
	switch choice.FinishReason {
	case "length", "max_tokens":
		return StructuredResponse{}, &RetryableError{Err: ErrTokenLimit}
	case "content_filter":
		return StructuredResponse{}, errors.New("provider filtered the response")
	}
	if len(choice.Message.ToolCalls) > 0 {
		return StructuredResponse{}, errors.New("provider returned unexpected tool calls")
	}
	if len(choice.Message.Refusal) > 0 && string(choice.Message.Refusal) != "null" && string(choice.Message.Refusal) != "\"\"" {
		return StructuredResponse{}, errors.New("model refused the request")
	}
	if strings.TrimSpace(choice.Message.Content) == "" {
		return StructuredResponse{}, temporary("model returned empty text")
	}
	if req.ResponseFormat != nil && (req.ResponseFormat.Type == "json_schema" || req.ResponseFormat.Type == "json_object") && !json.Valid([]byte(out.Choices[0].Message.Content)) {
		return StructuredResponse{}, temporary("model returned malformed JSON")
	}
	return StructuredResponse{
		Content: out.Choices[0].Message.Content,
		Usage:   Usage{InputTokens: out.Usage.PromptTokens, OutputTokens: out.Usage.CompletionTokens},
	}, nil
}
