package desktop

import (
	"context"
	"errors"
	"time"

	"manifold/internal/computeruse"
	"manifold/internal/computeruse/controller"
)

// ComputerUse exposes local, approval-gated desktop operations and flag settings to the main window.
type ComputerUse struct {
	d              *controller.Desktop
	settingsPath   string
	runningEnabled bool
}

func NewComputerUse(d *controller.Desktop) *ComputerUse { return &ComputerUse{d: d} }

// SetSettingsPath configures the persisted computer-use settings file and the
// launch-time enabled state used to report whether a restart is required.
func (b *ComputerUse) SetSettingsPath(path string, runningEnabled bool) {
	b.settingsPath = path
	b.runningEnabled = runningEnabled
}

// GetSettings returns the saved computer-use flags alongside the active state.
func (b *ComputerUse) GetSettings() (computeruse.SettingsState, error) {
	saved, err := computeruse.LoadSettings(b.settingsPath)
	if err != nil {
		return computeruse.SettingsState{}, err
	}
	_, conflict := computeruse.ResolveSettingsConflict(saved)
	return computeruse.SettingsState{
		Saved:           saved,
		RunningEnabled:  b.runningEnabled,
		RestartRequired: saved.Enabled != b.runningEnabled,
		Conflict:        conflict,
	}, nil
}

// SaveSettings validates and saves computer-use flags, applying live runtime
// flags immediately and reporting whether a restart is needed for Enabled.
func (b *ComputerUse) SaveSettings(s computeruse.Settings) (computeruse.SettingsState, error) {
	if err := computeruse.SaveSettings(b.settingsPath, s); err != nil {
		return computeruse.SettingsState{}, err
	}
	return computeruse.SettingsState{
		Saved:           s,
		RunningEnabled:  b.runningEnabled,
		RestartRequired: s.Enabled != b.runningEnabled,
	}, nil
}

var errDesktopDisabled = errors.New("desktop control disabled")

func (b *ComputerUse) Status(chat string) controller.Status {
	if b.d == nil {
		return controller.Status{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return b.d.Status(ctx, chat)
}

func (b *ComputerUse) StartDesktop(chat, request, route string, model bool) error {
	if b.d == nil {
		return errDesktopDisabled
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return b.d.StartDesktop(ctx, chat, request, route, model)
}

func (b *ComputerUse) Decide(chat, id string, approve bool) error {
	if b.d == nil {
		return errDesktopDisabled
	}
	return b.d.Decide(chat, id, approve)
}

func (b *ComputerUse) Steer(chat, message string) error {
	if b.d == nil {
		return errDesktopDisabled
	}
	return b.d.Steer(chat, message)
}

func (b *ComputerUse) Stop() {
	if b.d != nil {
		b.d.Stop()
	}
}
