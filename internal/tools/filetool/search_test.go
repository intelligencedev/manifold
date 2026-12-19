package filetool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"manifold/internal/sandbox"

	"github.com/stretchr/testify/require"
)

func TestSearchToolLiteralRegexGlobContextAndSkips(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".git"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "node_modules"), 0o755))

	require.NoError(t, os.WriteFile(filepath.Join(dir, "alpha.go"), []byte("package alpha\n\n// Needle here\nfunc Run() {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sub", "beta.md"), []byte("intro\nneedle lowercase\noutro\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("needle in git\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "node_modules", "pkg.js"), []byte("needle in nm\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "binary.dat"), []byte("needle\x00binary"), 0o600))

	tool := NewSearchTool([]string{dir})
	ctx := sandbox.WithBaseDir(context.Background(), dir)

	call := func(args map[string]any) searchResult {
		t.Helper()
		raw, err := json.Marshal(args)
		require.NoError(t, err)
		out, err := tool.Call(ctx, raw)
		require.NoError(t, err)
		return out.(searchResult)
	}

	// Case-insensitive literal across directory skips .git, node_modules, binary.
	res := call(map[string]any{"query": "needle"})
	require.True(t, res.OK)
	require.Equal(t, 2, res.MatchCount)
	require.Equal(t, 2, res.FilesSearched)
	require.False(t, res.Truncated)

	// Case-sensitive literal.
	res = call(map[string]any{"query": "Needle", "case_sensitive": true})
	require.True(t, res.OK)
	require.Equal(t, 1, res.MatchCount)
	require.Equal(t, "alpha.go", res.Matches[0].Path)
	require.Equal(t, 3, res.Matches[0].Line)

	// Regex + glob + context lines.
	res = call(map[string]any{"query": "func\\s+R\\w+", "regex": true, "glob": "*.go", "context_lines": 1})
	require.True(t, res.OK)
	require.Equal(t, 1, res.MatchCount)
	require.Equal(t, []string{"// Needle here"}, res.Matches[0].Before)

	// Single file + max_results truncation.
	res = call(map[string]any{"query": "e", "path": "alpha.go", "max_results": 1})
	require.True(t, res.OK)
	require.Equal(t, 1, res.MatchCount)
	require.True(t, res.Truncated)

	// Invalid regex returns ok:false.
	res = call(map[string]any{"query": "[", "regex": true})
	require.False(t, res.OK)
	require.Contains(t, res.Error, "invalid regex")
}

func TestReadToolLineRanges(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "lines.txt")
	require.NoError(t, os.WriteFile(path, []byte("one\ntwo\nthree\nfour\nfive\n"), 0o600))

	tool := NewReadTool([]string{dir}, 1024)
	ctx := sandbox.WithBaseDir(context.Background(), dir)

	call := func(args map[string]any) readResult {
		t.Helper()
		raw, err := json.Marshal(args)
		require.NoError(t, err)
		out, err := tool.Call(ctx, raw)
		require.NoError(t, err)
		return out.(readResult)
	}

	res := call(map[string]any{"path": "lines.txt", "start_line": 2, "end_line": 4})
	require.True(t, res.OK)
	require.Equal(t, "two\nthree\nfour\n", res.Content)
	require.Equal(t, 2, res.StartLine)
	require.Equal(t, 4, res.EndLine)
	require.Equal(t, 5, res.LineCount)
	require.NotEmpty(t, res.SHA256)
	require.False(t, res.Truncated)

	res = call(map[string]any{"path": "lines.txt", "start_line": 4})
	require.True(t, res.OK)
	require.Equal(t, "four\nfive\n", res.Content)
	require.Equal(t, 4, res.StartLine)
	require.Equal(t, 5, res.EndLine)

	// Validation errors.
	require.False(t, call(map[string]any{"path": "lines.txt", "start_line": 4, "end_line": 2}).OK)
	require.False(t, call(map[string]any{"path": "lines.txt", "start_line": 2, "offset_bytes": 1}).OK)
}

func TestSearchToolLongLinesAndUnreadableDirectories(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	long := strings.Repeat("é", 3000) + "NEEDLE" + strings.Repeat("y", 3000)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "long.txt"), []byte("top\n"+long+"\nnext\nNEEDLE\nend\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "huge.txt"), make([]byte, maxSearchFileBytes+1), 0o600))
	locked := filepath.Join(dir, "a_locked")
	require.NoError(t, os.Mkdir(locked, 0o000))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	tool := NewSearchTool([]string{dir})
	ctx := sandbox.WithBaseDir(context.Background(), dir)
	for _, context := range []int{0, 1} {
		out, err := tool.Call(ctx, json.RawMessage(fmt.Sprintf(`{"query":"needle","context_lines":%d}`, context)))
		require.NoError(t, err)
		res := out.(searchResult)
		require.True(t, res.OK, res.Error)
		require.Len(t, res.Matches, 2, "context_lines=%d", context)
		require.Contains(t, res.Matches[0].Text, "NEEDLE")
		require.True(t, utf8.ValidString(res.Matches[0].Text))
		require.Equal(t, 6001, res.Matches[0].Column)
		if os.Geteuid() != 0 {
			require.Equal(t, 2, res.FilesSkipped, "the locked directory and the oversized file")
		}
		if context == 1 {
			require.Equal(t, []string{"top"}, res.Matches[0].Before)
			require.Equal(t, []string{"next"}, res.Matches[0].After)
			require.Equal(t, []string{"end"}, res.Matches[1].After)
		}
	}

	out, err := tool.Call(ctx, json.RawMessage(`{"query":"needle","path":"huge.txt"}`))
	require.NoError(t, err)
	require.Contains(t, out.(searchResult).Error, "2 MiB")
}

func TestReadToolTruncatedLineRangeContinuesByOffset(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\nabcdefghij\nlast\n"), 0o600))
	tool := NewReadTool([]string{dir}, 1024)
	ctx := sandbox.WithBaseDir(context.Background(), dir)
	out, err := tool.Call(ctx, json.RawMessage(`{"path":"a.txt","start_line":2,"max_bytes":4}`))
	require.NoError(t, err)
	res := out.(readResult)
	require.Equal(t, "abcd", res.Content)
	require.True(t, res.Truncated)
	require.Equal(t, int64(4), res.Offset)
	require.Equal(t, int64(8), res.NextOffset)

	out, err = tool.Call(ctx, json.RawMessage(fmt.Sprintf(`{"path":"a.txt","offset_bytes":%d}`, res.NextOffset)))
	require.NoError(t, err)
	require.Equal(t, "efghij\nlast\n", out.(readResult).Content)
}
