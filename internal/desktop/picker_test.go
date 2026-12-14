package desktop

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func TestAbandonedActionsNeverOpenPickers(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	picker := func() (string, error) { t.Error("opened a picker after cancellation"); return "", nil }
	b := Backups{save: picker, choose: picker, folder: picker}
	for _, action := range []func(context.Context) (bool, error){b.Backup, b.Restore, b.Rollback, b.ChooseWorkspace} {
		ok, err := action(ctx)
		require.False(t, ok)
		require.ErrorIs(t, err, context.Canceled)
	}
	s := StorageCheck{choose: picker, profile: picker}
	_, err := s.CheckCopy(ctx)
	require.ErrorIs(t, err, context.Canceled)
	_, err = s.CheckProfile(ctx)
	require.ErrorIs(t, err, context.Canceled)
	m := ProjectMounts{selectDirectory: picker}
	_, err = m.SelectAndMountProject(ctx)
	require.ErrorIs(t, err, context.Canceled)
	d := Diagnostics{preview: "reviewed", saveAs: picker}
	_, err = d.Save(ctx, "reviewed")
	require.ErrorIs(t, err, context.Canceled)
}

func TestPickerCancellationDuringSelection(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	picker := func() (string, error) { cancel(); return "unused", nil }
	check := StorageCheck{choose: picker}
	result, err := check.CheckCopy(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, result)
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	b := Backups{save: picker}
	ok, err := b.Backup(ctx)
	require.False(t, ok)
	require.ErrorIs(t, err, context.Canceled)
}

type dropWindow struct {
	application.Window
	kind    events.WindowEventType
	handler func(*application.WindowEvent)
}

func (w *dropWindow) OnWindowEvent(kind events.WindowEventType, handler func(*application.WindowEvent)) func() {
	w.kind, w.handler = kind, handler
	return func() {}
}

func TestDesktopNativeRegistration(t *testing.T) {
	window := &dropWindow{}
	MountDroppedFolders(t.Context(), window, &ProjectMounts{})
	require.Equal(t, events.Common.WindowFilesDropped, window.kind)
	require.NotNil(t, window.handler)
	notifications := NewDesktopNotifications(nil, nil)
	status, err := notifications.AuthorizationStatus()
	require.NoError(t, err)
	require.Equal(t, "unavailable", status)
}

func TestFileActionsWithoutHostDontAccessDisk(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	_, err := NewBackups(nil).Backup(ctx)
	require.ErrorIs(t, err, errBackup)
	_, err = NewMCPPrograms(nil).Choose(ctx)
	require.ErrorContains(t, err, "picker")
	_, err = NewFlowTemplates(nil).Import(ctx)
	require.ErrorIs(t, err, errTemplate)
	_, err = NewStorageCheck(nil, nil).CheckCopy(ctx)
	require.ErrorIs(t, err, context.Canceled)
	_, err = NewPlaygroundExports(nil).Save(ctx, "report.json", "{}")
	require.Error(t, err)
	diagnostics := NewDiagnostics(nil, nil)
	diagnostics.preview = "reviewed"
	_, err = diagnostics.Save(ctx, "reviewed")
	require.ErrorIs(t, err, errSave)
	_, err = selectFolder(nil, "Choose folder")
	require.ErrorIs(t, err, context.Canceled)
}
