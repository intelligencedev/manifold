package main

import (
	"context"
	"errors"
	"fmt"

	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
)

// Buttons of the recovery dialogs.
const (
	checkStorageButton = "Check Storage"
	checkCopyButton    = "Check a Copy…"
	saveReportButton   = "Save Report…"
	showLogButton      = "Show Log"
	backButton         = "Back"
	quitButton         = "Quit"
)

// storageChecker is the part of desktop.StorageCheck that recovery uses.
type storageChecker interface {
	CheckProfile(ctx context.Context) (*sqlite.Inspection, error)
	CheckCopy(ctx context.Context) (*sqlite.Inspection, error)
	SaveReport() (string, error)
}

// recovery is what the app offers when it cannot start: the reason, a check
// of its database and the log. It needs neither the backend nor a window.
type recovery struct {
	// ask shows a question and returns the button pressed, or "".
	ask     func(title, message string, buttons ...string) string
	storage storageChecker
	showLog func() error
}

// run talks to the user until they choose to quit.
func (r recovery) run(ctx context.Context, cause error) {
	message := startupMessage(cause)
	for ctx.Err() == nil {
		switch r.ask("Manifold could not start", message, checkStorageButton, showLogButton, quitButton) {
		case checkStorageButton:
			r.check(ctx, r.storage.CheckProfile)
		case showLogButton:
			if err := r.showLog(); err != nil {
				r.ask("The log could not be shown", err.Error(), backButton)
			}
		default:
			return
		}
	}
}

// startupMessage says why the app could not start. An error written for the
// user is shown without the internal steps that led to it.
func startupMessage(cause error) string {
	text := cause.Error()
	var legacy *databases.LegacyStorageError
	if errors.As(cause, &legacy) {
		text = legacy.Error()
	}
	return capitalize(text) + ".\n\nYou can check the database or read the log before you quit."
}

// check inspects a database and offers to save the report or check a copy.
func (r recovery) check(ctx context.Context, inspect func(context.Context) (*sqlite.Inspection, error)) {
	for ctx.Err() == nil {
		result, err := inspect(ctx)
		if err != nil {
			r.ask("Storage could not be checked", err.Error(), backButton)
			return
		}
		if result == nil {
			return // No copy was chosen.
		}
		for inspect = nil; inspect == nil; {
			switch r.ask("Storage check", describeStorage(result), saveReportButton, checkCopyButton, backButton) {
			case saveReportButton:
				if path, err := r.storage.SaveReport(); err != nil {
					r.ask("The report could not be saved", err.Error(), backButton)
				} else if path != "" {
					r.ask("Report saved", path, backButton)
				}
			case checkCopyButton:
				inspect = r.storage.CheckCopy
			default:
				return
			}
		}
	}
}

// describeStorage says what an inspection found and what to do about it.
func describeStorage(result *sqlite.Inspection) string {
	switch result.State {
	case sqlite.StateOK:
		return fmt.Sprintf("The database is readable and complete.\n\n%s\n%s, %d tables, %s journal.",
			result.Path, formatSize(result.SizeBytes), result.Tables, result.JournalMode)
	case sqlite.StateMissing:
		return fmt.Sprintf("There is no database at\n%s\n\nManifold creates one when it next starts normally.", result.Path)
	case sqlite.StateLocked:
		return fmt.Sprintf("Another program is using\n%s\n\nClose it and check again.", result.Path)
	case sqlite.StateIncompatible:
		return fmt.Sprintf("Manifold cannot use\n%s\n\n%s.", result.Path, capitalize(result.Detail))
	case sqlite.StateDamaged:
		return fmt.Sprintf("The database is damaged. The check changed nothing. Copy the file somewhere safe before you try anything else.\n\n%s\n\n%s.",
			result.Path, capitalize(result.Detail))
	case sqlite.StateTimeout:
		return fmt.Sprintf("The check of\n%s\ntook too long and was stopped.", result.Path)
	}
	return fmt.Sprintf("The check of\n%s\ncould not finish.\n\n%s.", result.Path, capitalize(result.Detail))
}

func capitalize(text string) string {
	if text == "" || text[0] < 'a' || text[0] > 'z' {
		return text
	}
	return string(text[0]-'a'+'A') + text[1:]
}

func formatSize(bytes int64) string {
	const unit = 1024
	switch {
	case bytes >= unit*unit*unit:
		return fmt.Sprintf("%.1f GB", float64(bytes)/(unit*unit*unit))
	case bytes >= unit*unit:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(unit*unit))
	case bytes >= unit:
		return fmt.Sprintf("%.1f KB", float64(bytes)/unit)
	}
	return fmt.Sprintf("%d bytes", bytes)
}
