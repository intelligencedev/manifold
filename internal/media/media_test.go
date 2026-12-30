package media

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func TestSaveImagesAndSummary(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	saved := SaveImages(dir, []llm.GeneratedImage{{
		Data:     []byte("pngbytes"),
		MIMEType: "image/png",
	}}, "proj-1")
	require.Len(t, saved, 1)
	require.True(t, strings.HasPrefix(saved[0].RelPath, "images/generated_image_"))
	require.Equal(t, filepath.Join(dir, saved[0].RelPath), saved[0].FullPath)
	require.Contains(t, saved[0].URL, "/api/projects/proj-1/files?path=images%2F")

	raw, err := os.ReadFile(saved[0].FullPath)
	require.NoError(t, err)
	require.Equal(t, []byte("pngbytes"), raw)

	summary := AppendImageSummary("Generated image", saved)
	require.Contains(t, summary, "Generated images:")
	require.Contains(t, summary, saved[0].RelPath)
	require.Contains(t, summary, saved[0].URL)
}

func TestSaveVideosAndSummary(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	saved := SaveVideos(dir, []llm.GeneratedVideo{{
		Data:     []byte("mp4bytes"),
		MIMEType: "video/mp4",
	}}, "proj-2")
	require.Len(t, saved, 1)
	require.True(t, strings.HasPrefix(saved[0].RelPath, "videos/generated_video_"))
	require.Equal(t, filepath.Join(dir, saved[0].RelPath), saved[0].FullPath)
	require.Contains(t, saved[0].URL, "/api/projects/proj-2/files?path=videos%2F")

	raw, err := os.ReadFile(saved[0].FullPath)
	require.NoError(t, err)
	require.Equal(t, []byte("mp4bytes"), raw)

	summary := AppendVideoSummary("Generated video", saved)
	require.Contains(t, summary, "Generated videos:")
	require.Contains(t, summary, saved[0].RelPath)
	require.Contains(t, summary, saved[0].URL)
}
