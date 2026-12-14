package agentd

import (
	"context"
	"fmt"
	"testing"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/config"
	"manifold/internal/judgment"
	persist "manifold/internal/persistence"

	"github.com/stretchr/testify/require"
)

type pausedIndexChat struct {
	persist.ChatStore
	started chan struct{}
	stopped chan struct{}
	release chan struct{}
}

func (c *pausedIndexChat) ListSessionsByKind(ctx context.Context, _ *int64, _ string) ([]persist.ChatSession, error) {
	close(c.started)
	defer close(c.stopped)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.release:
		return nil, nil
	}
}

func TestZeroMemAppCloseJoinsSync(t *testing.T) {
	t.Parallel()
	chat := &pausedIndexChat{ChatStore: newPromptHandlerChatStore(), started: make(chan struct{}), stopped: make(chan struct{}), release: make(chan struct{})}
	defer close(chat.release)
	svc := newZeroMemService(chat, config.EmbeddingConfig{}, false)
	app := &app{zeroMemSvc: svc}
	done := svc.syncAsync(5)
	select {
	case <-chat.started:
	case <-time.After(3 * time.Second):
		t.Fatal("sync did not start")
	}
	require.True(t, done == svc.syncAsync(5))
	closed := make(chan struct{})
	go func() { app.close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown failed to cancel sync")
	}
	select {
	case <-chat.stopped:
	default:
		t.Fatal("app returned with a store read in flight")
	}
	select {
	case <-done:
	default:
		t.Fatal("sync completion not published")
	}
	select {
	case <-svc.syncAsync(5):
	default:
		t.Fatal("sync admitted after close")
	}
}

func BenchmarkZeroMemRefresh(b *testing.B) {
	chat := newPromptHandlerChatStore()
	ctx := b.Context()
	_, err := chat.EnsureSessionKind(ctx, nil, "demo", "Demo", persist.ChatSessionKindChat)
	require.NoError(b, err)
	for i := range 64 {
		row := persist.ChatMessage{ID: fmt.Sprint(i), Role: "user", Content: fmt.Sprintf("Project fact %d from marker group %d", i, i%3), ProjectID: "project", CreatedAt: time.Unix(int64(i+1), 0)}
		require.NoError(b, chat.AppendMessages(ctx, nil, "demo", []persist.ChatMessage{row}, "", ""))
	}
	svc := newZeroMemService(chat, config.EmbeddingConfig{}, false)
	svc.embedder = zeromem.NewHashEmbedder()
	require.NoError(b, svc.syncUser(ctx, 0))
	require.Equal(b, 64, svc.indexFor(0).Stats().Turns)
	b.ReportAllocs()
	for b.Loop() {
		if err := svc.syncUser(ctx, 0); err != nil {
			b.Fatal(err)
		}
	}
}

type pausedJudgment struct{ started, stopped chan struct{} }

func (p pausedJudgment) Evaluate(ctx context.Context, _ any, _ map[string]judgment.Question) (judgment.Response, error) {
	close(p.started)
	defer close(p.stopped)
	<-ctx.Done()
	return judgment.Response{}, ctx.Err()
}

func TestZeroMemCloseJoinsShadow(t *testing.T) {
	t.Parallel()
	svc := newZeroMemService(newPromptHandlerChatStore(), config.EmbeddingConfig{}, false)
	pause := pausedJudgment{make(chan struct{}), make(chan struct{})}
	svc.relevance = pause
	req := memory.ZeroMemRequest{Query: "sample"}
	ev := []zeromem.Evidence{{TurnID: "a", Text: "sample"}}
	got, err := svc.admitEvidence(t.Context(), req, ev, "shadow")
	require.NoError(t, err)
	require.Equal(t, ev, got)
	select {
	case <-pause.started:
	case <-time.After(2 * time.Second):
		t.Fatal("shadow did not start")
	}
	svc.close()
	select {
	case <-pause.stopped:
	default:
		t.Fatal("shadow outlived close")
	}
	_, err = svc.admitEvidence(t.Context(), req, ev, "shadow")
	require.NoError(t, err)
	require.Empty(t, svc.shadowSlot)
	svc.close()
}
