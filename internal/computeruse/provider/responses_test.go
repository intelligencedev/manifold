package provider

import (
	"strings"
	"testing"
)

func TestDesktopResponsesFormat(t *testing.T) {
	b, err := encodeResponses(StructuredRequest{Messages: []MultimodalMessage{
		{Role: "user", Parts: []ContentPart{TextPart("task"), PNGImagePart([]byte{1}, "high")}},
		{Role: "assistant", Text: `{"action":"wait"}`},
		{Role: "user", Parts: []ContentPart{TextPart("next")}},
	}, ResponseFormat: &ResponseFormat{Type: "json_schema", JSONSchema: &JSONSchemaFormat{Name: "step", Strict: true, Schema: map[string]any{"type": "object"}}}}, "selected")
	if err != nil {
		t.Fatal(err)
	}
	for _, str := range []string{`"store":false`, `"input_image"`, `"input_text"`, `"output_text"`, `"json_schema"`, `"model":"selected"`} {
		if !strings.Contains(string(b), str) {
			t.Fatalf("missing %s in %s", str, string(b))
		}
	}
	if _, err := encodeResponses(StructuredRequest{Messages: []MultimodalMessage{
		{Role: "assistant", Parts: []ContentPart{PNGImagePart([]byte{1}, "high")}},
	}}, "selected"); err == nil {
		t.Fatal("expected error for assistant image")
	}
	raw := `{"status":"completed","output":[{"type":"reasoning"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"{}"}]}]}`
	res, e := decodeResponses([]byte(raw), true)
	if e != nil || res.Content != "{}" {
		t.Fatal(e)
	}
	for _, s := range []string{strings.Replace(raw, "completed", "incomplete", 1), strings.Replace(raw, "reasoning", "function_call", 1), strings.Replace(raw, "{}", "secret", 1)} {
		if _, err := decodeResponses([]byte(s), true); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("unsafe response")
		}
	}
}
