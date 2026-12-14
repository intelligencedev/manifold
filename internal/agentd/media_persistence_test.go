package agentd

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/observability"
)

func TestGeneratedMediaStorageFailureIsPrivate(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "marker-private-path")
	require.NoError(t, os.WriteFile(file, nil, 0600))
	var logs bytes.Buffer
	original := log.Logger
	log.Logger = zerolog.New(&logs)
	defer func() { log.Logger = original }()
	img := saveGeneratedImages(file, []llm.GeneratedImage{{Data: []byte("marker-image")}}, "marker-project")
	vid := saveGeneratedVideos(file, []llm.GeneratedVideo{{Data: []byte("marker-video")}}, "marker-project")
	require.Len(t, img, 1)
	require.Len(t, vid, 1)
	require.Empty(t, img[0].RelPath)
	require.Empty(t, vid[0].RelPath)
	require.NotEmpty(t, img[0].DataURL)
	require.NotEmpty(t, vid[0].DataURL)
	require.NotContains(t, logs.String(), "marker-")
	require.NotContains(t, logs.String(), dir)
	for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		clean := string(observability.SanitizeLogLine(line))
		require.Contains(t, clean, "media.save.failed")
		require.NotContains(t, clean, "marker-")
	}
}

func TestGeneratedMediaPrivateWorkspace(t *testing.T) {
	dir := t.TempDir()
	img := saveGeneratedImages(dir, []llm.GeneratedImage{{Data: []byte("body"), MIMEType: "image/png"}}, "p")
	vid := saveGeneratedVideos(dir, []llm.GeneratedVideo{{Data: []byte("body"), MIMEType: "video/mp4"}}, "p")
	for _, path := range []string{img[0].FullPath, vid[0].FullPath} {
		b, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, "body", string(b))
		if runtime.GOOS != "windows" {
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0), info.Mode().Perm()&0077)
		}
	}
}
