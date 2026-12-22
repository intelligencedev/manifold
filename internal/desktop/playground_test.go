package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlaygroundExport(t *testing.T) {
	t.Parallel()
	p := NewPlaygroundExports(nil)
	dir := t.TempDir()
	for _, tc := range []struct{ name, data string }{
		{"rows.json", `[{"id":"one"}]`},
		{"trial-1-results.json", `{"rows":[]}`},
		{"trial-1-results.csv", "rowId,variantId,inputs,expected,renderedPrompt,output,scores,reason,error\n"},
	} {
		path := filepath.Join(dir, tc.name)
		p.choose = func(name string) (string, error) { require.Equal(t, tc.name, name); return path, nil }
		ok, err := p.Save(t.Context(), tc.name, tc.data)
		require.NoError(t, err)
		require.True(t, ok)
		ok, err = p.Save(t.Context(), tc.name, tc.data+" ")
		require.ErrorIs(t, err, errExport)
		require.False(t, ok)
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, tc.data, string(content))
		if runtime.GOOS != "windows" {
			st, err := os.Stat(path)
			require.NoError(t, err)
			require.Zero(t, st.Mode().Perm()&0077)
		}
	}
}

func TestPlaygroundExportCancellation(t *testing.T) {
	t.Parallel()
	p := NewPlaygroundExports(nil)
	for _, bad := range []string{"../rows.json", "hello.exe", "C:\\save.json", "file.csv"} {
		_, err := p.Save(t.Context(), bad, "[]")
		require.Error(t, err)
	}
	_, err := p.Save(t.Context(), "file.json", "bad")
	require.Error(t, err)
	p.choose = func(string) (string, error) { return "", nil }
	ok, err := p.Save(t.Context(), "file.json", "[]")
	require.NoError(t, err)
	require.False(t, ok)
	p.choose = func(string) (string, error) { return "", errors.New("private path") }
	_, err = p.Save(t.Context(), "file.json", "[]")
	require.ErrorIs(t, err, errExport)
	p.choose = func(string) (string, error) { return filepath.Join(t.TempDir(), "bad.sh"), nil }
	_, err = p.Save(t.Context(), "file.json", "[]")
	require.ErrorIs(t, err, errExport)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	path := filepath.Join(t.TempDir(), "rows.json")
	p.choose = func(string) (string, error) { cancel(); return path, nil }
	_, err = p.Save(ctx, "file.json", "[]")
	require.ErrorIs(t, err, context.Canceled)
	require.NoFileExists(t, path)
}
