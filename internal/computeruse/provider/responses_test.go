package provider

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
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

func TestDecodeResponsesReadsTheAnswerAfterCommentary(t *testing.T) {
	t.Parallel()
	message := func(phase, kind, text string) string {
		return `{"type":"message","role":"assistant","phase":"` + phase + `","content":[{"type":"` + kind + `","text":"` + text + `"}]}`
	}
	comment := message("commentary", "output_text", "secret remark")
	answer := message("final_answer", "output_text", "{}")
	for name, tc := range map[string]struct{ output, err string }{
		"commentary first": {output: `{"type":"reasoning"},` + comment + "," + comment + "," + answer},
		"answer only":      {output: answer},
		"commentary only":  {output: comment, err: "empty text"},
		"two answers":      {output: answer + "," + answer, err: "more than one answer"},
		"tool call":        {output: comment + `,{"type":"function_call","name":"secret"},` + answer, err: "unexpected output item"},
		"refusal":          {output: message("final_answer", "refusal", "secret"), err: "refused"},
		"no text part":     {output: `{"type":"message","role":"assistant","content":[]}`, err: "not one text part"},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := decodeResponses([]byte(`{"status":"completed","output":[`+tc.output+`]}`), true)
			if tc.err == "" {
				require.NoError(t, err)
				require.Equal(t, "{}", res.Content)
				return
			}
			require.ErrorContains(t, err, tc.err)
			require.NotContains(t, err.Error(), "secret")
		})
	}
}

func TestDecodeResponsesRejectsAnActionInCommentary(t *testing.T) {
	t.Parallel()
	reply := func(remark string) string {
		text, err := json.Marshal(remark)
		require.NoError(t, err)
		return `{"status":"completed","output":[
			{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":` + string(text) + `}]},
			{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"{\"action\": \"done\"}"}]}]}`
	}
	for name, tc := range map[string]struct {
		remark   string
		rejected bool
	}{
		"plain words":       {remark: "I will press 2 {first}, then +"},
		"copy of answer":    {remark: `{"action":"done"}`},
		"empty object":      {remark: `{}`},
		"action":            {remark: `{"action":"click","text":"secret"}`, rejected: true},
		"action after copy": {remark: `{"action":"done"} {"action":"click"}`, rejected: true},
		"action in words":   {remark: "First { this:\n" + `{"action":"click"}`, rejected: true},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := decodeResponses([]byte(reply(tc.remark)), true)
			if !tc.rejected {
				require.NoError(t, err)
				require.JSONEq(t, `{"action":"done"}`, res.Content)
				return
			}
			require.ErrorContains(t, err, "commentary")
			require.NotContains(t, err.Error(), "secret")
			require.True(t, Retryable(err), "asking again can give a usable reply")
		})
	}
}
