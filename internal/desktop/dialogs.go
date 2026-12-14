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

// A closed Windows picker returns an error. macOS returns an empty
// selection. Neither outcome is a request to open or replace a file.
func selection(path string, err error) (string, error) {
	if isDialogCancelled(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return path, nil
}

func saveFile(app *application.App, title, name string) (string, error) {
	if app == nil {
		return "", context.Canceled
	}
	dialog := app.Dialog.SaveFile().SetMessage(title).SetFilename(name)
	if window, ok := app.Window.GetByName(MainWindow); ok {
		dialog.AttachToWindow(window)
	}
	return selection(dialog.PromptForSingleSelection())
}

func openDialog(app *application.App, title string, folder bool, filters []application.FileFilter) *application.OpenFileDialogStruct {
	dialog := app.Dialog.OpenFile().SetTitle(title).SetMessage(title).
		CanChooseFiles(!folder).CanChooseDirectories(folder).CanCreateDirectories(folder).ResolvesAliases(true)
	for _, filter := range filters {
		dialog.AddFilter(filter.DisplayName, filter.Pattern)
	}
	if window, ok := app.Window.GetByName(MainWindow); ok {
		dialog.AttachToWindow(window)
	}
	return dialog
}

func selectFolder(app *application.App, title string) (string, error) {
	if app == nil {
		return "", context.Canceled
	}
	return selection(openDialog(app, title, true, nil).PromptForSingleSelection())
}

func selectFile(app *application.App, title string, filters ...application.FileFilter) (string, error) {
	if app == nil {
		return "", context.Canceled
	}
	return selection(openDialog(app, title, false, filters).PromptForSingleSelection())
}

func selectFiles(app *application.App, title string, filters []application.FileFilter) ([]string, error) {
	if app == nil {
		return nil, context.Canceled
	}
	paths, err := openDialog(app, title, false, filters).PromptForMultipleSelection()
	if isDialogCancelled(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return paths, nil
}

func isDialogCancelled(err error) bool {
	return err != nil && err.Error() == dialogCancelled
}

// confirm asks the user to approve action. Cancel is the default, and an
// abandoned call counts as Cancel.
func confirm(ctx context.Context, app *application.App, title, message, action string) bool {
	return Ask(ctx, app, title, message, action, "Cancel") == action
}

// Ask shows a question with one button per label and returns the label of the
// button pressed. The last label is the default and the one Escape presses. It
// returns "" when the dialog closes without a button or ctx ends first.
func Ask(ctx context.Context, app *application.App, title, message string, labels ...string) string {
	if ctx.Err() != nil || app == nil || len(labels) == 0 {
		return ""
	}
	pressed := make(chan string, 1)
	dialog := app.Dialog.Question().SetTitle(title).SetMessage(message)
	for i, label := range labels {
		button := dialog.AddButton(label).OnClick(func() { pressed <- label })
		if i == len(labels)-1 {
			button.SetAsDefault().SetAsCancel()
		}
	}
	if window, ok := app.Window.GetByName(MainWindow); ok {
		dialog.AttachToWindow(window)
	}
	dialog.Show()
	if runtime.GOOS == "windows" {
		// Show returns after the dialog closes. Closing it without a button
		// press runs no callback.
		select {
		case label := <-pressed:
			if ctx.Err() != nil {
				return ""
			}
			return label
		default:
			return ""
		}
	}
	select {
	case label := <-pressed:
		if ctx.Err() != nil {
			return ""
		}
		return label
	case <-ctx.Done():
		return ""
	}
}

// ChooseLegacySettings keeps the selected file local to the native host. A
// cancelled dialog leaves the current preview intact.
func ChooseLegacySettings(app *application.App) (string, error) {
	return selectFile(app, "Choose earlier Manifold settings", application.FileFilter{DisplayName: "Manifold settings", Pattern: "*.yaml;*.yml"})
}
