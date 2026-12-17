package browser

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/persistence/sqlite"
)

func TestNewRejectsIncompleteDependencies(t *testing.T) {
	t.Parallel()
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "svc.sqlite")})
	require.NoError(t, err)
	defer db.Close()
	key := bytes.Repeat([]byte{1}, 32)
	f := &fake{ids: map[string]bool{}, receipts: map[string]bool{}}
	for name, call := range map[string]func() (*Service, error){
		"no database": func() (*Service, error) { return New(t.Context(), nil, f, key) },
		"no driver":   func() (*Service, error) { return New(t.Context(), db, nil, key) },
		"short key":   func() (*Service, error) { return New(t.Context(), db, f, key[:16]) },
	} {
		svc, err := call()
		assert.ErrorIs(t, err, Invalid, name)
		assert.Nil(t, svc, name)
	}
	require.NoError(t, db.Close())
	_, err = New(t.Context(), db, f, key)
	assert.Error(t, err, "a closed database cannot hold the schema")
}

func TestApproveRequiresTheDisplayedWrite(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	fill := Command{Action: "fill", Document: "doc", Ref: "r1", Values: []string{"Paris"}}
	readOnly := l.bind(Scope{1, "chat", "temporary", "run-2", "orchestrator"}, false)
	tests := []struct {
		name      string
		b         Binding
		c         Command
		displayed string
		err       error
	}{
		{"read-only binding", readOnly, fill, readOnly.Digest(fill), Denied},
		{"not a write", l.b, Command{Action: "observe"}, l.b.Digest(Command{Action: "observe"}), Denied},
		{"invalid write", l.b, Command{Action: "fill", Document: "doc", Ref: "r1"}, l.b.Digest(Command{Action: "fill", Document: "doc", Ref: "r1"}), Denied},
		{"different text was shown", l.b, fill, l.b.Digest(Command{Action: "fill", Document: "doc", Ref: "r1", Values: []string{"Rome"}}), Denied},
		{"unknown binding", Binding{ID: "forged"}, fill, "", Stale},
		{"displayed write", l.b, fill, l.b.Digest(fill), nil},
	}
	for _, tc := range tests {
		assert.ErrorIs(t, l.svc.Approve(l.ctx, tc.b, tc.c, tc.displayed), tc.err, tc.name)
	}

	// An expired binding row cannot be approved even while the lease lives.
	l.svc.now = func() time.Time { return time.Now().Add(59 * time.Minute) }
	_, err := l.db.ExecContext(l.ctx, `UPDATE browser_bindings SET expires=0 WHERE id=?`, l.b.ID)
	require.NoError(t, err)
	assert.ErrorIs(t, l.svc.Approve(l.ctx, l.b, fill, l.b.Digest(fill)), Stale)

	// Cancellation reaches the database call.
	ctx, cancel := context.WithCancel(l.ctx)
	cancel()
	assert.ErrorIs(t, l.svc.Approve(ctx, l.b, fill, l.b.Digest(fill)), context.Canceled)
}
