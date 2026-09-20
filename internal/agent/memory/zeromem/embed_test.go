package zeromem

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type boundedEmbedder struct {
	maxBytes int
	calls    int
}

type blockingEmbedder struct {
	once    sync.Once
	started chan struct{}
	release chan struct{}
}

func (e *blockingEmbedder) ID() string { return "blocking" }

func (e *blockingEmbedder) Dim() int { return 2 }

func (e *blockingEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	e.once.Do(func() {
		close(e.started)
		select {
		case <-e.release:
		case <-ctx.Done():
		}
	})
	vectors := make([][]float32, len(texts))
	for i := range texts {
		vectors[i] = []float32{1, 0}
	}
	return vectors, ctx.Err()
}

func (e *boundedEmbedder) ID() string { return "bounded" }

func (e *boundedEmbedder) Dim() int { return 2 }

func (e *boundedEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	e.calls++
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		if len(text) > e.maxBytes {
			return nil, fmt.Errorf("input is %d bytes; limit is %d", len(text), e.maxBytes)
		}
		vectors[i] = []float32{1, 1}
	}
	return vectors, nil
}

func TestIngestTurnChunksOversizedEmbeddingInput(t *testing.T) {
	t.Parallel()
	embedder := &boundedEmbedder{maxBytes: maxEmbeddingChunkBytes}
	index := NewIndex(DefaultConfig(), embedder, nil)
	text := strings.Repeat("A long remembered sentence. ", 1200)

	require.NoError(t, index.IngestTurn(context.Background(), "long-1", "session-1", "assistant", text, 1))
	require.Greater(t, embedder.calls, 1)
	require.Equal(t, 1, index.Stats().Turns)
}

func TestSplitEmbeddingTextPreservesUTF8AndByteLimit(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("Jalapeño 🌶️ memory ", 1000)
	chunks := splitEmbeddingText(text, 128)
	require.Greater(t, len(chunks), 1)
	for _, chunk := range chunks {
		require.LessOrEqual(t, len(chunk), 128)
		require.True(t, strings.ToValidUTF8(chunk, "") == chunk)
	}
}

func TestIngestTurnDoesNotHoldIndexLockDuringEmbedding(t *testing.T) {
	t.Parallel()
	embedder := &blockingEmbedder{started: make(chan struct{}), release: make(chan struct{})}
	index := NewIndex(DefaultConfig(), embedder, nil)
	ingestDone := make(chan error, 1)
	go func() {
		ingestDone <- index.IngestTurn(context.Background(), "m1", "s1", "user", "Jax likes fetching sticks.", 1)
	}()

	select {
	case <-embedder.started:
	case <-time.After(time.Second):
		t.Fatal("embedding did not start")
	}
	statsDone := make(chan Stats, 1)
	go func() { statsDone <- index.Stats() }()
	select {
	case stats := <-statsDone:
		require.Zero(t, stats.Turns)
	case <-time.After(100 * time.Millisecond):
		t.Fatal("index read blocked while remote embedding was in progress")
	}
	close(embedder.release)
	require.NoError(t, <-ingestDone)
}
