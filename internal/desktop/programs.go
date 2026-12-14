package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// MCPPrograms supplies a local path to an unsaved MCP connection draft.
type MCPPrograms struct {
	choose func() ([]string, error)
}

// NewMCPPrograms attaches the chooser to the host window.
func NewMCPPrograms(app *application.App) *MCPPrograms {
	return &MCPPrograms{choose: func() ([]string, error) {
		var filters []application.FileFilter
		if runtime.GOOS == "windows" {
			filters = []application.FileFilter{{DisplayName: "Programs", Pattern: "*.exe"}}
		}
		return selectFiles(app, "Choose one MCP server program", filters)
	}}
}

// Choose never starts the program. Cancellation leaves the draft unchanged.
func (p *MCPPrograms) Choose(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	paths, err := p.choose()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", errors.New("could not open the program picker")
	}
	if len(paths) == 0 {
		return "", nil
	}
	if len(paths) != 1 || !executableProgram(paths[0]) {
		return "", errors.New("select one executable program")
	}
	return paths[0], nil
}

func executableProgram(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Ext(path), ".exe")
	}
	return info.Mode().Perm()&0111 != 0
}
