package openai

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	rs "github.com/openai/openai-go/v3/responses"
	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/llm/lexminify"
	"manifold/internal/sandbox"
	"manifold/internal/tools/filetool"
)

func TestFileReadPayloadSurvivesProviderPipeline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		content string
		args    string
	}{
		{"full", strings.Repeat("important file information ", 5000), `{"path":"a.txt"}`},
		{"paged", strings.Repeat("important file information ", 8000), `{"path":"a.txt","offset_bytes":10,"max_bytes":100000}`},
		{"multiple", strings.Repeat("important file information ", 4000), `{"paths":["a.txt","b.txt","missing.txt"]}`},
		{"unicode", strings.Repeat("日本語 🌍\n", 10000) + "{", `{"path":"a.txt"}`},
		{"binary", strings.Repeat("\x00\xff", 50000), `{"path":"a.txt"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"a.txt", "b.txt"} {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(tc.content), 0600))
			}
			result, err := filetool.NewReadTool([]string{dir}, 2_000_000).Call(sandbox.WithBaseDir(t.Context(), dir), json.RawMessage(tc.args))
			require.NoError(t, err)
			payload, err := json.Marshal(result)
			require.NoError(t, err)
			require.Greater(t, len(payload), maxResponsesToolOutputChars)
			messages := []llm.Message{
				{Role: "user", Content: "Read the files exactly."},
				{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "read", Name: "file_read", Args: json.RawMessage(tc.args)}}},
				{Role: "tool", ToolID: "read", Content: string(payload)},
			}
			managed := budget.Fit(messages, 256_000, 25_000, 16_768)
			managed = lexminify.MinifyMessages(managed, lexminify.Options{Level: lexminify.L5Aggressive}).Messages
			require.Equal(t, string(payload), managed[2].Content)

			// A tiny custom cap also simulates reduced limits on overflow retry.
			for _, limit := range []int{maxResponsesToolOutputChars, 1024} {
				input, _ := adaptResponsesInputWithLimit(managed, limit)
				requireFileReadOutput(t, input, string(payload))
				input, _ = adaptResponsesInputWithImagesAndLimit(managed, []ImageAttachment{{MimeType: "image/png", Base64Data: "AA=="}}, limit)
				requireFileReadOutput(t, input, string(payload))
				compaction, _ := buildCompactionInputWithLimit(managed, nil, limit)
				requireFileReadOutput(t, compaction, string(payload))
				tokenizer := &ResponsesTokenizer{toolOutputMaxChars: limit}
				requireFileReadOutput(t, tokenizer.countParams(managed).Input.OfResponseInputItemArray, string(payload))
			}
		})
	}
}

func requireFileReadOutput(t *testing.T, input []rs.ResponseInputItemUnionParam, want string) {
	t.Helper()
	raw, err := json.Marshal(input)
	require.NoError(t, err)
	var items []struct {
		Type   string `json:"type"`
		CallID string `json:"call_id"`
		Output string `json:"output"`
	}
	require.NoError(t, json.Unmarshal(raw, &items))
	count := 0
	for _, item := range items {
		if item.Type == "function_call_output" && item.CallID == "read" {
			count++
			require.Equal(t, want, item.Output, "file content, offsets, digest and encoding must survive unchanged")
			require.True(t, json.Valid([]byte(item.Output)))
		}
	}
	require.Equal(t, 1, count)
}
