package main

import (
	"context"
	"log"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"manifold/internal/desktop"
)

const (
	navigateEvent          = "manifold:navigate"
	toggleSidebarEvent     = "manifold:toggle-sidebar"
	commandPaletteEvent    = "manifold:command-palette"
	mcpOAuthCompletedEvent = "manifold:mcp-oauth-completed"
)

type nativeShell struct {
	mu    sync.RWMutex
	ctx   context.Context
	store *desktop.WindowStateStore
	state desktop.WindowState
}

func newNativeShell(store *desktop.WindowStateStore, state desktop.WindowState) *nativeShell {
	return &nativeShell{store: store, state: state}
}

func (s *nativeShell) startup(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	state := s.state
	s.mu.Unlock()

	// macOS creates the initial window from a content rectangle, while the
	// runtime getter returns the full frame. Reapplying the saved frame here
	// prevents the title-bar height from accumulating across launches.
	runtime.WindowSetSize(ctx, state.Width, state.Height)
	if state.Positioned {
		runtime.WindowSetPosition(ctx, state.X, state.Y)
	}
	if state.Maximised {
		runtime.WindowMaximise(ctx)
	}
}

func (s *nativeShell) beforeClose(ctx context.Context) bool {
	s.mu.Lock()
	state := s.state
	state.Maximised = runtime.WindowIsMaximised(ctx)
	if !state.Maximised {
		state.X, state.Y = runtime.WindowGetPosition(ctx)
		state.Width, state.Height = runtime.WindowGetSize(ctx)
		state.Positioned = true
	}
	s.state = state
	store := s.store
	s.mu.Unlock()

	if store != nil {
		if err := store.Save(state); err != nil {
			log.Printf("save desktop window state: %v", err)
		}
	}
	return false
}

func (s *nativeShell) activate() {
	ctx := s.context()
	if ctx == nil {
		return
	}
	runtime.Show(ctx)
	runtime.WindowShow(ctx)
	runtime.WindowUnminimise(ctx)
}

func (s *nativeShell) applicationMenu() *menu.Menu {
	applicationMenu := menu.NewMenuFromItems(menu.AppMenu(), menu.EditMenu())

	viewMenu := applicationMenu.AddSubmenu("View")
	viewMenu.AddText("Command Palette…", keys.CmdOrCtrl("k"), func(*menu.CallbackData) {
		s.emit(commandPaletteEvent)
	})
	viewMenu.AddText("Toggle Sidebar", keys.Combo("s", keys.CmdOrCtrlKey, keys.OptionOrAltKey), func(*menu.CallbackData) {
		s.emit(toggleSidebarEvent)
	})

	goMenu := applicationMenu.AddSubmenu("Go")
	goMenu.AddText("Chat", keys.CmdOrCtrl("1"), func(*menu.CallbackData) {
		s.emit(navigateEvent, "/chat")
	})
	goMenu.AddText("Projects", keys.CmdOrCtrl("2"), func(*menu.CallbackData) {
		s.emit(navigateEvent, "/projects")
	})
	goMenu.AddText("Specialists", keys.CmdOrCtrl("3"), func(*menu.CallbackData) {
		s.emit(navigateEvent, "/specialists")
	})
	goMenu.AddText("Pulse", keys.CmdOrCtrl("4"), func(*menu.CallbackData) {
		s.emit(navigateEvent, "/pulse")
	})
	goMenu.AddSeparator()
	goMenu.AddText("Settings…", keys.CmdOrCtrl(","), func(*menu.CallbackData) {
		s.emit(navigateEvent, "/settings")
	})

	applicationMenu.Append(menu.WindowMenu())
	return applicationMenu
}

func (s *nativeShell) emit(eventName string, data ...interface{}) {
	ctx := s.context()
	if ctx != nil {
		runtime.EventsEmit(ctx, eventName, data...)
	}
}

func (s *nativeShell) context() context.Context {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ctx
}
