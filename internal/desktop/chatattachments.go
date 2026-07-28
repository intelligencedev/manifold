package desktop

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	maximumNativeChatAttachmentSize  = 16 << 20
	maximumNativeChatAttachmentsSize = 32 << 20
)

type chatAttachmentSelector func(context.Context) ([]string, error)

// NativeChatAttachment is a validated attachment payload returned to the
// desktop frontend without exposing its local filesystem path.
type NativeChatAttachment struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	MIME   string `json:"mime"`
	Base64 string `json:"base64"`
}

// ChatAttachments owns the native file-dialog bridge for chat attachments.
type ChatAttachments struct {
	mu          sync.RWMutex
	ctx         context.Context
	selectFiles chatAttachmentSelector
}

// NewChatAttachments constructs a native chat-attachment bridge.
func NewChatAttachments() *ChatAttachments {
	return &ChatAttachments{
		selectFiles: func(ctx context.Context) ([]string, error) {
			return runtime.OpenMultipleFilesDialog(ctx, runtime.OpenDialogOptions{
				Title:                "Attach files to Manifold chat",
				CanCreateDirectories: false,
				ResolvesAliases:      true,
				Filters: []runtime.FileFilter{
					{DisplayName: "Supported Attachments", Pattern: "*.png;*.jpg;*.jpeg;*.txt;*.md;*.markdown;*.log"},
					{DisplayName: "Images", Pattern: "*.png;*.jpg;*.jpeg"},
					{DisplayName: "Text Documents", Pattern: "*.txt;*.md;*.markdown;*.log"},
				},
			})
		},
	}
}

// Startup attaches the Wails application context used to display dialogs.
func (c *ChatAttachments) Startup(ctx context.Context) {
	c.mu.Lock()
	c.ctx = ctx
	c.mu.Unlock()
}

// SelectChatAttachments selects and reads supported chat attachments. Source
// paths come only from the native dialog and are never returned to JavaScript.
func (c *ChatAttachments) SelectChatAttachments() ([]NativeChatAttachment, error) {
	c.mu.RLock()
	ctx := c.ctx
	selector := c.selectFiles
	c.mu.RUnlock()
	if ctx == nil {
		return nil, fmt.Errorf("desktop: native chat attachment dialog is not ready")
	}

	paths, err := selector(ctx)
	if err != nil {
		return nil, fmt.Errorf("desktop: select chat attachments: %w", err)
	}
	attachments := make([]NativeChatAttachment, 0, len(paths))
	var totalSize int64
	for _, path := range paths {
		attachment, err := readNativeChatAttachment(path)
		if err != nil {
			return nil, err
		}
		totalSize += attachment.Size
		if totalSize > maximumNativeChatAttachmentsSize {
			return nil, fmt.Errorf("desktop: selected chat attachments exceed the 32 MiB total limit")
		}
		attachments = append(attachments, attachment)
	}
	return attachments, nil
}

func readNativeChatAttachment(path string) (NativeChatAttachment, error) {
	file, err := os.Open(path)
	if err != nil {
		return NativeChatAttachment{}, fmt.Errorf("desktop: open selected chat attachment: %w", err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return NativeChatAttachment{}, fmt.Errorf("desktop: inspect selected chat attachment: %w", err)
	}
	name := filepath.Base(path)
	if !info.Mode().IsRegular() {
		return NativeChatAttachment{}, fmt.Errorf("desktop: selected chat attachment is not a regular file: %s", name)
	}
	if info.Size() > maximumNativeChatAttachmentSize {
		return NativeChatAttachment{}, fmt.Errorf("desktop: selected chat attachment exceeds the 16 MiB per-file limit: %s", name)
	}

	data, err := io.ReadAll(io.LimitReader(file, maximumNativeChatAttachmentSize+1))
	if err != nil {
		return NativeChatAttachment{}, fmt.Errorf("desktop: read selected chat attachment: %w", err)
	}
	if len(data) > maximumNativeChatAttachmentSize {
		return NativeChatAttachment{}, fmt.Errorf("desktop: selected chat attachment exceeds the 16 MiB per-file limit: %s", name)
	}
	mime, err := nativeChatAttachmentMIME(name, data)
	if err != nil {
		return NativeChatAttachment{}, err
	}
	return NativeChatAttachment{
		Name:   name,
		Size:   int64(len(data)),
		MIME:   mime,
		Base64: base64.StdEncoding.EncodeToString(data),
	}, nil
}

func nativeChatAttachmentMIME(name string, data []byte) (string, error) {
	extension := strings.ToLower(filepath.Ext(name))
	switch extension {
	case ".png", ".jpg", ".jpeg":
		mime := http.DetectContentType(data)
		if mime != "image/png" && mime != "image/jpeg" {
			return "", fmt.Errorf("desktop: selected image has unsupported content: %s", name)
		}
		return mime, nil
	case ".txt", ".log":
		if !utf8.Valid(data) {
			return "", fmt.Errorf("desktop: selected text attachment is not valid UTF-8: %s", name)
		}
		return "text/plain", nil
	case ".md", ".markdown":
		if !utf8.Valid(data) {
			return "", fmt.Errorf("desktop: selected text attachment is not valid UTF-8: %s", name)
		}
		return "text/markdown", nil
	default:
		return "", fmt.Errorf("desktop: unsupported chat attachment type: %s", name)
	}
}
