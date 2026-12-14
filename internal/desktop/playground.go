package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// PlaygroundExports saves dataset rows or a run report to a native file choice.
type PlaygroundExports struct {
	choose func(string) (string, error)
}

var (
	playgroundName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,180}\.(json|csv)$`)
	errExport      = errors.New("choose a new writable file in the selected format")
)

// NewPlaygroundExports attaches export dialogs to the main window.
func NewPlaygroundExports(app *application.App) *PlaygroundExports {
	return &PlaygroundExports{choose: func(name string) (string, error) {
		dialog := app.Dialog.SaveFile().SetMessage("Save Playground export").SetFilename(name)
		if w, ok := app.Window.GetByName(MainWindow); ok {
			dialog.AttachToWindow(w)
		}
		path, err := dialog.PromptForSingleSelection()
		if isDialogCancelled(err) {
			return "", nil
		}
		return path, err
	}}
}

// Save returns false without an error on cancellation. A suggested basename
// can never choose the destination or replace an existing file.
func (p *PlaygroundExports) Save(ctx context.Context, name, content string) (bool, error) {
	if !playgroundName.MatchString(name) || !validExport(filepath.Ext(name), content) {
		return false, errors.New("invalid Playground export format or size")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	path, err := p.choose(name)
	if err != nil {
		return false, errExport
	}
	if path == "" {
		return false, nil
	}
	if !strings.EqualFold(filepath.Ext(path), filepath.Ext(name)) {
		return false, errExport
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := writeNewFile(path, content); err != nil {
		return false, errExport
	}
	return true, nil
}

func validExport(ext, content string) bool {
	if len(content) > 32<<20 {
		return false
	}
	if ext == ".csv" {
		return strings.HasPrefix(content, "rowId,variantId,inputs,expected,renderedPrompt,output\n")
	}
	s := strings.TrimSpace(content)
	return (strings.HasPrefix(s, "[") || strings.HasPrefix(s, "{")) && json.Valid([]byte(content))
}

func writeNewFile(path, content string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(file, content)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}
