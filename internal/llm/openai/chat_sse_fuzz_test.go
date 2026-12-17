package openai

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

// sseRecorder keeps everything a stream produced, in a comparable form.
type sseRecorder struct {
	text      strings.Builder
	thoughts  strings.Builder
	toolCalls []string
}

func (r *sseRecorder) OnDelta(s string)           { r.text.WriteString(s) }
func (r *sseRecorder) OnThoughtSummary(s string)  { r.thoughts.WriteString(s) }
func (r *sseRecorder) OnThoughtSignature(string)  {}
func (r *sseRecorder) OnImage(llm.GeneratedImage) {}
func (r *sseRecorder) OnVideo(llm.GeneratedVideo) {}
func (r *sseRecorder) OnToolCall(tc llm.ToolCall) {
	r.toolCalls = append(r.toolCalls, tc.ID+"|"+tc.Name+"|"+string(tc.Args))
}
func (r *sseRecorder) result() (string, string, []string) {
	calls := slices.Clone(r.toolCalls)
	slices.Sort(calls) // flush order follows map iteration
	return r.text.String(), r.thoughts.String(), calls
}

// fragmentReader returns the body in pieces whose sizes come from cuts, the
// way a slow connection or proxy splits a stream.
type fragmentReader struct {
	body []byte
	cuts []byte
	i    int
}

func (f *fragmentReader) Read(p []byte) (int, error) {
	if len(f.body) == 0 {
		return 0, io.EOF
	}
	n := 1
	if len(f.cuts) > 0 {
		n = 1 + int(f.cuts[f.i%len(f.cuts)])%9
		f.i++
	}
	n = min(n, len(p), len(f.body))
	copy(p, f.body[:n])
	f.body = f.body[n:]
	return n, nil
}

func scanSSE(t *testing.T, r io.Reader) (*sseRecorder, error) {
	t.Helper()
	rec := &sseRecorder{}
	err := scanChatStreamSSE(r, newChatStreamSSEState(rec))
	return rec, err
}

func sseEvent(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return "data: " + string(b) + "\n\n"
}

func toolDelta(id, name, args string) map[string]any {
	fn := map[string]any{"arguments": args}
	if name != "" {
		fn["name"] = name
	}
	call := map[string]any{"function": fn}
	if id != "" {
		call["id"] = id
	}
	return map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{call}}}}}
}

func TestChatStreamSSEAssemblesFragmentedToolArguments(t *testing.T) {
	t.Parallel()
	body := ": keep-alive comment\n\n" +
		sseEvent(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "Looking "}}}}) +
		sseEvent(t, toolDelta("call_1", "search", `{"query":"wea`)) +
		sseEvent(t, toolDelta("", "", `ther in Par`)) +
		"data: {not json}\n\n" +
		sseEvent(t, toolDelta("", "", `is","limit":3}`)) +
		sseEvent(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}}}) +
		"data: [DONE]\n\n" +
		sseEvent(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "after done"}}}})
	for _, cuts := range [][]byte{nil, {0}, {3, 8, 1}, {255}} {
		rec, err := scanSSE(t, &fragmentReader{body: []byte(body), cuts: cuts})
		require.NoError(t, err)
		text, _, calls := rec.result()
		assert.Equal(t, "Looking ", text, "content after [DONE] is ignored")
		require.Len(t, calls, 1)
		assert.Equal(t, `call_1|search|{"query":"weather in Paris","limit":3}`, calls[0])
		assert.True(t, json.Valid([]byte(strings.TrimPrefix(calls[0], "call_1|search|"))))
	}
}

func TestChatStreamSSEHandlesCRLFAndOversizedLines(t *testing.T) {
	t.Parallel()
	crlf := strings.ReplaceAll(sseEvent(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "hi"}}}}), "\n", "\r\n")
	rec, err := scanSSE(t, strings.NewReader(crlf))
	require.NoError(t, err)
	text, _, _ := rec.result()
	assert.Equal(t, "hi", text)

	// A single line beyond the scanner limit is an error, not a silent truncation.
	huge := "data: " + strings.Repeat("x", 1<<20+1) + "\n\n"
	_, err = scanSSE(t, strings.NewReader(huge))
	assert.Error(t, err)
}

// FuzzChatStreamSSEFragmentation checks that how the network splits a stream
// never changes what the model said or which tools it called, and that no
// input panics.
func FuzzChatStreamSSEFragmentation(f *testing.F) {
	seed := func(parts ...string) string { return strings.Join(parts, "") }
	text := func(s string) string {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": s}}}})
		return "data: " + string(b) + "\n\n"
	}
	tool := func(id, name, args string) string {
		b, _ := json.Marshal(toolDelta(id, name, args))
		return "data: " + string(b) + "\n\n"
	}
	finish := `data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n"
	for _, s := range []struct {
		body string
		cuts []byte
	}{
		{seed(text("Hello, "), text("world"), "data: [DONE]\n\n"), []byte{1}},
		{seed(tool("c1", "read_file", `{"path":`), tool("", "", `"a.txt"}`), finish), []byte{0, 4, 7}},
		{seed(text("é漢字🙂"), tool("c2", "browser", `{"action":"chrome_observe"}`), finish), []byte{2}},
		{seed(`data: {"choices":[{"delta":{"reasoning_content":"think"}}]}`+"\n\n", text("answer")), []byte{5, 0}},
		{"data:\n\ndata: [DONE]\n\n", nil},
		{"event: ping\nid: 1\n: comment\n\n" + text("x"), []byte{8}},
		{strings.ReplaceAll(seed(text("crlf"), finish), "\n", "\r\n"), []byte{1, 1, 2}},
		{`data: {"choices":[{"delta":{"tool_calls":[null,{"function":{"name":"x","arguments":"{}"}}]}}]}` + "\n\n" + finish, []byte{3}},
		{`data: {"response":"legacy"}` + "\n" + `data: {"token":"!"}` + "\n", []byte{6}},
		{"data: {\"choices\":[{\"delta\":{\"content\":\"unterminated", []byte{2}},
	} {
		f.Add([]byte(s.body), s.cuts)
	}
	f.Fuzz(func(t *testing.T, body, cuts []byte) {
		if len(body) > 64<<10 {
			return
		}
		whole, wholeErr := scanSSE(t, bytes.NewReader(body))
		split, splitErr := scanSSE(t, &fragmentReader{body: bytes.Clone(body), cuts: cuts})
		require.Equal(t, wholeErr == nil, splitErr == nil)
		wText, wThought, wCalls := whole.result()
		sText, sThought, sCalls := split.result()
		require.Equal(t, wText, sText)
		require.Equal(t, wThought, sThought)
		require.Equal(t, wCalls, sCalls)
	})
}
