package main

import (
	"context"
	"crypto/rand"
	"log"
	"strings"
	"time"

	"manifold/internal/computeruse/controller"
	"manifold/internal/desktop"
	"manifold/internal/signals"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const visibilityEvent = "manifold:window-visible"

func addLifecycleMenu(menu *application.Menu, show, quit func(), keys bool) {
	showItem := menu.Add("Show Manifold").OnClick(func(*application.Context) { show() })
	menu.AddSeparator()
	quitItem := menu.Add("Quit Manifold").OnClick(func(*application.Context) { quit() })
	if keys {
		showItem.SetAccelerator("CmdOrCtrl+Shift+M")
		quitItem.SetAccelerator("CmdOrCtrl+Q")
	}
}

func (s *nativeShell) installTray(app *application.App, goos string, pilot *controller.Desktop) {
	menu := application.NewMenu()
	if pilot != nil {
		menu.Add("Stop desktop task").OnClick(func(*application.Context) { pilot.Stop() })
		menu.AddSeparator()
	}
	addLifecycleMenu(menu, s.activate, app.Quit, false)
	tray := app.SystemTray.New()
	tray.SetTooltip(appName)
	if goos == "darwin" {
		tray.SetLabel(appName)
		tray.OnClick(tray.OpenMenu)
	} else {
		tray.OnClick(s.activate)
	}
	tray.OnRightClick(tray.OpenMenu)
	tray.SetMenu(menu)
	s.tray = tray
}

// Wails reports tray registration failures through the host handlers. If the
// tray disappears while hidden, restore the window immediately.
func (s *nativeShell) hostWarning(message string) {
	lower := strings.ToLower(message)
	if strings.Contains(lower, "systray") || strings.Contains(lower, "shellnotifyicon") || strings.Contains(lower, "system tray") {
		if !s.trayFailed.Swap(true) {
			s.record(signals.TrayUnavailable{})
		}
		s.activate()
		log.Print("desktop host: system tray unavailable")
		return
	}
	log.Printf("desktop host: %s", message)
}

// PositionWindow is the Wails Windows API that checks the icon's current
// shell bounds. Suppress the final move so the user's geometry is untouched.
// macOS uses the Dock in addition to the status menu.
type trayProbe struct{ application.Window }

func (trayProbe) SetBounds(application.Rect) {}

func (s *nativeShell) canHide(window application.Window, goos string) bool {
	if s.quitting.Load() || s.tray == nil || s.trayFailed.Load() {
		return false
	}
	switch goos {
	case "windows":
		return s.tray.PositionWindow(trayProbe{window}, 0) == nil
	case "darwin":
		return true
	}
	return false
}

func (s *nativeShell) requestHide(app *application.App, window *application.WebviewWindow, goos string) {
	unavailable := func() {
		if !s.quitting.Load() {
			desktop.Ask(app.Context(), app, "Manifold will stay open", "The system tray is unavailable. Use Quit Manifold to stop the app and scheduled work.", "OK")
		}
	}
	if !s.canHide(window, goos) {
		unavailable()
		return
	}
	if !s.explained {
		restore := "Use the system tray to show Manifold again."
		if goos == "darwin" {
			restore = "Use the Dock or the Manifold menu bar item to return."
		}
		choice := desktop.Ask(app.Context(), app, "Keep Manifold running?", "Closing this window stops the microphone. Scheduled tasks continue while your computer is awake. "+restore+" Quit Manifold to stop all work.", "Hide Manifold", "Quit Manifold", "Keep Open")
		switch choice {
		case "Quit Manifold":
			app.Quit()
			return
		case "Hide Manifold":
			s.explained = true
		default:
			return
		}
	}
	if s.quitting.Load() {
		return
	}
	generation := s.activation.Load()
	ctx, cancel := context.WithTimeout(app.Context(), 3*time.Second)
	defer cancel()
	if !prepareHide(ctx, app.Event) {
		if !s.quitting.Load() {
			app.Event.Emit(visibilityEvent, true)
			desktop.Ask(app.Context(), app, "Manifold will stay open", "The window did not confirm microphone shutdown. Try closing again or quit Manifold.", "OK")
		}
		return
	}
	if s.quitting.Load() {
		return
	}
	if !s.canHide(window, goos) {
		app.Event.Emit(visibilityEvent, true)
		unavailable()
		return
	}
	s.save(window)
	application.InvokeSync(func() {
		if s.quitting.Load() {
			return
		}
		if s.trayFailed.Load() || s.activation.Load() != generation {
			app.Event.Emit(visibilityEvent, true)
			return
		}
		window.Hide()
		s.record(signals.WindowHidden{})
	})
}

type hideEvents interface {
	On(string, func(*application.CustomEvent)) func()
	Emit(string, ...any) bool
}

// A hidden webview can be suspended before it processes a final event. Wait
// for this window to stop capture while still visible and responsive.
func prepareHide(ctx context.Context, events hideEvents) bool {
	ticket := rand.Text()
	ready := make(chan struct{}, 1)
	off := events.On("manifold:hide-ready", func(event *application.CustomEvent) {
		if event.Sender == desktop.MainWindow && event.Data == ticket {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
	})
	defer off()
	if events.Emit(visibilityEvent, ticket) {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case <-ready:
		return ctx.Err() == nil
	}
}

// powerHook updates grants and schedule state before notifying the optional
// WebView. The notification only invalidates in-flight UI timings.
func powerHook(sleeping bool, setSleeping func(bool), emit desktop.EventEmitter) func(*application.ApplicationEvent) {
	return func(*application.ApplicationEvent) {
		setSleeping(sleeping)
		emit("manifold:system-sleeping", sleeping)
	}
}
