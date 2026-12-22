package chromebundle

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// Released versions are immutable. Add an entry after bumping the manifest.
var releases = map[string]string{
	"0.7.0": "3618403ecbd7d4543c107705d351210fa9d62a23b9a2adb368c62f72e8cd2f66",
	"0.8.1": "7224757c7051b66e6c10335830cc17deb3bc6761dc889f9c96027c16b2136756",
	"0.8.2": "1cf6af31b0a17ded3b0e7737fd3288369f9be75d9ef86006b7c2ddcfbe612962",
}

func TestVersionedPayload(t *testing.T) {
	t.Parallel()
	files, err := bundle.ReadDir("connected")
	require.NoError(t, err)
	h := sha256.New()
	for _, entry := range files {
		data, err := bundle.ReadFile("connected/" + entry.Name())
		require.NoError(t, err)
		h.Write([]byte(entry.Name() + "\x00"))
		h.Write(data)
	}
	require.Equal(t, releases[Version()], fmt.Sprintf("%x", h.Sum(nil)), "bump the manifest and record the new payload digest")
}

func TestPackagedChrome(t *testing.T) {
	path := os.Getenv("MANIFOLD_TEST_CHROME_ZIP")
	if path == "" {
		t.Skip("set by package-chrome-extension")
	}
	require.NoError(t, VerifyArchive(path))
}

func TestVerifyArchive(t *testing.T) {
	t.Parallel()
	files, err := bundle.ReadDir("connected")
	require.NoError(t, err)
	for _, variant := range []string{"valid", "missing", "duplicate", "extra", "stale", "nested", "symlink"} {
		t.Run(variant, func(t *testing.T) {
			var buf bytes.Buffer
			writer := zip.NewWriter(&buf)
			add := func(name string, data []byte, link bool) {
				header := &zip.FileHeader{Name: name}
				if link {
					header.SetMode(os.ModeSymlink | 0600)
				}
				w, err := writer.CreateHeader(header)
				require.NoError(t, err)
				_, err = w.Write(data)
				require.NoError(t, err)
			}
			for _, file := range files {
				name := file.Name()
				data, err := bundle.ReadFile("connected/" + name)
				require.NoError(t, err)
				if name == "worker.js" {
					switch variant {
					case "missing":
						continue
					case "extra":
						add("extra.js", data, false)
					case "duplicate":
						add(name, data, false)
					case "nested":
						name = "nested/" + name
					case "stale":
						data[0] ^= 1
					}
				}
				add(name, data, variant == "symlink" && name == "worker.js")
			}
			require.NoError(t, writer.Close())
			file := filepath.Join(t.TempDir(), "test.zip")
			require.NoError(t, os.WriteFile(file, buf.Bytes(), 0600))
			err := VerifyArchive(file)
			if variant == "valid" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestConcurrentPreparationAndInterruptedWrites(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	previous := filepath.Join(root, "Manifold-for-Chrome-0.6.0")
	require.NoError(t, os.Mkdir(previous, 0700))
	calls := 0
	_, err := install(root, func(path string, b []byte, mode os.FileMode) error {
		calls++
		if calls == 3 {
			return os.ErrPermission
		}
		return os.WriteFile(path, b, mode)
	})
	require.ErrorIs(t, err, os.ErrPermission)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			dest, err := Install(root)
			if err != nil || dest != filepath.Join(root, "Manifold-for-Chrome-"+Version()) {
				t.Errorf("install %s: %v", dest, err)
			}
		})
	}
	wg.Wait()
	require.DirExists(t, previous)
	entries, err = os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 2)
}
