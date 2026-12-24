package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ArtifactExports saves rich chat artifacts and diagrams to a native file choice.
type ArtifactExports struct {
	choose func(string) (string, error)
}

const maxArtifactExportBytes = 2 << 20

var (
	artifactNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,179}\.(html|svg|mmd)$`)
	errArtifactExport   = errors.New("choose a new writable file in the selected format")
)

// NewArtifactExports attaches artifact save dialogs to the main window.
func NewArtifactExports(app *application.App) *ArtifactExports {
	return &ArtifactExports{choose: func(name string) (string, error) {
		return saveFile(app, "Save artifact", name)
	}}
}

// Save writes content to the user-selected destination. It returns (false, nil)
// when the user cancels the native save dialog, and never overwrites an existing file.
func (a *ArtifactExports) Save(ctx context.Context, name, content string) (bool, error) {
	if !validArtifactName(name) || len(content) > maxArtifactExportBytes {
		return false, errors.New("invalid artifact filename or size")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	path, err := a.choose(name)
	if err != nil {
		return false, errArtifactExport
	}
	if path == "" {
		return false, nil
	}
	if !strings.EqualFold(filepath.Ext(path), filepath.Ext(name)) {
		return false, errArtifactExport
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := writeNewFile(path, content); err != nil {
		return false, errArtifactExport
	}
	return true, nil
}

func validArtifactName(name string) bool {
	if strings.Contains(name, "..") {
		return false
	}
	return artifactNamePattern.MatchString(name)
}
