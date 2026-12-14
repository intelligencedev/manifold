package observability

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

func TestSupportPreviewIsBoundedAndUnlinkable(t *testing.T) {
	t.Parallel()
	r := makeRecorder()
	now := time.Now().Add(-time.Second)
	one := historyFixture(t, now)
	one.Message = "secret sk-private https://local.example/hidden"
	one.Decision = "password"
	two := one
	two.EventID = signals.NewID("ev")
	two.Parent = one.Span
	two.Span = "0123456789abcdef"
	two.Time = now.Add(-time.Minute)
	old := one
	old.Time = now.Add(-2 * time.Hour)
	r.recent = []logRecord{one, two, old}
	raw, err := r.SupportPreview(t.Context(), "1h")
	require.NoError(t, err)
	for _, id := range []string{one.EventID, one.Run, one.Call, one.Span, one.Trace, one.BootID, two.EventID, two.Span, "private", "example", "password"} {
		require.NotEmpty(t, id)
		require.NotContains(t, raw, id)
	}
	var report struct {
		Events          []logRecord
		Partial, Capped bool
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &report))
	require.True(t, report.Partial)
	require.False(t, report.Capped)
	require.Len(t, report.Events, 2)
	require.NotEmpty(t, report.Events[0].Run)
	require.Equal(t, report.Events[0].Run, report.Events[1].Run)
	require.Equal(t, report.Events[0].Span, report.Events[1].Parent)
	require.NotEqual(t, report.Events[0].EventID, report.Events[1].EventID)
	more, err := r.SupportPreview(t.Context(), "24h")
	require.NoError(t, err)
	require.NotContains(t, more, report.Events[0].Run)
	_, err = r.SupportPreview(t.Context(), "10years")
	require.ErrorIs(t, err, ErrQuery)
	for range 102 {
		r.recent = append(r.recent, historyFixture(t, now))
	}
	raw, err = r.SupportPreview(t.Context(), "7d")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(raw), &report))
	require.True(t, report.Capped)
	require.Len(t, report.Events, 100)
}
