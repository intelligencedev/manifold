package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestToolResultReadPagingAndSearch(t *testing.T) {
	t.Parallel()
	archive := &resultArchive{entries: map[string]archivedResult{}}
	var b strings.Builder
	for i := range 200 {
		b.WriteString("line ")
		if i == 120 {
			b.WriteString("SPECIAL_TOKEN_HERE")
		} else {
			b.WriteString(strings.Repeat("x", 60))
		}
		b.WriteByte('\n')
	}
	full := b.String()
	require.True(t, archive.put("call_1", archivedResult{Text: full, Preview: "preview"}))

	// Default page size is 8192 runes and returns total_chars / remaining_chars.
	raw, _ := json.Marshal(map[string]any{"call_id": "call_1", "offset": 0})
	outAny, err := archive.Call(context.Background(), raw)
	require.NoError(t, err)
	out := outAny.(map[string]any)
	require.Equal(t, 8192, out["next_offset"])
	require.Equal(t, len([]rune(full)), out["total_chars"])
	require.Equal(t, len([]rune(full))-8192, out["remaining_chars"])
	require.Equal(t, false, out["done"])

	// Configurable max_chars.
	raw, _ = json.Marshal(map[string]any{"call_id": "call_1", "offset": 0, "max_chars": 100})
	outAny, err = archive.Call(context.Background(), raw)
	require.NoError(t, err)
	out = outAny.(map[string]any)
	require.Equal(t, 100, out["next_offset"])
	require.Len(t, []rune(out["text"].(string)), 100)

	// Substring search with context lines.
	raw, _ = json.Marshal(map[string]any{"call_id": "call_1", "search": "special_token_here", "context_lines": 1})
	outAny, err = archive.Call(context.Background(), raw)
	require.NoError(t, err)
	out = outAny.(map[string]any)
	require.Equal(t, 1, out["total_matches"])
	require.Equal(t, false, out["truncated"])
	matches := out["matches"].([]archivedSearchMatch)
	require.Len(t, matches, 1)
	require.Equal(t, 121, matches[0].Line)
	require.Contains(t, matches[0].Text, "SPECIAL_TOKEN_HERE")

	// Regex search.
	raw, _ = json.Marshal(map[string]any{"call_id": "call_1", "search": "SPECIAL_\\w+_HERE", "regex": true})
	outAny, err = archive.Call(context.Background(), raw)
	require.NoError(t, err)
	require.Equal(t, 1, outAny.(map[string]any)["total_matches"])

	// Invalid regex returns error.
	raw, _ = json.Marshal(map[string]any{"call_id": "call_1", "search": "[", "regex": true})
	_, err = archive.Call(context.Background(), raw)
	require.Error(t, err)
}

// Most archived payloads are JSON, which puts the whole result on one line.
func TestToolResultSearchWindowsLongLines(t *testing.T) {
	t.Parallel()
	text := `{"output":"` + strings.Repeat("é", 20000) + "FIRST_HIT" + strings.Repeat("y", 20000) + "second_hit" + `"}`
	archive := &resultArchive{entries: map[string]archivedResult{"json": {Text: text}}}
	call := func(args string) map[string]any {
		t.Helper()
		out, err := archive.Call(t.Context(), json.RawMessage(args))
		require.NoError(t, err)
		return out.(map[string]any)
	}

	out := call(`{"call_id":"json","search":"_hit"}`)
	require.Equal(t, 2, out["total_matches"])
	require.Equal(t, false, out["truncated"])
	require.Equal(t, len([]rune(text)), out["total_chars"])
	matches := out["matches"].([]archivedSearchMatch)
	require.Len(t, matches, 2)
	require.Contains(t, matches[0].Text, "FIRST_HIT")
	require.Contains(t, matches[1].Text, "second_hit")
	require.Less(t, len(matches[0].Text), 2*maxSearchLineBytes)
	require.True(t, utf8.ValidString(matches[0].Text))

	// The reported offset pages straight to the match.
	page := call(fmt.Sprintf(`{"call_id":"json","offset":%d,"max_chars":4}`, matches[0].Offset))
	require.Equal(t, "_HIT", page["text"])
}
