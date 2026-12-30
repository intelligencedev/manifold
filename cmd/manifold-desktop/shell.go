package main

import (
	"context"
	"log"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"manifold/internal/desktop"
	"manifold/internal/desktop/ui"
	"manifold/internal/signals"
)

const (
	navigateEvent          = "manifold:navigate"
	toggleSidebarEvent     = "manifold:toggle-sidebar"
	commandPaletteEvent    = "manifold:command-palette"
	mcpOAuthCompletedEvent = "manifold:mcp-oauth-completed"
)

// nativeShell owns the main window, its saved geometry and the menu.
type nativeShell struct {
	activation atomic.Uint64
	quitting   atomic.Bool
	trayFailed atomic.Bool
	closing    atomic.Bool
	explained  bool // accessed by the one close request in progress
	tray       *application.SystemTray
	store      *desktop.WindowStateStore // nil when the geometry cannot be saved
	state      desktop.WindowState       // geometry at launch

	mu       sync.Mutex
	recorder signals.Recorder
	app      *application.App // set together with window
	window   *application.WebviewWindow
}

func newNativeShell(store *desktop.WindowStateStore, state desktop.WindowState) *nativeShell {
	return &nativeShell{store: store, state: state}
}

func (s *nativeShell) setRecorder(recorder signals.Recorder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.quitting.Load() {
		s.recorder = recorder
	}
}

func (s *nativeShell) record(event signals.Event) {
	s.mu.Lock()
	recorder := s.recorder
	s.mu.Unlock()
	if recorder != nil {
		recorder.Record(context.Background(), event)
	}
}

// open creates the window and restores its geometry. The app must be running,
// and the window exists once open returns.
func (s *nativeShell) open(app *application.App, goos string) *application.WebviewWindow {
	state := s.state
	window := app.Window.NewWithOptions(windowOptions(goos, state))
	// macOS creates the window from a content size, while the saved size is that
	// of the whole frame. Applying it here stops the title-bar height from
	// accumulating across launches.
	window.SetSize(state.Width, state.Height)
	if state.Positioned {
		window.SetRelativePosition(state.X, state.Y)
	}
	if state.Maximised {
		window.Maximise()
	}
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if s.quitting.Load() {
			s.close()
			return
		}
		event.Cancel()
		if s.closing.CompareAndSwap(false, true) {
			go func() {
				defer s.closing.Store(false)
				s.requestHide(app, window, goos)
			}()
		}
	})

	s.mu.Lock()
	s.app, s.window = app, window
	s.mu.Unlock()
	window.Show()
	s.record(signals.WindowShown{})
	return window
}

func windowOptions(goos string, state desktop.WindowState) application.WebviewWindowOptions {
	options := application.WebviewWindowOptions{
		Name:             desktop.MainWindow,
		Title:            appName,
		URL:              ui.AppOrigin(goos) + "/",
		Width:            state.Width,
		Height:           state.Height,
		MinWidth:         desktop.MinimumWindowWidth,
		MinHeight:        desktop.MinimumWindowHeight,
		Hidden:           true,
		BackgroundColour: application.NewRGB(9, 13, 18),
		EnableFileDrop:   true,
		// Windows draws the application menu inside the window.
		UseApplicationMenu: true,
		Permissions:        map[application.PermissionType]application.Permission{},
		Mac:                application.MacWindow{Appearance: application.NSAppearanceNameDarkAqua},
	}
	if goos == "darwin" {
		// The UI asks macOS for microphone and camera access through
		// MicrophonePermissions and CameraPermissions before capture. Without
		// this, WebKit would ask a second time or reject capture.
		options.Permissions[application.PermissionMicrophone] = application.PermissionAllow
		options.Permissions[application.PermissionCamera] = application.PermissionAllow
	}
	return options
}

// close saves the geometry while the window still exists. Closing the window
// and quitting the app both reach it, in either order.
func (s *nativeShell) close() {
	s.quitting.Store(true)
	s.mu.Lock()
	window := s.window
	s.window = nil
	recorder := s.recorder
	s.recorder = nil
	s.mu.Unlock()
	if recorder != nil {
		recorder.Record(context.Background(), signals.ShutdownStarted{})
	}
	s.save(window)
}

func (s *nativeShell) save(window *application.WebviewWindow) {
	if window == nil || s.store == nil {
		return
	}
	state := s.state
	state.Maximised = window.IsMaximised()
	if !state.Maximised {
		state.X, state.Y = window.RelativePosition()
		state.Width, state.Height = window.Size()
		state.Positioned = true
		if state.Width == 0 {
			return // The window is already gone, so there is nothing to measure.
		}
	}
	if err := s.store.Save(state); err != nil {
		log.Printf("save desktop window state: %v", err)
	}
}

// activate brings the window to the front. It may be called from any goroutine
// and does nothing until the window exists.
func (s *nativeShell) activate() {
	s.activation.Add(1)
	s.mu.Lock()
	app, window := s.app, s.window
	s.mu.Unlock()
	if window == nil {
		return
	}
	application.InvokeAsync(func() {
		if s.quitting.Load() {
			return
		}
		app.Show()
		window.UnMinimise()
		window.Show()
		s.record(signals.WindowShown{})
		window.Focus()
		app.Event.Emit(visibilityEvent, true)
	})
}

// applicationMenu builds the menu. Its commands reach the UI through emit.
func applicationMenu(emit desktop.EventEmitter, show, quit func()) *application.Menu {
	menu := application.NewMenu()
	menu.AddRole(application.AppMenu)
	file := menu.AddSubmenu("File")
	addLifecycleMenu(file, show, quit, true)
	menu.AddRole(application.EditMenu)
	add := func(menu *application.Menu, label, accelerator, event string, data ...any) {
		menu.Add(label).SetAccelerator(accelerator).OnClick(func(*application.Context) {
			emit(event, data...)
		})
	}

	viewMenu := menu.AddSubmenu("View")
	add(viewMenu, "Command Palette…", "CmdOrCtrl+K", commandPaletteEvent)
	add(viewMenu, "Toggle Sidebar", "CmdOrCtrl+OptionOrAlt+S", toggleSidebarEvent)
	// Text zoom for reading and accessibility. The layout reflows because
	// the webview's CSS width shrinks as magnification grows.
	viewMenu.AddSeparator()
	viewMenu.AddRole(application.ResetZoom)
	viewMenu.AddRole(application.ZoomIn)
	viewMenu.AddRole(application.ZoomOut)

	goMenu := menu.AddSubmenu("Go")
	add(goMenu, "Chat", "CmdOrCtrl+1", navigateEvent, "/chat")
	add(goMenu, "Projects", "CmdOrCtrl+2", navigateEvent, "/projects")
	add(goMenu, "Agents", "CmdOrCtrl+3", navigateEvent, "/agents")
	add(goMenu, "Pulse", "CmdOrCtrl+4", navigateEvent, "/pulse")
	goMenu.AddSeparator()
	add(goMenu, "Settings…", "CmdOrCtrl+,", navigateEvent, "/settings")

	menu.AddRole(application.WindowMenu)
	return menu
}
