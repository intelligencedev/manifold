package artifacts

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArtifactLifetime(t *testing.T) {
	root := t.TempDir()
	store := NewFilesystemStore(root)
	art := Artifact{Name: "patches/iteration-001.patch", Bytes: []byte("first")}
	path, err := store.Save(t.Context(), "run", art)
	require.NoError(t, err)
	art.Bytes = []byte("second")
	_, err = store.Save(t.Context(), "run", art)
	require.ErrorIs(t, err, os.ErrExist)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "first", string(data))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = store.Save(ctx, "cancelled", art)
	require.ErrorIs(t, err, context.Canceled)
	_, err = store.Save(t.Context(), "run", Artifact{Name: "../other"})
	require.Error(t, err)
	_, err = store.Save(t.Context(), "a/b", art)
	require.Error(t, err)
}
