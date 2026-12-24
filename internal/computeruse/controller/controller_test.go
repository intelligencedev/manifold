package controller

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	cu "manifold/internal/computeruse"

	"github.com/stretchr/testify/require"
)

func fakeLookup(_ context.Context, chat string, _ bool) (Routes, error) {
	if chat != "chat" {
		return Routes{}, errDesktop
	}
	return Routes{Project: "project"}, nil
}

func testDesktop(t *testing.T, path string) *Desktop {
	t.Helper()
	d, e := Open(t.Context(), path, true, fakeLookup, nil)
	require.NoError(t, e)
	t.Cleanup(d.Close)
	return d
}

func TestLocalDecisionBoundToChatAndExpiry(t *testing.T) {
	d := testDesktop(t, filepath.Join(t.TempDir(), "test.db"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d.current = &operation{ctx: ctx, cancel: cancel, decision: make(chan bool, 1), grant: cu.Grant{SessionID: "chat"}}
	d.view = Status{Enabled: true, Active: true, Phase: "waiting", Chat: "chat", Approval: "challenge", Preview: "payload", Expires: time.Now().Add(-time.Second).UnixMilli()}
	require.Error(t, d.Decide("chat", "challenge", true))
	d.view.Expires = time.Now().Add(time.Minute).UnixMilli()
	require.Error(t, d.Decide("other", "challenge", true))
	require.Empty(t, d.Status(ctx, "other").Preview)
	require.Empty(t, d.Status(ctx, "other").Approval)
	require.Error(t, d.Decide("chat", "foreign", true))
	require.NoError(t, d.Decide("chat", "challenge", true))
	require.Error(t, d.Decide("chat", "challenge", true))
	require.True(t, <-d.current.decision)
	d.Stop()
	require.Error(t, ctx.Err())
	d.Stop()
}

func TestEnableStopReadyWithoutFixture(t *testing.T) {
	d := testDesktop(t, filepath.Join(t.TempDir(), "test.db"))
	require.False(t, d.Status(t.Context(), "chat").Ready)
	d.EnableStop()
	require.True(t, d.Status(t.Context(), "chat").Ready)
}

func TestOpenDisabledWithoutFileReturnsNil(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.db")
	d, err := Open(t.Context(), path, false, nil, nil)
	require.NoError(t, err)
	require.Nil(t, d)
	require.NoFileExists(t, path)
}
