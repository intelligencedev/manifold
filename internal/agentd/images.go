package agentd

import (
	"manifold/internal/llm"
	"manifold/internal/media"
)

type savedImage = media.SavedImage
type savedVideo = media.SavedVideo

func saveGeneratedImages(baseDir string, imgs []llm.GeneratedImage, projectID string) []savedImage {
	return media.SaveImages(baseDir, imgs, projectID)
}

func saveGeneratedVideos(baseDir string, videos []llm.GeneratedVideo, projectID string) []savedVideo {
	return media.SaveVideos(baseDir, videos, projectID)
}

func projectFileURL(projectID, relPath string) string {
	return media.ProjectFileURL(projectID, relPath)
}

func appendImageSummary(content string, imgs []savedImage) string {
	return media.AppendImageSummary(content, imgs)
}

func appendVideoSummary(content string, videos []savedVideo) string {
	return media.AppendVideoSummary(content, videos)
}
