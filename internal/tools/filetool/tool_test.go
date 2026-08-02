package filetool

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/sandbox"
)

func TestReadToolSingleFile(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))

	want := "alpha\nbeta\n"
	require.NoError(t, os.WriteFile(filepath.Join(base, "note.txt"), []byte(want), 0o644))

	tool := NewReadTool([]string{tmp}, 0)
	ctx := sandbox.WithBaseDir(context.Background(), base)

	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"note.txt"}`))
	require.NoError(t, err)

	resp := respAny.(readResult)
	require.True(t, resp.OK)
	require.Equal(t, "./note.txt", resp.Path)
	require.Equal(t, want, resp.Content)
	require.Equal(t, "utf-8", resp.Encoding)
	require.False(t, resp.Truncated)
	require.Equal(t, 2, resp.LineCount)
	require.Len(t, resp.SHA256, 64)
}

func TestReadToolMultipleFiles(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "a.txt"), []byte("one"), 0o644))

	tool := NewReadTool([]string{tmp}, 0)
	ctx := sandbox.WithBaseDir(context.Background(), base)

	respAny, err := tool.Call(ctx, json.RawMessage(`{"paths":["a.txt","missing.txt"]}`))
	require.NoError(t, err)

	resp := respAny.(readResult)
	require.True(t, resp.OK)
	require.Len(t, resp.Files, 2)
}

func TestReadToolPagesLargeFile(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "large.txt"), []byte("abcdefghij"), 0o644))

	tool := NewReadTool([]string{tmp}, 0)
	ctx := sandbox.WithBaseDir(context.Background(), base)

	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"large.txt","offset_bytes":4,"max_bytes":3}`))
	require.NoError(t, err)

	resp := respAny.(readResult)
	require.True(t, resp.OK)
	require.Equal(t, "efg", resp.Content)
	require.EqualValues(t, 4, resp.Offset)
	require.EqualValues(t, 7, resp.NextOffset)
	require.True(t, resp.Truncated)
}

func TestWriteToolCreatesFile(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))

	tool := NewWriteTool([]string{tmp}, 0)
	ctx := sandbox.WithBaseDir(context.Background(), base)

	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"dir/out.txt","content":"hello"}`))
	require.NoError(t, err)

	resp := respAny.(writeResult)
	require.True(t, resp.OK)
	require.True(t, resp.Created)
	data, err := os.ReadFile(filepath.Join(base, "dir", "out.txt"))
	require.NoError(t, err)
	require.Equal(t, "hello", string(data))
}

func TestPatchToolReplacesLine(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "doc.txt"), []byte("one\ntwo\nthree\n"), 0o644))

	tool := NewPatchTool([]string{tmp}, 0)
	ctx := sandbox.WithBaseDir(context.Background(), base)

	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"doc.txt","start_line":2,"end_line":2,"content":"TWO"}`))
	require.NoError(t, err)

	resp := respAny.(patchResult)
	require.True(t, resp.OK)
	data, err := os.ReadFile(filepath.Join(base, "doc.txt"))
	require.NoError(t, err)
	require.Equal(t, "one\nTWO\nthree\n", string(data))
}

func TestPatchToolHandlesFileLargerThanLegacyLimit(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	content := "first\n" + strings.Repeat("unchanged line\n", 80_000) + "last\n"
	path := filepath.Join(base, "large.txt")
	require.Greater(t, len(content), 1*1024*1024)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	tool := NewPatchTool([]string{tmp}, 0)
	ctx := sandbox.WithBaseDir(context.Background(), base)
	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"large.txt","start_line":1,"end_line":1,"content":"FIRST"}`))
	require.NoError(t, err)

	resp := respAny.(patchResult)
	require.True(t, resp.OK)
	require.Equal(t, 80_002, resp.LineCount)
	updated, err := os.ReadFile(path)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(updated), "FIRST\nunchanged line\n"))
	require.True(t, strings.HasSuffix(string(updated), "last\n"))
}

func TestEditToolReplacesUniqueContentUsingReadHash(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	path := filepath.Join(base, "settings.ts")
	require.NoError(t, os.WriteFile(path, []byte("const top = true;\nconst enabled = false;\nconst bottom = true;\n"), 0o644))

	ctx := sandbox.WithBaseDir(context.Background(), base)
	read := NewReadTool([]string{tmp}, 0)
	readAny, err := read.Call(ctx, json.RawMessage(`{"path":"settings.ts"}`))
	require.NoError(t, err)
	readResult := readAny.(readResult)
	require.True(t, readResult.OK)

	tool := NewEditTool([]string{tmp}, 0)
	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"settings.ts","old_content":"const enabled = false;","new_content":"const enabled = true;","expected_sha256":"`+readResult.SHA256+`"}`))
	require.NoError(t, err)

	resp := respAny.(editResult)
	require.True(t, resp.OK)
	require.Equal(t, 1, resp.Replacements)
	require.NotEqual(t, readResult.SHA256, resp.SHA256)
	updated, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "const top = true;\nconst enabled = true;\nconst bottom = true;\n", string(updated))
}

func TestEditToolRejectsAmbiguousAndStaleContent(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	path := filepath.Join(base, "repeated.txt")
	const original = "first\nrepeat\nsecond\nrepeat\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0o644))

	tool := NewEditTool([]string{tmp}, 0)
	ctx := sandbox.WithBaseDir(context.Background(), base)
	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"repeated.txt","old_content":"repeat","new_content":"changed"}`))
	require.NoError(t, err)
	resp := respAny.(editResult)
	require.False(t, resp.OK)
	require.Contains(t, resp.Error, "matched 2 locations")

	respAny, err = tool.Call(ctx, json.RawMessage(`{"path":"repeated.txt","old_content":"repeat","new_content":"changed","replace_all":true,"expected_sha256":"0000000000000000000000000000000000000000000000000000000000000000"}`))
	require.NoError(t, err)
	resp = respAny.(editResult)
	require.False(t, resp.OK)
	require.Contains(t, resp.Error, "file changed since it was read")
	unchanged, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, string(unchanged))
}

func TestEditToolPreservesCRLFAndCanReplaceAll(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	path := filepath.Join(base, "windows.txt")
	require.NoError(t, os.WriteFile(path, []byte("old\r\nkeep\r\nold\r\n"), 0o644))

	tool := NewEditTool([]string{tmp}, 0)
	ctx := sandbox.WithBaseDir(context.Background(), base)
	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"windows.txt","old_content":"old\n","new_content":"new\n","replace_all":true}`))
	require.NoError(t, err)
	resp := respAny.(editResult)
	require.True(t, resp.OK)
	require.Equal(t, 2, resp.Replacements)
	updated, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "new\r\nkeep\r\nnew\r\n", string(updated))
}

func TestWriteToolRejectsStaleExpectedHash(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	path := filepath.Join(base, "out.txt")
	require.NoError(t, os.WriteFile(path, []byte("before\n"), 0o644))

	ctx := sandbox.WithBaseDir(context.Background(), base)
	read := NewReadTool([]string{tmp}, 0)
	readAny, err := read.Call(ctx, json.RawMessage(`{"path":"out.txt"}`))
	require.NoError(t, err)
	sha256 := readAny.(readResult).SHA256
	require.NoError(t, os.WriteFile(path, []byte("changed elsewhere\n"), 0o644))

	write := NewWriteTool([]string{tmp}, 0)
	respAny, err := write.Call(ctx, json.RawMessage(`{"path":"out.txt","content":"replacement\n","expected_sha256":"`+sha256+`"}`))
	require.NoError(t, err)
	resp := respAny.(writeResult)
	require.False(t, resp.OK)
	require.Contains(t, resp.Error, "file changed since it was read")
	updated, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "changed elsewhere\n", string(updated))
}

func TestPatchToolRejectsStaleExpectedHash(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	path := filepath.Join(base, "out.txt")
	require.NoError(t, os.WriteFile(path, []byte("one\ntwo\n"), 0o644))

	ctx := sandbox.WithBaseDir(context.Background(), base)
	read := NewReadTool([]string{tmp}, 0)
	readAny, err := read.Call(ctx, json.RawMessage(`{"path":"out.txt"}`))
	require.NoError(t, err)
	sha256 := readAny.(readResult).SHA256
	require.NoError(t, os.WriteFile(path, []byte("one\nchanged elsewhere\n"), 0o644))

	patch := NewPatchTool([]string{tmp}, 0)
	respAny, err := patch.Call(ctx, json.RawMessage(`{"path":"out.txt","start_line":2,"end_line":2,"content":"replacement","expected_sha256":"`+sha256+`"}`))
	require.NoError(t, err)
	resp := respAny.(patchResult)
	require.False(t, resp.OK)
	require.Contains(t, resp.Error, "file changed since it was read")
	updated, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "one\nchanged elsewhere\n", string(updated))
}

func TestReadToolRequiresBaseDir(t *testing.T) {
	t.Parallel()

	tool := NewReadTool([]string{t.TempDir()}, 0)
	respAny, err := tool.Call(context.Background(), json.RawMessage(`{"path":"file.txt"}`))
	require.NoError(t, err)

	resp := respAny.(readResult)
	require.False(t, resp.OK)
	require.Contains(t, resp.Error, "base directory")
}

func TestDeleteToolDeletesFile(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "old.txt"), []byte("bye"), 0o644))

	tool := NewDeleteTool([]string{tmp})
	ctx := sandbox.WithBaseDir(context.Background(), base)

	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"old.txt"}`))
	require.NoError(t, err)

	resp := respAny.(deleteResult)
	require.True(t, resp.OK)
	require.Equal(t, "./old.txt", resp.Path)
	require.True(t, resp.Deleted)
	require.False(t, resp.WasDir)

	_, err = os.Stat(filepath.Join(base, "old.txt"))
	require.True(t, errors.Is(err, os.ErrNotExist))
}

func TestDeleteToolRequiresRecursiveForDirectory(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(filepath.Join(base, "dir"), 0o755))

	tool := NewDeleteTool([]string{tmp})
	ctx := sandbox.WithBaseDir(context.Background(), base)

	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"dir"}`))
	require.NoError(t, err)

	resp := respAny.(deleteResult)
	require.False(t, resp.OK)
	require.Contains(t, resp.Error, "recursive")
}

func TestDeleteToolDeletesDirectoryRecursive(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(filepath.Join(base, "dir", "nest"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "dir", "nest", "file.txt"), []byte("data"), 0o644))

	tool := NewDeleteTool([]string{tmp})
	ctx := sandbox.WithBaseDir(context.Background(), base)

	respAny, err := tool.Call(ctx, json.RawMessage(`{"path":"dir","recursive":true}`))
	require.NoError(t, err)

	resp := respAny.(deleteResult)
	require.True(t, resp.OK)
	require.True(t, resp.WasDir)
	require.True(t, resp.Deleted)

	_, err = os.Stat(filepath.Join(base, "dir"))
	require.True(t, errors.Is(err, os.ErrNotExist))
}
