package provider

import (
	"encoding/json"
	"errors"
	"strings"
)

// The desktop planner is tool-free. Keep Responses under the same grant,
// bounded client and redaction policy as compatible chat endpoints.
func encodeResponses(req StructuredRequest, model string) ([]byte, error) {
	var input []any
	for _, m := range req.Messages {
		textType := "input_text"
		if m.Role == "assistant" {
			textType = "output_text"
		}
		var content []any
		if len(m.Parts) == 0 {
			content = append(content, map[string]string{"type": textType, "text": m.Text})
		}
		for _, part := range m.Parts {
			switch {
			case part.Type == "text":
				content = append(content, map[string]string{"type": textType, "text": part.Text})
			case part.Type == "image_url" && part.ImageURL != nil:
				if m.Role == "assistant" {
					return nil, errors.New("assistant message cannot contain images")
				}
				content = append(content, map[string]string{"type": "input_image", "image_url": part.ImageURL.URL, "detail": part.ImageURL.Detail})
			default:
				return nil, errors.New("invalid input part")
			}
		}
		input = append(input, map[string]any{"role": m.Role, "content": content})
	}
	payload := map[string]any{"model": model, "input": input, "store": false, "max_output_tokens": max(req.MaxTokens, 2048)}
	if f := req.ResponseFormat; f != nil {
		format := map[string]any{"type": f.Type}
		if s := f.JSONSchema; s != nil {
			format["name"] = s.Name
			format["schema"] = s.Schema
			format["strict"] = s.Strict
		}
		payload["text"] = map[string]any{"format": format}
	}
	return json.Marshal(payload)
}
func decodeResponses(raw []byte, structured bool) (StructuredResponse, error) {
	var out struct {
		Status     string
		Error      *apiProblem
		Incomplete struct{ Reason string } `json:"incomplete_details"`
		Output     []struct {
			Type, Role string
			Content    []struct{ Type, Text string }
		}
		Usage struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		}
	}
	bad := errors.New("provider: expected one completed tool-free response")
	if e := decodeEnvelope(raw, &out); e != nil {
		return StructuredResponse{}, e
	}
	if out.Error != nil {
		return StructuredResponse{}, out.Error.failure()
	}
	if out.Status == "incomplete" {
		if out.Incomplete.Reason == "max_output_tokens" {
			return StructuredResponse{}, &RetryableError{Err: ErrTokenLimit}
		}
		if out.Incomplete.Reason == "content_filter" {
			return StructuredResponse{}, errors.New("provider filtered the response")
		}
		return StructuredResponse{}, temporary("incomplete provider response")
	}
	if out.Status != "completed" {
		return StructuredResponse{}, bad
	}
	var text string
	for _, item := range out.Output {
		if item.Type == "reasoning" {
			continue
		}
		if item.Type != "message" || item.Role != "assistant" || len(item.Content) != 1 || item.Content[0].Type != "output_text" || text != "" {
			return StructuredResponse{}, bad
		}
		text = item.Content[0].Text
	}
	if strings.TrimSpace(text) == "" {
		return StructuredResponse{}, temporary("model returned empty text")
	}
	if structured && !json.Valid([]byte(text)) {
		return StructuredResponse{}, temporary("model returned malformed JSON")
	}
	return StructuredResponse{Content: text, Usage: Usage{InputTokens: out.Usage.Input, OutputTokens: out.Usage.Output}}, nil
}
