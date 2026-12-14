package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"manifold/internal/config"
	"manifold/internal/observability"
)

// Diagnostics is available only on the embedded host. No path or arbitrary
// file content is accepted from the WebView.
type Diagnostics struct {
	logPath  string
	reveal   func(string) error
	recorder *observability.LogRecorder
	saveAs   func() (string, error)
	mu       sync.Mutex
	preview  string
}

var (
	errUnavailable = errors.New("local diagnostics unavailable")
	errPreview     = errors.New("preview the current report before saving")
	errSave        = errors.New("choose a new, writable JSON file")
)

// NewDiagnostics binds local history to a native picker.
func NewDiagnostics(app *application.App, r *observability.LogRecorder) *Diagnostics {
	return &Diagnostics{recorder: r, logPath: config.DefaultLogPath(), reveal: func(path string) error {
		if app == nil {
			return errUnavailable
		}
		return app.Env.OpenFileManager(path, true)
	}, saveAs: func() (string, error) {
		dialog := app.Dialog.SaveFile().SetMessage("Save diagnostic report").SetFilename("manifold-diagnostics.json")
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

// History inspects or updates the local database owned by the recorder.
func (d *Diagnostics) History(ctx context.Context, action string, days int, paused bool) (observability.HistoryStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.recorder == nil {
		return observability.HistoryStatus{}, errUnavailable
	}
	if action != "status" {
		d.preview = ""
	}
	return d.recorder.History(ctx, action, days, paused)
}

// Preview prepares a local report without opening or writing any files.
func (d *Diagnostics) Preview(ctx context.Context, window string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.recorder == nil {
		return "", errUnavailable
	}
	doc, err := d.recorder.SupportPreview(ctx, window)
	d.preview = doc
	return doc, err
}

// Save requires a matching preview both before and after the dialog.
// Do not hold a lock during a modal call into the platform event loop.
func (d *Diagnostics) Save(ctx context.Context, reviewed string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	d.mu.Lock()
	ok := reviewed != "" && d.preview == reviewed
	d.mu.Unlock()
	if !ok {
		return false, errPreview
	}
	path, err := d.saveAs()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err != nil {
		return false, errSave
	}
	if path == "" {
		return false, nil
	}
	if !strings.EqualFold(filepath.Ext(path), ".json") {
		return false, errSave
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if reviewed != d.preview {
		return false, errPreview
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := writeNewFile(path, d.preview); err != nil {
		return false, errSave
	}
	d.preview = ""
	return true, nil
}

// RevealLog selects the profile log in the native file manager. The caller
// cannot choose a path and receives neither the location nor the contents.
func (d *Diagnostics) RevealLog() error {
	st, err := os.Lstat(d.logPath)
	if err != nil || !st.Mode().IsRegular() || d.reveal == nil || d.reveal(d.logPath) != nil {
		return errors.New("cannot show the local log. Check access to the app folder")
	}
	return nil
}
