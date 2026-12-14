package observability

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

func TestEventsStableCursorAndRedaction(t *testing.T) {
	t.Parallel()
	r := makeRecorder()
	h, err := openHistory(t.Context(), t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	r.history.Store(h)
	now := time.Now().UTC().Add(-time.Second)
	batch := []logRecord{historyFixture(t, now), historyFixture(t, now), historyFixture(t, now)}
	require.NoError(t, h.write(t.Context(), now, batch))
	query := EventQuery{Window: "1h", Limit: 2, Run: batch[0].Run}
	page, err := r.Events(t.Context(), query)
	require.NoError(t, err)
	require.Len(t, page.Events, 2)
	require.NotEmpty(t, page.Next)
	query.Cursor = page.Next
	last, err := r.Events(t.Context(), query)
	require.NoError(t, err)
	require.Len(t, last.Events, 1)
	require.Empty(t, last.Next)
	seen := map[string]bool{}
	for _, raw := range append(page.Events, last.Events...) {
		var rec logRecord
		require.NoError(t, json.Unmarshal(raw, &rec))
		require.False(t, seen[rec.EventID])
		seen[rec.EventID] = true
		require.NotEmpty(t, rec.Trace)
		require.NotContains(t, string(raw), "private-")
	}
	query.Cursor = "bad"
	_, err = r.Events(t.Context(), query)
	require.ErrorIs(t, err, ErrQuery)
	query.Cursor = ""
	query.Kind = signals.NameRunEnded
	empty, err := r.Events(t.Context(), query)
	require.NoError(t, err)
	require.Empty(t, empty.Events)
	query.Limit = 101
	_, err = r.Events(t.Context(), query)
	require.ErrorIs(t, err, ErrQuery)
}

func TestEventsMemoryFallback(t *testing.T) {
	t.Parallel()
	r := makeRecorder()
	r.persist(nil, []logRecord{historyFixture(t, time.Now().UTC())})
	page, err := r.Events(t.Context(), EventQuery{Window: "24h", Limit: 5})
	require.NoError(t, err)
	require.True(t, page.Partial)
	require.Len(t, page.Events, 1)
}
