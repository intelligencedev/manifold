package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"manifold/internal/persistence/sqlite"
)

// storageCheckTimeout bounds one inspection, as the old command did.
const storageCheckTimeout = 30 * time.Second

// StorageCheck inspects the profile's database, or a copy the user picks,
// without a running backend. It reads no table contents. The UI never names a
// path: files come from native dialogs only.
type StorageCheck struct {
	profile func() (string, error)
	choose  func() (string, error)
	saveAs  func(name string) (string, error)
	home    func() (string, error)
	timeout time.Duration

	mu   sync.Mutex
	last *sqlite.Inspection
}

// NewStorageCheck returns a check of the database that profile names.
func NewStorageCheck(app *application.App, profile func() (string, error)) *StorageCheck {
	return &StorageCheck{
		profile: profile,
		choose: func() (string, error) {
			paths, err := selectFiles(app, "Choose a Manifold database to check", nil)
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		},
		saveAs: func(name string) (string, error) {
			dialog := app.Dialog.SaveFile().SetMessage("Save the storage report").SetFilename(name)
			if window, ok := app.Window.GetByName(MainWindow); ok {
				dialog.AttachToWindow(window)
			}
			path, err := dialog.PromptForSingleSelection()
			if isDialogCancelled(err) {
				return "", nil
			}
			return path, err
		},
		home:    os.UserHomeDir,
		timeout: storageCheckTimeout,
	}
}

// CheckProfile inspects the database Manifold is using.
func (s *StorageCheck) CheckProfile(ctx context.Context) (*sqlite.Inspection, error) {
	path, err := s.profile()
	if err != nil {
		return nil, fmt.Errorf("desktop: locate the database: %w", err)
	}
	return s.inspect(ctx, path), nil
}

// CheckCopy asks for a database file and inspects it. It returns nothing when
// the user chooses no file.
func (s *StorageCheck) CheckCopy(ctx context.Context) (*sqlite.Inspection, error) {
	path, err := s.choose()
	if err != nil {
		return nil, fmt.Errorf("desktop: choose a database: %w", err)
	}
	if path == "" {
		return nil, nil
	}
	return s.inspect(ctx, path), nil
}

func (s *StorageCheck) inspect(ctx context.Context, path string) *sqlite.Inspection {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	result := sqlite.Inspect(ctx, path)
	s.mu.Lock()
	s.last = &result
	s.mu.Unlock()
	return &result
}

// SaveReport writes the latest inspection to a file the user chooses and
// returns its path, or nothing when the user cancels. The report holds no
// table contents, and the home folder in its path is written as "~".
func (s *StorageCheck) SaveReport() (string, error) {
	s.mu.Lock()
	last := s.last
	s.mu.Unlock()
	if last == nil {
		return "", errors.New("desktop: check storage before saving a report")
	}
	report := *last
	if home, err := s.home(); err == nil && home != "" {
		if rest, ok := strings.CutPrefix(report.Path, home+string(filepath.Separator)); ok {
			report.Path = "~" + string(filepath.Separator) + rest
		}
	}
	content, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", fmt.Errorf("desktop: write storage report: %w", err)
	}
	path, err := s.saveAs("manifold-storage-report-" + report.StartedAt.Format("20060102-150405") + ".json")
	if err != nil || path == "" {
		return "", err
	}
	if err := writeFileAtomically(path, append(content, '\n')); err != nil {
		return "", fmt.Errorf("desktop: write storage report: %w", err)
	}
	return path, nil
}

// writeFileAtomically replaces path with content, or leaves it as it was.
func writeFileAtomically(path string, content []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".manifold-report-*")
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}
