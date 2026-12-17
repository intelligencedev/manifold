package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"manifold/internal/profile"
)

const (
	windowStateVersion = 1
	defaultWidth       = 1440
	defaultHeight      = 920
	maximumDimension   = 10000
)

// The window cannot be made smaller than this.
const (
	MinimumWindowWidth  = 900
	MinimumWindowHeight = 640
)

// WindowState is the native window geometry persisted between launches.
type WindowState struct {
	Version    int  `json:"version"`
	X          int  `json:"x"`
	Y          int  `json:"y"`
	Width      int  `json:"width"`
	Height     int  `json:"height"`
	Positioned bool `json:"positioned"`
	Maximised  bool `json:"maximised"`
}

// DefaultWindowState returns safe initial dimensions for a new installation.
func DefaultWindowState() WindowState {
	return WindowState{
		Version: windowStateVersion,
		Width:   defaultWidth,
		Height:  defaultHeight,
	}
}

// WindowStateStore persists native window state outside the application bundle.
type WindowStateStore struct {
	path string
}

// NewWindowStateStore uses the current user's platform configuration directory.
func NewWindowStateStore() (*WindowStateStore, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("desktop: locate user configuration directory: %w", err)
	}
	return &WindowStateStore{
		path: filepath.Join(configDir, profile.SupportName, "window-state.json"),
	}, nil
}

// Load returns persisted state or the defaults when no state has been saved.
func (s *WindowStateStore) Load() (WindowState, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultWindowState(), nil
	}
	if err != nil {
		return DefaultWindowState(), fmt.Errorf("desktop: read window state: %w", err)
	}

	var state WindowState
	if err := json.Unmarshal(data, &state); err != nil {
		return DefaultWindowState(), fmt.Errorf("desktop: decode window state: %w", err)
	}
	return normalizeWindowState(state), nil
}

// Save atomically writes a normalized window state with user-only permissions.
func (s *WindowStateStore) Save(state WindowState) error {
	state = normalizeWindowState(state)
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("desktop: encode window state: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("desktop: create window state directory: %w", err)
	}

	temporary, err := os.CreateTemp(dir, ".window-state-*")
	if err != nil {
		return fmt.Errorf("desktop: create temporary window state: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)

	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return fmt.Errorf("desktop: secure temporary window state: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return fmt.Errorf("desktop: write window state: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return fmt.Errorf("desktop: sync window state: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("desktop: close window state: %w", err)
	}
	if err := os.Rename(temporaryPath, s.path); err != nil {
		return fmt.Errorf("desktop: replace window state: %w", err)
	}
	return nil
}

func normalizeWindowState(state WindowState) WindowState {
	defaults := DefaultWindowState()
	if state.Version != windowStateVersion {
		return defaults
	}
	if state.Width < MinimumWindowWidth || state.Width > maximumDimension {
		state.Width = defaults.Width
	}
	if state.Height < MinimumWindowHeight || state.Height > maximumDimension {
		state.Height = defaults.Height
	}
	return state
}
