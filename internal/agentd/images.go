package agentd

import (
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"manifold/internal/llm"
	"manifold/internal/sandbox"
)

type savedImage struct {
	Name     string
	MIME     string
	DataURL  string
	RelPath  string
	FullPath string
	URL      string
}

type savedVideo struct {
	Name     string
	MIME     string
	DataURL  string
	RelPath  string
	FullPath string
	URL      string
}

func saveGeneratedImages(baseDir string, imgs []llm.GeneratedImage, projectID string) []savedImage {
	out := make([]savedImage, 0, len(imgs))
	if len(imgs) == 0 {
		return out
	}
	baseDir = strings.TrimSpace(baseDir)
	for idx, img := range imgs {
		mimeType := strings.TrimSpace(img.MIMEType)
		if mimeType == "" {
			mimeType = "image/png"
		}
		dataURL := fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(img.Data))
		entry := savedImage{
			MIME:    mimeType,
			DataURL: dataURL,
		}

		rel, err := writeGeneratedMedia(baseDir, "image", mimeType, img.Data)
		if err != nil {
			log.Error().Msg("save_generated_media_failed")
		} else {
			entry.RelPath = rel
			entry.FullPath = filepath.Join(baseDir, rel)
			entry.Name = filepath.Base(rel)
			entry.URL = projectFileURL(projectID, rel)
		}

		if entry.Name == "" {
			entry.Name = fmt.Sprintf("image-%d", idx+1)
		}
		out = append(out, entry)
	}
	return out
}

func saveGeneratedVideos(baseDir string, videos []llm.GeneratedVideo, projectID string) []savedVideo {
	out := make([]savedVideo, 0, len(videos))
	if len(videos) == 0 {
		return out
	}
	baseDir = strings.TrimSpace(baseDir)
	for idx, video := range videos {
		mimeType := strings.TrimSpace(video.MIMEType)
		if mimeType == "" {
			mimeType = "video/mp4"
		}
		entry := savedVideo{MIME: mimeType, URL: strings.TrimSpace(video.URL)}
		if len(video.Data) > 0 {
			entry.DataURL = fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(video.Data))
			rel, err := writeGeneratedMedia(baseDir, "video", mimeType, video.Data)
			if err != nil {
				log.Error().Msg("save_generated_media_failed")
			} else {
				entry.RelPath = rel
				entry.FullPath = filepath.Join(baseDir, rel)
				entry.Name = filepath.Base(rel)
				entry.URL = projectFileURL(projectID, rel)
			}
		}
		if entry.Name == "" {
			entry.Name = fmt.Sprintf("video-%d", idx+1)
		}
		out = append(out, entry)
	}
	return out
}

// writeGeneratedMedia creates a new file below the authorized project
// root. On failure the caller retains the inline response for the view.
func writeGeneratedMedia(baseDir, kind, mimeType string, data []byte) (string, error) {
	ext := ".png"
	if kind == "video" {
		ext = ".mp4"
	}
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		ext = exts[0]
	}
	file := "generated_" + kind + "_" + uuid.NewString() + ext
	rel, err := sandbox.SanitizeArg(baseDir, filepath.Join(kind+"s", file))
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(rel), 0700); err != nil {
		return "", err
	}
	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return "", errors.Join(err, root.Remove(rel))
	}
	return rel, nil
}

func projectFileURL(projectID, relPath string) string {
	if strings.TrimSpace(projectID) == "" || strings.TrimSpace(relPath) == "" {
		return ""
	}
	qp := url.Values{}
	qp.Set("path", relPath)
	return "/api/projects/" + url.PathEscape(projectID) + "/files?" + qp.Encode()
}

func appendImageSummary(content string, imgs []savedImage) string {
	if len(imgs) == 0 {
		return content
	}
	var sb strings.Builder
	sb.WriteString(content)
	if content != "" && !strings.HasSuffix(content, "\n") {
		sb.WriteString("\n")
	}
	if content != "" {
		sb.WriteString("\n")
	}
	sb.WriteString("Generated images:\n")
	for i, img := range imgs {
		name := img.RelPath
		if name == "" {
			name = img.Name
		}
		if name == "" {
			name = fmt.Sprintf("image-%d", i+1)
		}
		if img.URL != "" {
			sb.WriteString("- ")
			sb.WriteString(img.URL)
			sb.WriteString("\n")
		} else {
			sb.WriteString("- ")
			sb.WriteString(name)
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

func appendVideoSummary(content string, videos []savedVideo) string {
	if len(videos) == 0 {
		return content
	}
	var sb strings.Builder
	sb.WriteString(content)
	if content != "" && !strings.HasSuffix(content, "\n") {
		sb.WriteString("\n")
	}
	if content != "" {
		sb.WriteString("\n")
	}
	sb.WriteString("Generated videos:\n")
	for i, video := range videos {
		name := video.RelPath
		if name == "" {
			name = video.URL
		}
		if name == "" {
			name = video.Name
		}
		if name == "" {
			name = fmt.Sprintf("video-%d", i+1)
		}
		sb.WriteString("- ")
		sb.WriteString(name)
		sb.WriteString("\n")
	}
	return sb.String()
}
