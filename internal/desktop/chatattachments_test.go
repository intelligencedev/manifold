package desktop

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewChatAttachments(t *testing.T) {
	t.Parallel()

	bridge := NewChatAttachments()
	require.NotNil(t, bridge)
	require.NotNil(t, bridge.selectFiles)
}

func TestChatAttachmentsStartupAndSelection(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	textPath := filepath.Join(directory, "notes.md")
	imagePath := filepath.Join(directory, "pixel.png")
	require.NoError(t, os.WriteFile(textPath, []byte("# Native attachment"), 0o600))
	require.NoError(t, os.WriteFile(imagePath, onePixelPNG(t), 0o600))

	bridge := NewChatAttachments()
	bridge.selectFiles = func(context.Context) ([]string, error) {
		return []string{textPath, imagePath}, nil
	}
	bridge.Startup(context.Background())

	attachments, err := bridge.SelectChatAttachments()
	require.NoError(t, err)
	require.Len(t, attachments, 2)
	require.Equal(t, "notes.md", attachments[0].Name)
	require.Equal(t, "text/markdown", attachments[0].MIME)
	decoded, err := base64.StdEncoding.DecodeString(attachments[0].Base64)
	require.NoError(t, err)
	require.Equal(t, "# Native attachment", string(decoded))
	require.Equal(t, "pixel.png", attachments[1].Name)
	require.Equal(t, "image/png", attachments[1].MIME)
}

func TestChatAttachmentsCancellation(t *testing.T) {
	t.Parallel()

	bridge := NewChatAttachments()
	bridge.selectFiles = func(context.Context) ([]string, error) {
		return nil, nil
	}
	bridge.Startup(context.Background())

	attachments, err := bridge.SelectChatAttachments()
	require.NoError(t, err)
	require.Empty(t, attachments)
}

func TestChatAttachmentsRequiresStartup(t *testing.T) {
	t.Parallel()

	attachments, err := NewChatAttachments().SelectChatAttachments()
	require.ErrorContains(t, err, "not ready")
	require.Nil(t, attachments)
}

func TestChatAttachmentsRejectsUnsupportedAndInvalidFiles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		filename string
		contents []byte
		error    string
	}{
		{name: "extension", filename: "archive.zip", contents: []byte("zip"), error: "unsupported"},
		{name: "image content", filename: "photo.jpg", contents: []byte("not an image"), error: "unsupported content"},
		{name: "text encoding", filename: "notes.txt", contents: []byte{0xff, 0xfe}, error: "UTF-8"},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), test.filename)
			require.NoError(t, os.WriteFile(path, test.contents, 0o600))
			_, err := readNativeChatAttachment(path)
			require.ErrorContains(t, err, test.error)
		})
	}
}

func TestChatAttachmentsRejectsOversizedFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "large.txt")
	file, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, file.Truncate(maximumNativeChatAttachmentSize+1))
	require.NoError(t, file.Close())

	_, err = readNativeChatAttachment(path)
	require.ErrorContains(t, err, "16 MiB")
}

func TestNativeChatAttachmentMIME(t *testing.T) {
	t.Parallel()

	mime, err := nativeChatAttachmentMIME("README.markdown", []byte("hello"))
	require.NoError(t, err)
	require.Equal(t, "text/markdown", mime)
}

func onePixelPNG(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	require.NoError(t, err)
	return data
}
