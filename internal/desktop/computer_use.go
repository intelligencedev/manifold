package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"manifold/internal/computeruse"
	"manifold/internal/computeruse/controller"
)

// ComputerUse exposes local, approval-gated desktop operations and flag settings to the main window.
type ComputerUse struct {
	d              *controller.Desktop
	settingsPath   string
	runningEnabled bool
	system         accessSystem
	setup          *computeruse.Setup
}

// accessSystem is what the operating system offers for its permissions.
type accessSystem struct {
	read          func() computeruse.Access
	request, open func(kind string) error
	requestApp    func(bundle string) error
}

func NewComputerUse(d *controller.Desktop) *ComputerUse {
	return &ComputerUse{d: d, system: accessSystem{
		read: computeruse.ReadAccess, request: computeruse.RequestAccess, open: computeruse.OpenAccess,
		requestApp: computeruse.RequestAppAccess,
	}}
}

// Access reports the system permissions that computer use needs, and how far
// the person got with setting it up.
func (b *ComputerUse) Access() computeruse.Access {
	a := b.system.read()
	if b.setup != nil {
		a.Asked, a.Picture = b.setup.Asked(), b.setup.Picture()
	}
	a.Ready = b.d != nil && b.d.Ready()
	return a
}

// RequestAccess has the system ask for the first missing permission that it
// was not asked for yet. The system drops a second question while one is open.
func (b *ComputerUse) RequestAccess() (computeruse.Access, error) {
	a := b.Access()
	missing := a.Missing()
	if len(missing) == 0 || slices.Contains(a.Asked, missing[0]) {
		return a, nil
	}
	if err := b.system.request(missing[0]); err != nil {
		return a, err
	}
	if b.setup != nil {
		if err := b.setup.MarkAsked(missing[0]); err != nil {
			return a, err
		}
	}
	return b.Access(), nil
}

// OpenAccess opens the system's page for one permission.
func (b *ComputerUse) OpenAccess(kind string) error { return b.system.open(kind) }

// RequestApp has the system ask whether Manifold may control one application.
func (b *ComputerUse) RequestApp(bundle string) error { return b.system.requestApp(bundle) }

// TestPicture takes one picture of the screen, the way a task does, and drops
// it. The system may ask the person about direct capture during this.
func (b *ComputerUse) TestPicture() (computeruse.Access, error) {
	if b.d == nil {
		return b.Access(), errDesktopDisabled
	}
	err := b.d.TestPicture(context.Background())
	return b.Access(), err
}

// SetSettingsPath configures the persisted computer-use settings file and the
// launch-time enabled state used to report whether a restart is required.
func (b *ComputerUse) SetSettingsPath(path string, runningEnabled bool) {
	b.settingsPath = path
	if path != "" {
		b.setup = computeruse.NewSetup(filepath.Dir(path))
	}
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
