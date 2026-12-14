package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
)

// scriptedUser presses the given buttons in order and records every dialog.
type scriptedUser struct {
	t       *testing.T
	presses []string
	shown   []string
}

func (u *scriptedUser) ask(title, message string, buttons ...string) string {
	u.shown = append(u.shown, title+": "+message)
	require.NotEmpty(u.t, u.presses, "an unexpected dialog: %s", title)
	press := u.presses[0]
	u.presses = u.presses[1:]
	if press != "" {
		require.Contains(u.t, buttons, press, title)
	}
	return press
}

type fakeStorage struct {
	profile, selected *sqlite.Inspection
	err               error
	saved             string
	saveErr           error
	calls             []string
}

func (f *fakeStorage) CheckProfile(context.Context) (*sqlite.Inspection, error) {
	f.calls = append(f.calls, "profile")
	return f.profile, f.err
}

func (f *fakeStorage) CheckCopy(context.Context) (*sqlite.Inspection, error) {
	f.calls = append(f.calls, "copy")
	return f.selected, f.err
}

func (f *fakeStorage) SaveReport() (string, error) {
	f.calls = append(f.calls, "save")
	return f.saved, f.saveErr
}

func TestRecovery(t *testing.T) {
	t.Parallel()
	damaged := &sqlite.Inspection{State: sqlite.StateDamaged, Path: "/home/manifold.db", Detail: "SQLite reports damage: page 2"}
	healthy := &sqlite.Inspection{State: sqlite.StateOK, Path: "/backup/manifold.db", SizeBytes: 3 << 20, Tables: 40, JournalMode: "wal"}
	tests := []struct {
		name    string
		presses []string
		storage fakeStorage
		logErr  error
		calls   []string
		shown   []string // a fragment of each dialog, in order
	}{
		{name: "quit at once", presses: []string{quitButton}, shown: []string{"could not start: The database is unreachable."}},
		{name: "closing the dialog quits", presses: []string{""}, shown: []string{"could not start"}},
		{
			name:    "check, save, check a copy",
			presses: []string{checkStorageButton, saveReportButton, backButton, checkCopyButton, backButton, quitButton},
			storage: fakeStorage{profile: damaged, selected: healthy, saved: "/reports/r.json"},
			calls:   []string{"profile", "save", "copy"},
			shown:   []string{"could not start", "is damaged", "Report saved: /reports/r.json", "is damaged", "readable. Text search and vector search passed", "could not start"},
		},
		{
			name:    "no copy chosen",
			presses: []string{checkStorageButton, checkCopyButton, quitButton},
			storage: fakeStorage{profile: damaged},
			calls:   []string{"profile", "copy"},
			shown:   []string{"could not start", "is damaged", "could not start"},
		},
		{
			name:    "saving cancelled or failed",
			presses: []string{checkStorageButton, saveReportButton, backButton, backButton, quitButton},
			storage: fakeStorage{profile: damaged, saveErr: errors.New("disk full")},
			calls:   []string{"profile", "save"},
			shown:   []string{"could not start", "is damaged", "could not be saved: disk full", "is damaged", "could not start"},
		},
		{
			name:    "check fails",
			presses: []string{checkStorageButton, backButton, quitButton},
			storage: fakeStorage{err: errors.New("no home folder")},
			calls:   []string{"profile"},
			shown:   []string{"could not start", "could not be checked: no home folder", "could not start"},
		},
		{
			name:    "log cannot be shown",
			presses: []string{showLogButton, backButton, showLogButton, backButton, quitButton},
			logErr:  errors.New("no file manager"),
			shown:   []string{"could not start", "no file manager", "could not start", "no file manager", "could not start"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			user := &scriptedUser{t: t, presses: test.presses}
			storage := test.storage
			r := recovery{ask: user.ask, storage: &storage, showLog: func() error { return test.logErr }}

			r.run(t.Context(), errors.New("the database is unreachable"))

			assert.Empty(t, user.presses, "every scripted press is used")
			assert.Equal(t, test.calls, storage.calls)
			require.Len(t, user.shown, len(test.shown), strings.Join(user.shown, "\n"))
			for i, fragment := range test.shown {
				assert.Contains(t, user.shown[i], fragment)
			}
		})
	}
}

func TestRecoveryEndsWithItsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	user := &scriptedUser{t: t, presses: []string{checkStorageButton}}
	storage := &fakeStorage{}
	storage.err = errors.New("stopped")
	r := recovery{
		ask: func(title, message string, buttons ...string) string {
			if len(user.presses) == 0 {
				cancel() // The app is quitting: the dialog closes by itself.
				return ""
			}
			return user.ask(title, message, buttons...)
		},
		storage: storage,
	}
	r.run(ctx, errors.New("cause"))
	assert.Equal(t, []string{"profile"}, storage.calls)
}

func TestStartupMessage(t *testing.T) {
	t.Parallel()
	refused := fmt.Errorf("agentd: init databases: %w", &databases.LegacyStorageError{Families: []string{"conversations"}})
	message := startupMessage(refused)
	assert.True(t, strings.HasPrefix(message, "Migration required."), message)
	assert.Contains(t, message, "external database settings for conversations")
	assert.NotContains(t, message, "agentd")
	assert.Contains(t, message, "only inspects local files")

	assert.True(t, strings.HasPrefix(startupMessage(errors.New("listen: address in use")), "Listen: address in use.\n\n"))
}

func TestDescribeStorage(t *testing.T) {
	t.Parallel()
	path := "/home/manifold.db"
	tests := map[sqlite.State]string{
		sqlite.StateOK:           "readable. Text search and vector search passed.\n\n/home/manifold.db\n1.5 KB, 3 tables, wal journal.",
		sqlite.StateMissing:      "no database at\n/home/manifold.db",
		sqlite.StateLocked:       "Another program is using",
		sqlite.StateIncompatible: "This is not a SQLite database.",
		sqlite.StateDamaged:      "changed nothing",
		sqlite.StateTimeout:      "took too long",
		sqlite.StateFailed:       "could not finish.\n\nThis is not a SQLite database.",
	}
	for state, want := range tests {
		text := describeStorage(&sqlite.Inspection{
			State: state, Path: path, Detail: "this is not a SQLite database", SizeBytes: 1536, Tables: 3, JournalMode: "wal",
		})
		assert.Contains(t, text, want, state)
		assert.Contains(t, text, path, state)
	}
	assert.Equal(t, "12 bytes", formatSize(12))
	assert.Equal(t, "2.0 MB", formatSize(2<<20))
	assert.Equal(t, "1.5 GB", formatSize(3<<29))
}

func TestRecoveryWithoutProvider(t *testing.T) {
	user := &scriptedUser{t: t, presses: []string{"Recover Data…", "Restore Backup…", backButton, "Recover Data…", "Use Previous Database", quitButton}}
	r := recovery{ask: user.ask, restore: func(context.Context) (bool, error) { return false, errors.New("private-marker") }, rollback: func(context.Context) (bool, error) { return true, nil }}
	r.run(t.Context(), errors.New("storage unavailable"))
	require.Empty(t, user.presses)
	require.NotContains(t, strings.Join(user.shown, " "), "private-marker")
	require.Contains(t, user.shown[len(user.shown)-1], "Reopen")
}
