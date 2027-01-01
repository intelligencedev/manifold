package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const (
	omniDialTimeout     = 10 * time.Second
	omniCloseTimeout    = 2 * time.Second
	omniMaxMessageBytes = 16 << 20
	omniMaxImageDim     = 1280
	omniJPEGQuality     = 90
)

func isOmniWebSocketURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "ws://") || strings.HasPrefix(lower, "wss://")
}

type omniDiagnostic struct {
	Message string `json:"message"`
}

type omniMetrics struct {
	NTokens int `json:"n_tokens"`
}

type omniWireEvent struct {
	Type       string          `json:"type"`
	Text       string          `json:"text"`
	Reason     string          `json:"reason"`
	Diagnostic *omniDiagnostic `json:"diagnostic"`
	Metrics    *omniMetrics    `json:"metrics"`
}

func formatOmniReason(reason string, diag *omniDiagnostic, fallback string) string {
	r := strings.TrimSpace(reason)
	msg := ""
	if diag != nil {
		msg = strings.TrimSpace(diag.Message)
	}
	switch {
	case r != "" && msg != "":
		return r + ": " + msg
	case msg != "":
		return msg
	case r != "":
		return r
	default:
		return fallback
	}
}

// completeStructuredOmni runs one tool-free multimodal turn against a
// llama.cpp-omni /backend WebSocket in mode="turn_based" (with TTS disabled).
// Every call enforces the same egress policy, grant, and DNS-rebinding checks
// as HTTP CompleteStructured, and closes the session cleanly so single-session
// omni servers release their slot immediately.
func (c OpenAICompat) completeStructuredOmni(
	ctx context.Context,
	req StructuredRequest,
	model, endpoint string,
	classes []DataClass,
	policy EgressPolicy,
	grantFn func() *EgressGrant,
	sessionID string,
) (StructuredResponse, error) {
	nowFn := policy.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	var grant *EgressGrant
	if grantFn != nil {
		grant = grantFn()
	}
	_, local, err := ValidateEndpoint(endpoint, grant, model, sessionID, classes, nowFn())
	if err != nil {
		return StructuredResponse{}, err
	}

	timeout := policy.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	dialer := websocket.Dialer{
		Proxy:            nil, // never follow HTTP_PROXY / HTTPS_PROXY env overrides
		HandshakeTimeout: omniDialTimeout,
		NetDialContext:   restrictedDialContext(policy.LookupIP, local),
	}
	headers := http.Header{}
	if c.APIKey != "" {
		headers.Set("Authorization", "Bearer "+c.APIKey)
	}
	conn, _, err := dialer.DialContext(ctx, endpoint, headers)
	if err != nil {
		if errors.Is(err, ErrEgressDenied) || errors.Is(err, ErrRedirectDenied) {
			return StructuredResponse{}, err
		}
		return StructuredResponse{}, TransportError("omni websocket connect", err)
	}
	conn.SetReadLimit(omniMaxMessageBytes)

	stopCancel := context.AfterFunc(ctx, func() {
		if nc := conn.NetConn(); nc != nil {
			_ = nc.SetDeadline(time.Now())
		}
	})
	defer func() {
		stopCancel()
		if nc := conn.NetConn(); nc != nil {
			_ = nc.SetWriteDeadline(time.Now().Add(omniCloseTimeout))
		}
		_ = conn.WriteJSON(map[string]any{"type": "session.close"})
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(omniCloseTimeout),
		)
		_ = conn.Close()
	}()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetReadDeadline(deadline)
		_ = conn.SetWriteDeadline(deadline)
	}

	// Step 1: initialize a turn-based, text-only output session (no TTS overhead).
	initMsg := map[string]any{
		"type": "session.init",
		"payload": map[string]any{
			"mode":           "turn_based",
			"fc_duplex":      false,
			"use_tts":        false,
			"generate_audio": false,
		},
	}
	if err := conn.WriteJSON(initMsg); err != nil {
		return StructuredResponse{}, TransportError("omni session.init", err)
	}

	var initResp omniWireEvent
	if err := conn.ReadJSON(&initResp); err != nil {
		if ctx.Err() != nil {
			return StructuredResponse{}, ctx.Err()
		}
		return StructuredResponse{}, TransportError("omni session.created", err)
	}
	if initResp.Type != "session.created" {
		reason := formatOmniReason(initResp.Reason, initResp.Diagnostic, fmt.Sprintf("unexpected init response %q", initResp.Type))
		if strings.Contains(strings.ToLower(reason), "active session") || strings.Contains(strings.ToLower(reason), "busy") {
			return StructuredResponse{}, temporary("omni server busy: " + reason)
		}
		return StructuredResponse{}, fmt.Errorf("omni session init failed: %s", reason)
	}

	// Step 2: send messages + JPEG-normalized screenshots via input.append.
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 1536
	}
	omniMsgs := encodeOmniMessages(req.Messages, req.ResponseFormat)
	appendMsg := map[string]any{
		"type": "input.append",
		"input": map[string]any{
			"input_id":  "cu-step",
			"streaming": false,
			"messages":  omniMsgs,
			"generation": map[string]any{
				"max_new_tokens": maxTokens,
			},
		},
	}
	if err := conn.WriteJSON(appendMsg); err != nil {
		return StructuredResponse{}, TransportError("omni input.append", err)
	}

	// Step 3: wait for response.done (accumulating any text deltas as fallback).
	var deltas strings.Builder
	var fullText string
	var outTokens int
	for {
		var ev omniWireEvent
		if err := conn.ReadJSON(&ev); err != nil {
			if ctx.Err() != nil {
				return StructuredResponse{}, ctx.Err()
			}
			return StructuredResponse{}, TransportError("omni response read", err)
		}
		switch ev.Type {
		case "response.text.delta":
			if ev.Text != "" {
				deltas.WriteString(ev.Text)
			}
		case "response.done":
			fullText = ev.Text
			if strings.TrimSpace(fullText) == "" {
				fullText = deltas.String()
			}
			if ev.Metrics != nil && ev.Metrics.NTokens > 0 {
				outTokens = ev.Metrics.NTokens
			}
			goto done
		case "session.closed":
			return StructuredResponse{}, temporary("omni session closed: " + formatOmniReason(ev.Reason, ev.Diagnostic, "closed before response"))
		case "error":
			return StructuredResponse{}, fmt.Errorf("omni server error: %s", formatOmniReason(ev.Reason, ev.Diagnostic, "unknown error"))
		}
	}

done:
	content := strings.TrimSpace(stripThinkingTags(fullText))
	if content == "" {
		return StructuredResponse{}, temporary("model returned empty text")
	}
	if req.ResponseFormat != nil && (req.ResponseFormat.Type == "json_schema" || req.ResponseFormat.Type == "json_object") {
		extracted, ok := extractJSONObject(content)
		if !ok {
			return StructuredResponse{}, temporary("model returned malformed JSON")
		}
		content = extracted
	}
	return StructuredResponse{
		Content: content,
		Usage:   Usage{OutputTokens: outTokens},
	}, nil
}

func encodeOmniMessages(msgs []MultimodalMessage, format *ResponseFormat) []MultimodalMessage {
	schemaNote := formatJSONSchemaPrompt(format)
	out := make([]MultimodalMessage, 0, len(msgs)+1)
	injected := false
	for _, m := range msgs {
		cp := MultimodalMessage{Role: m.Role, Text: m.Text}
		if m.Role == "system" && schemaNote != "" && !injected {
			if len(m.Parts) == 0 {
				cp.Text = strings.TrimSpace(m.Text) + "\n\n" + schemaNote
			} else {
				cp.Parts = append(make([]ContentPart, 0, len(m.Parts)+1), m.Parts...)
				cp.Parts = append(cp.Parts, TextPart(schemaNote))
			}
			injected = true
			out = append(out, cp)
			continue
		}
		if len(m.Parts) > 0 {
			cp.Parts = make([]ContentPart, 0, len(m.Parts))
			for _, p := range m.Parts {
				if p.Type == "image_url" && p.ImageURL != nil {
					cp.Parts = append(cp.Parts, ContentPart{
						Type: "image_url",
						ImageURL: &ImageURL{
							URL:    normalizeOmniImageURL(p.ImageURL.URL),
							Detail: p.ImageURL.Detail,
						},
					})
				} else {
					cp.Parts = append(cp.Parts, p)
				}
			}
		}
		out = append(out, cp)
	}
	if schemaNote != "" && !injected {
		out = append([]MultimodalMessage{{Role: "system", Text: schemaNote}}, out...)
	}
	return out
}

// normalizeOmniImageURL converts PNG data URLs to compact JPEG data URLs so
// llama.cpp-omni's TempMediaFiles::write_image_jpeg receives genuine JPEG bytes
// and faster LAN/vision prefill. Non-PNG or unparseable payloads pass through.
func normalizeOmniImageURL(rawURL string) string {
	const pngPrefix = "data:image/png;base64,"
	if !strings.HasPrefix(rawURL, pngPrefix) {
		return rawURL
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(rawURL, pngPrefix))
	if err != nil || len(raw) == 0 {
		return rawURL
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return rawURL
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return rawURL
	}
	dst := src
	if w > omniMaxImageDim || h > omniMaxImageDim {
		nw, nh := w, h
		if w >= h {
			nw = omniMaxImageDim
			nh = max(1, (h*omniMaxImageDim)/w)
		} else {
			nh = omniMaxImageDim
			nw = max(1, (w*omniMaxImageDim)/h)
		}
		scaled := image.NewRGBA(image.Rect(0, 0, nw, nh))
		for y := range nh {
			sy := b.Min.Y + (y*h)/nh
			for x := range nw {
				sx := b.Min.X + (x*w)/nw
				scaled.Set(x, y, src.At(sx, sy))
			}
		}
		dst = scaled
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: omniJPEGQuality}); err != nil {
		return rawURL
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// formatJSONSchemaPrompt builds a compact JSON output contract for endpoints
// (like llama.cpp-omni turn_based) that do not implement OpenAI's server-side
// response_format json_schema grammar.
func formatJSONSchemaPrompt(format *ResponseFormat) string {
	if format == nil || (format.Type != "json_schema" && format.Type != "json_object") {
		return ""
	}
	var b strings.Builder
	b.WriteString("OUTPUT FORMAT REQUIREMENT:\n")
	b.WriteString("Reply with ONLY a single raw JSON object. Do not include markdown fences, explanations, or any text outside the JSON object.\n")
	if format.JSONSchema != nil && format.JSONSchema.Schema != nil {
		if props, ok := format.JSONSchema.Schema["properties"].(map[string]any); ok && len(props) > 0 {
			keys := make([]string, 0, len(props))
			for k := range props {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			b.WriteString("Use ONLY these exact JSON property names (do not rename or invent keys):\n")
			for _, k := range keys {
				spec, _ := props[k].(map[string]any)
				typ, _ := spec["type"].(string)
				fmt.Fprintf(&b, "- %q (%s)", k, typ)
				if enumVals, ok := spec["enum"].([]string); ok && len(enumVals) > 0 {
					fmt.Fprintf(&b, " one of [%s]", strings.Join(enumVals, ", "))
				} else if enumAny, ok := spec["enum"].([]any); ok && len(enumAny) > 0 {
					strs := make([]string, 0, len(enumAny))
					for _, v := range enumAny {
						strs = append(strs, fmt.Sprint(v))
					}
					fmt.Fprintf(&b, " one of [%s]", strings.Join(strs, ", "))
				}
				b.WriteByte('\n')
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func stripThinkingTags(s string) string {
	for {
		start := strings.Index(s, "<think>")
		if start < 0 {
			return s
		}
		end := strings.Index(s[start:], "</think>")
		if end < 0 {
			return s[:start]
		}
		s = s[:start] + s[start+end+len("</think>"):]
	}
}

// extractJSONObject extracts and validates a single JSON object from text,
// tolerating markdown code fences or brief surrounding prose.
func extractJSONObject(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	if strings.HasPrefix(trimmed, "```") {
		if nl := strings.IndexByte(trimmed, '\n'); nl >= 0 {
			trimmed = trimmed[nl+1:]
		}
		if closeIdx := strings.LastIndex(trimmed, "```"); closeIdx >= 0 {
			trimmed = trimmed[:closeIdx]
		}
		trimmed = strings.TrimSpace(trimmed)
	}
	if strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
		return trimmed, true
	}
	// Scan for the first valid top-level JSON object.
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != '{' {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(trimmed[i:]))
		var obj json.RawMessage
		if err := dec.Decode(&obj); err == nil {
			cand := strings.TrimSpace(string(obj))
			if strings.HasPrefix(cand, "{") && json.Valid([]byte(cand)) {
				return cand, true
			}
		}
	}
	return "", false
}
