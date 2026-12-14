package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMCPProgramChoice(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "private notes")
	require.NoError(t, os.WriteFile(file, []byte("not a program"), 0600))
	program, err := os.Executable()
	require.NoError(t, err)
	picker := NewMCPPrograms(nil)
	for _, paths := range [][]string{nil, {program}, {file}, {dir}, {"relative"}, {program, program}} {
		picker.choose = func() ([]string, error) { return paths, nil }
		got, err := picker.Choose(t.Context())
		switch {
		case len(paths) == 0:
			require.NoError(t, err)
			require.Empty(t, got)
		case len(paths) == 1 && paths[0] == program:
			require.NoError(t, err)
			require.Equal(t, program, got)
		default:
			require.Error(t, err)
			require.Empty(t, got)
			require.NotContains(t, err.Error(), dir)
		}
	}
	picker.choose = func() ([]string, error) { return nil, errors.New(file) }
	_, err = picker.Choose(t.Context())
	require.Error(t, err)
	require.NotContains(t, err.Error(), file)
	ctx, cancel := context.WithCancel(t.Context())
	picker.choose = func() ([]string, error) { cancel(); return []string{program}, nil }
	for range 2 {
		got, err := picker.Choose(ctx)
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, got)
	}
}
