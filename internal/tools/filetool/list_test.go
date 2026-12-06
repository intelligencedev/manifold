package filetool

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/sandbox"
)

func TestListToolListsAuthorizedMountedProject(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	for _, name := range []string{"docs/readme.md", ".draft.md", ".config/settings.md", ".git/hooks/hook.md", "main.go"} {
		file := filepath.Join(project, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(t, os.WriteFile(file, []byte("test"), 0o644))
	}
	tool := NewListTool([]string{t.TempDir()})
	require.Equal(t, "file_list", tool.Name())
	require.Equal(t, tool.Name(), tool.JSONSchema()["name"])

	ctx := sandbox.WithAuthorizedRoot(t.Context(), project)
	for _, tc := range []struct {
		name string
		args string
		want []listEntry
	}{
		{"default", `{}`, []listEntry{{Path: "docs", Dir: true}, {Path: "main.go", Bytes: 4}}},
		{"name glob", `{"recursive":true,"pattern":"*.md","include_hidden":true}`, []listEntry{
			{Path: ".config/settings.md", Bytes: 4}, {Path: ".draft.md", Bytes: 4}, {Path: "docs/readme.md", Bytes: 4},
		}},
		{"path glob", `{"path":"docs","pattern":"docs/*.md"}`, []listEntry{{Path: "docs/readme.md", Bytes: 4}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := tool.Call(ctx, json.RawMessage(tc.args))
			require.NoError(t, err)
			result := raw.(listResult)
			require.True(t, result.OK, result.Error)
			require.Equal(t, tc.want, result.Entries)
		})
	}
	for _, args := range []string{`{"path":".."}`, `{"path":"main.go"}`, `{"pattern":"["}`} {
		raw, err := tool.Call(ctx, json.RawMessage(args))
		require.NoError(t, err)
		require.False(t, raw.(listResult).OK, args)
	}
	raw, err := tool.Call(sandbox.WithBaseDir(t.Context(), project), json.RawMessage(`{}`))
	require.NoError(t, err)
	require.False(t, raw.(listResult).OK)
}

func TestListToolRejectsSymlinkEscape(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "private.txt"), nil, 0o644))
	if err := os.Symlink(outside, filepath.Join(project, "linked")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	tool := NewListTool([]string{project})
	ctx := sandbox.WithBaseDir(t.Context(), project)
	raw, err := tool.Call(ctx, json.RawMessage(`{"recursive":true}`))
	require.NoError(t, err)
	result := raw.(listResult)
	require.True(t, result.OK, result.Error)
	require.Empty(t, result.Entries)

	raw, err = tool.Call(ctx, json.RawMessage(`{"path":"linked"}`))
	require.NoError(t, err)
	require.False(t, raw.(listResult).OK)
}

func TestListToolCapsResults(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	for i := range maxListEntries + 1 {
		require.NoError(t, os.WriteFile(filepath.Join(project, fmt.Sprintf("%04d.txt", i)), nil, 0o644))
	}
	tool := NewListTool([]string{project})
	raw, err := tool.Call(sandbox.WithBaseDir(t.Context(), project), json.RawMessage(`{}`))
	require.NoError(t, err)
	result := raw.(listResult)
	require.True(t, result.OK, result.Error)
	require.Len(t, result.Entries, maxListEntries)
	require.True(t, result.Truncated)
}
