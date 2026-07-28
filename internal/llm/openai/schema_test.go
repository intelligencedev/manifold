package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"manifold/internal/llm"
)

func TestAdaptSchemas(t *testing.T) {
	schemas := []llm.ToolSchema{
		{
			Name:        "do_thing",
			Description: "does a thing",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"foo": map[string]any{"type": "string"},
				},
			},
		},
	}
	out := AdaptSchemas(schemas)
	if len(out) != 1 {
		t.Fatalf("expected 1 schema, got %d", len(out))
	}
	// Marshal to JSON and ensure name/description appear
	b, err := json.Marshal(out[0])
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, "do_thing") {
		t.Fatalf("expected name in json: %s", s)
	}
	if !strings.Contains(s, "does a thing") {
		t.Fatalf("expected description in json: %s", s)
	}
}

func TestAdaptSchemasSkipsNativeWebSearch(t *testing.T) {
	out := AdaptSchemas([]llm.ToolSchema{nativeWebSearchSchema()})
	if len(out) != 0 {
		t.Fatalf("expected native web_search to be omitted from chat completion tools, got %d entries", len(out))
	}
}

func TestHasNativeWebSearchSchema(t *testing.T) {
	if !hasNativeWebSearchSchema([]llm.ToolSchema{nativeWebSearchSchema()}) {
		t.Fatal("expected native web_search schema to be detected")
	}
	if hasNativeWebSearchSchema([]llm.ToolSchema{{Name: "other_tool"}}) {
		t.Fatal("expected non-web-search schema to be ignored")
	}
}

func TestAdaptResponsesToolsUsesNativeWebSearch(t *testing.T) {
	out := adaptResponsesTools(appendNativeWebSearchSchema(nil))
	if len(out) != 1 {
		t.Fatalf("expected 1 responses tool, got %d", len(out))
	}
	typeName := out[0].GetType()
	if typeName == nil || *typeName != "web_search" {
		t.Fatalf("expected native responses web_search tool, got %v", typeName)
	}
}

func TestAdaptCodexAccountResponsesToolsKeepsWebSearchAsFunction(t *testing.T) {
	out := adaptCodexAccountResponsesTools([]llm.ToolSchema{nativeWebSearchSchema()})
	if len(out) != 1 {
		t.Fatalf("expected 1 responses tool, got %d", len(out))
	}
	raw, err := json.Marshal(out[0])
	if err != nil {
		t.Fatalf("marshal Codex account web_search tool: %v", err)
	}
	if !strings.Contains(string(raw), `"type":"function"`) || !strings.Contains(string(raw), `"name":"web_search"`) {
		t.Fatalf("expected web_search function name, got %s", raw)
	}
}

func TestAppendNativeWebSearchSchema(t *testing.T) {
	base := []llm.ToolSchema{{Name: "run_cli"}}
	got := appendNativeWebSearchSchema(base)
	if len(got) != 2 || got[1].Name != "web_search" {
		t.Fatalf("expected web_search appended once, got %#v", got)
	}
	got = appendNativeWebSearchSchema(got)
	if len(got) != 2 {
		t.Fatalf("expected append to be idempotent, got %#v", got)
	}
}

func TestAdaptMessages(t *testing.T) {
	msgs := []llm.Message{
		{Role: "system", Content: ""},
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "", ToolCalls: nil},
		{Role: "assistant", Content: "", ToolCalls: []llm.ToolCall{{ID: "1", Name: "x", Args: []byte("{}")}}},
		{Role: "tool", Content: "", ToolID: "tool-1"},
	}
	out := AdaptMessages("gpt-4o", msgs)
	if len(out) != len(msgs) {
		t.Fatalf("expected %d messages, got %d", len(msgs), len(out))
	}
	// Marshal each to JSON and check for expected content types
	js0, _ := json.Marshal(out[0])
	if !strings.Contains(string(js0), "You are a helpful assistant.") {
		t.Fatalf("expected default system content in %s", string(js0))
	}
	js1, _ := json.Marshal(out[1])
	if !strings.Contains(string(js1), "hello") {
		t.Fatalf("expected user content in %s", string(js1))
	}
	js2, _ := json.Marshal(out[2])
	// assistant without toolcalls should have content (space)
	if !strings.Contains(string(js2), " ") {
		t.Fatalf("expected assistant content placeholder in %s", string(js2))
	}
	js3, _ := json.Marshal(out[3])
	if !strings.Contains(string(js3), "x") {
		t.Fatalf("expected toolcall name in %s", string(js3))
	}
	js4, _ := json.Marshal(out[4])
	if !strings.Contains(string(js4), "tool-1") {
		t.Fatalf("expected tool id in %s", string(js4))
	}
}

func TestIsGemini3ModelVariants(t *testing.T) {
	cases := map[string]bool{
		"gemini-3-pro-preview":        true,
		"google/gemini-3-pro-preview": true,
		"GOOGLE/GEMINI-3-PRO-PREVIEW": true,
		"google/gemini-2.5-flash":     false,
		"gpt-4o":                      false,
		"some/other-model":            false,
	}
	for m, exp := range cases {
		if got := isGemini3Model(m); got != exp {
			t.Fatalf("model %s expected %v got %v", m, exp, got)
		}
	}
}

// Thought signature inclusion is handled by raw Gemini request path, not SDK adaptation.
