package secrets

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"manifold/internal/profile"

	"github.com/stretchr/testify/require"
)

func useDesktopProfile(t *testing.T, root string) {
	t.Helper()
	lock, err := profile.Claim(t.Context(), filepath.Join(root, "run"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, lock.Release()) })
	require.NoError(t, lock.ActivateDesktop())
}

func TestDesktopStorageCodecIgnoresEnvironmentAndReusesKey(t *testing.T) {
	root := t.TempDir()
	ambient := base64.StdEncoding.EncodeToString(make([]byte, 32))
	t.Setenv(EnvKeyName, ambient)
	before, err := NewStorageCodec()
	require.NoError(t, err)
	useDesktopProfile(t, root)
	_, err = NewStorageCodec()
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = EnsurePersistentKey(filepath.Join(root, "wrong"))
	require.Error(t, err)
	path := filepath.Join(root, "secret.key")
	created, err := EnsurePersistentKey(path)
	require.NoError(t, err)
	require.True(t, created)
	stat, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		require.Zero(t, stat.Mode().Perm()&0077)
	}
	codec, err := NewStorageCodec()
	require.NoError(t, err)
	sealed, err := codec.SealString("fixture", "project")
	require.NoError(t, err)
	_, err = before.OpenString(sealed, "project")
	require.Error(t, err)
	created, err = EnsurePersistentKey(path)
	require.NoError(t, err)
	require.False(t, created)
	recovered, err := ProfileCodec()
	require.NoError(t, err)
	text, err := recovered.OpenString(sealed, "project")
	require.NoError(t, err)
	require.Equal(t, "fixture", text)
	require.Equal(t, ambient, os.Getenv(EnvKeyName))
}

func TestDesktopMissingOrCorruptKeysNeverReplaced(t *testing.T) {
	for _, name := range []string{"credentials.json", "manifold.db", "settings.json", "secret.key"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			useDesktopProfile(t, root)
			original := filepath.Join(root, name)
			require.NoError(t, os.WriteFile(original, []byte("unreadable"), 0600))
			key := filepath.Join(root, "secret.key")
			created, err := EnsurePersistentKey(key)
			require.Error(t, err)
			require.False(t, created)
			b, err := os.ReadFile(original)
			require.NoError(t, err)
			require.Equal(t, "unreadable", string(b))
			if name != "secret.key" {
				require.NoFileExists(t, key)
			}
		})
	}
}

func TestDesktopKeyMustBeRegularAndSmall(t *testing.T) {
	for _, kind := range []string{"directory", "oversized", "empty", "link"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			useDesktopProfile(t, root)
			path := filepath.Join(root, "secret.key")
			switch kind {
			case "directory":
				require.NoError(t, os.Mkdir(path, 0700))
			case "oversized":
				require.NoError(t, os.WriteFile(path, make([]byte, 1025), 0600))
			case "empty":
				require.NoError(t, os.WriteFile(path, nil, 0600))
			case "link":
				if err := os.Symlink(filepath.Join(root, "missing"), path); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			_, err := NewStorageCodec()
			require.Error(t, err)
			created, err := EnsurePersistentKey(path)
			require.Error(t, err)
			require.False(t, created)
		})
	}
}
