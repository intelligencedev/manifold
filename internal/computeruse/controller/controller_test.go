package controller

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	cu "manifold/internal/computeruse"
	"manifold/internal/computeruse/provider"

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

func TestRunChatAllowsOmniVisionOverrideWhileGuardingChatModel(t *testing.T) {
	lookup := func(_ context.Context, chat string, _ bool) (Routes, error) {
		return Routes{
			Project:   "proj",
			ChatModel: "orchestrator-model",
			Vision: provider.OpenAICompat{
				BaseURL:      "ws://192.168.1.7:19095/backend",
				DefaultModel: "MiniCPM-o (llama.cpp-omni)",
			},
		}, nil
	}
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), true, lookup, nil)
	require.NoError(t, err)
	t.Cleanup(d.Close)

	// 1. Mismatched chat model is still refused.
	_, err = d.RunChat(t.Context(), "chat", "different-chat-model", "Calculator: compute 1 + 1", d.Stops())
	require.ErrorContains(t, err, "active chat model changed or unavailable")

	// 2. Matching chat model passes both the chat-model check and ws:// displayRoute check
	// (fails later with errDesktop only because EnableStop was not called in this unit test).
	_, err = d.RunChat(t.Context(), "chat", "orchestrator-model", "Calculator: compute 1 + 1", d.Stops())
	require.ErrorIs(t, err, errDesktop)
}
