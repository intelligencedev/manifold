package desktop

import (
	"context"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// MainWindow names the only application window. Dialogs attach to it.
const MainWindow = "main"

// dialogCancelled is the text of the unexported error that the Windows file
// dialog returns when the user closes it without choosing anything. macOS
// reports the same choice as an empty selection.
const dialogCancelled = "cancelled by user"

func selectFolder(app *application.App, title string) (string, error) {
	dialog := app.Dialog.OpenFile().
		SetTitle(title).
		SetMessage(title).
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(true).
		ResolvesAliases(true)
	if window, ok := app.Window.GetByName(MainWindow); ok {
		dialog.AttachToWindow(window)
	}
	path, err := dialog.PromptForSingleSelection()
	if isDialogCancelled(err) {
		return "", nil
	}
	return path, err
}

func selectFiles(app *application.App, title string, filters []application.FileFilter) ([]string, error) {
	dialog := app.Dialog.OpenFile().
		SetTitle(title).
		SetMessage(title).
		CanChooseFiles(true).
		CanCreateDirectories(false).
		ResolvesAliases(true)
	for _, filter := range filters {
		dialog.AddFilter(filter.DisplayName, filter.Pattern)
	}
	if window, ok := app.Window.GetByName(MainWindow); ok {
		dialog.AttachToWindow(window)
	}
	paths, err := dialog.PromptForMultipleSelection()
	if isDialogCancelled(err) {
		return nil, nil
	}
	return paths, err
}

func isDialogCancelled(err error) bool {
	return err != nil && err.Error() == dialogCancelled
}

// confirm asks the user to approve action. Cancel is the default, and an
// abandoned call counts as Cancel.
func confirm(ctx context.Context, app *application.App, title, message, action string) bool {
	approved := make(chan bool, 1)
	dialog := app.Dialog.Question().SetTitle(title).SetMessage(message)
	dialog.AddButton(action).OnClick(func() { approved <- true })
	dialog.AddButton("Cancel").SetAsDefault().SetAsCancel().OnClick(func() { approved <- false })
	if window, ok := app.Window.GetByName(MainWindow); ok {
		dialog.AttachToWindow(window)
	}
	dialog.Show()
	if runtime.GOOS == "windows" {
		// Show returns after the dialog closes. Closing it without a button
		// press runs no callback.
		select {
		case ok := <-approved:
			return ok
		default:
			return false
		}
	}
	select {
	case ok := <-approved:
		return ok
	case <-ctx.Done():
		return false
	}
}
