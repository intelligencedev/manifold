package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"manifold/internal/desktop"
	"manifold/internal/profile"
)

// createApp creates the process-wide Wails app that menus need for their
// names. It is never run.
var createApp = sync.OnceFunc(func() { application.New(application.Options{Name: appName}) })

func TestApplicationMenuContainsNativeCommands(t *testing.T) {
	t.Parallel()
	createApp()
	menu := applicationMenu(func(string, ...any) bool { return false })

	tests := []struct {
		menu        string
		label       string
		accelerator string
	}{
		{menu: "View", label: "Command Palette…", accelerator: "CmdOrCtrl+K"},
		{menu: "View", label: "Toggle Sidebar", accelerator: "CmdOrCtrl+OptionOrAlt+S"},
		{menu: "Go", label: "Chat", accelerator: "CmdOrCtrl+1"},
		{menu: "Go", label: "Projects", accelerator: "CmdOrCtrl+2"},
		{menu: "Go", label: "Specialists", accelerator: "CmdOrCtrl+3"},
		{menu: "Go", label: "Pulse", accelerator: "CmdOrCtrl+4"},
		{menu: "Go", label: "Settings…", accelerator: "CmdOrCtrl+,"},
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			parent := menu.FindByLabel(tt.menu)
			require.NotNil(t, parent)
			item := parent.GetSubmenu().FindByLabel(tt.label)
			require.NotNil(t, item)
			want := application.NewMenuItem("").SetAccelerator(tt.accelerator).GetAccelerator()
			require.NotEmpty(t, want, "accelerator must parse")
			assert.Equal(t, want, item.GetAccelerator())
		})
	}
	for _, label := range []string{"Edit", "Window"} {
		assert.NotNil(t, menu.FindByLabel(label), label)
	}
}

func TestWindowOptions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		goos       string
		url        string
		microphone application.Permission
	}{
		{goos: "darwin", url: "wails://wails/", microphone: application.PermissionAllow},
		{goos: "windows", url: "http://wails.localhost/", microphone: application.PermissionDefault},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			t.Parallel()
			options := windowOptions(tt.goos, desktop.DefaultWindowState())
			assert.Equal(t, desktop.MainWindow, options.Name)
			assert.Equal(t, tt.url, options.URL)
			assert.Equal(t, tt.microphone, options.Permissions[application.PermissionMicrophone])
			assert.Equal(t, application.PermissionDeny, options.Permissions[application.PermissionCamera])
			assert.True(t, options.EnableFileDrop)
			assert.Equal(t, desktop.MinimumWindowWidth, options.MinWidth)
		})
	}
}

func TestNativeShellWithoutWindow(t *testing.T) {
	t.Parallel()
	shell := newNativeShell(nil, desktop.DefaultWindowState())
	shell.activate()
	shell.close()
}

func TestHostStopRefusesHandOverOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lock, err := profile.Claim(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, lock.Release()) })
	require.NoError(t, lock.MarkReady())
	_, err = profile.Claim(t.Context(), dir)
	require.ErrorIs(t, err, profile.ErrRunning)

	h := &host{lock: lock, shell: newNativeShell(nil, desktop.DefaultWindowState())}
	h.stop()
	h.stop()

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err = profile.Claim(ctx, dir)
	require.ErrorIs(t, err, profile.ErrBusy)
}

func TestHostServesOnlyTheAppOrigin(t *testing.T) {
	t.Parallel()
	h := &host{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})}
	assets := h.options().Assets
	handler := assets.Middleware(assets.Handler)
	for origin, want := range map[string]int{"": http.StatusNoContent, "https://example.com": http.StatusForbidden} {
		request := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		assert.Equal(t, want, response.Code, origin)
	}
}
