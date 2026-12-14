package main

import (
	"errors"
	"testing"

	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/require"
)

func TestSelectEmptyLocalProfile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                 string
		clicks               []string
		cause, errorOnCreate error
		creates              int
	}{
		{"external cancel", []string{"Create Local Profile", "Back", "Quit"}, &databases.LegacyStorageError{Families: []string{"embeddings"}}, nil, 0},
		{"external confirm", []string{"Create Local Profile", "Create and Quit", "Quit"}, &databases.LegacyStorageError{Families: []string{"conversations"}}, nil, 1},
		{"accept", []string{"Create Local Profile", "Create and Quit", "Quit"}, sqlite.ErrSharedProfile, nil, 1},
		{"cancel", []string{"Create Local Profile", "Back", "Quit"}, sqlite.ErrSharedProfile, nil, 0},
		{"unavailable", []string{"Create Local Profile", "Create and Quit", "Back", "Quit"}, sqlite.ErrSharedProfile, errors.New("private path"), 1},
		{"other error", []string{"Quit"}, errors.New("db unavailable"), nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := &scriptedUser{t: t, presses: tc.clicks}
			count := 0
			r := recovery{ask: user.ask, createLocal: func() error { count++; return tc.errorOnCreate }}
			r.run(t.Context(), tc.cause)
			require.Empty(t, user.presses)
			require.Equal(t, tc.creates, count)
			for _, message := range user.shown {
				require.NotContains(t, message, "private path")
			}
		})
	}
}
