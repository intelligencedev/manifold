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

func TestEventsByOutcome(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h, err := openHistory(ctx, t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	now := time.Now().UTC().Add(-time.Second)
	var batch []logRecord
	for _, result := range []signals.Outcome{signals.OutcomeFailed, signals.OutcomeSuccess, signals.OutcomeTimeout, signals.OutcomeFailed} {
		record, ok := signalRecord(signals.WithCorrelation(ctx, signals.Correlation{RunID: signals.NewID("run"), Operation: signals.OperationChat}), signals.RunEnded{Mode: signals.ModeStreamed, Outcome: result})
		require.True(t, ok)
		record.Time = now
		batch = append(batch, record)
	}
	require.NoError(t, h.write(ctx, now, batch))
	for _, memory := range []bool{true, false} {
		r := makeRecorder()
		if memory {
			r.recent = batch
		} else {
			r.history.Store(h)
		}
		q := EventQuery{Window: "1h", Kind: signals.NameRunEnded, Limit: 1, Outcome: signals.OutcomeFailed}
		seen := map[string]bool{}
		for range 2 {
			p, err := r.Events(ctx, q)
			require.NoError(t, err)
			require.Len(t, p.Events, 1)
			var record logRecord
			require.NoError(t, json.Unmarshal(p.Events[0], &record))
			require.Equal(t, q.Outcome, record.Outcome)
			require.False(t, seen[record.EventID])
			seen[record.EventID] = true
			q.Cursor = p.Next
		}
		require.Empty(t, q.Cursor)
		q.Outcome = "invalid"
		_, err := r.Events(ctx, q)
		require.ErrorIs(t, err, ErrQuery)
	}
}

func TestInspectionReadsMeasuredInterruption(t *testing.T) {
	t.Parallel()
	r := makeRecorder()
	h, err := openHistory(t.Context(), t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	r.history.Store(h)
	ctx := signals.WithCorrelation(t.Context(), signals.Correlation{RunID: "private-run", Operation: signals.OperationChat}.ChildSpan())
	entry, ok := signalRecord(ctx, signals.RunEnded{Outcome: signals.OutcomeSuccess, Mode: signals.ModeStreamed, Wall: 2 * time.Minute, Interrupted: time.Minute, Resumed: true})
	require.True(t, ok)
	entry.Time = time.Now().UTC().Add(-time.Second)
	require.NoError(t, h.write(ctx, entry.Time, []logRecord{entry}))
	page, err := r.Events(ctx, EventQuery{Window: "1h", Run: entry.Run, Limit: 5})
	require.NoError(t, err)
	require.Len(t, page.Events, 1)
	var record logRecord
	require.NoError(t, json.Unmarshal(page.Events[0], &record))
	require.NotNil(t, record.Interrupted)
	require.Equal(t, 60000.0, *record.Interrupted)
	require.True(t, record.Resumed)
	require.Nil(t, record.Active)
	require.NotContains(t, string(page.Events[0]), "private-run")
}
