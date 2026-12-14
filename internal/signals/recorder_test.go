package signals

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOrDiscard(t *testing.T) {
	t.Parallel()

	assert.Equal(t, Discard, OrDiscard(nil))
	assert.NotPanics(t, func() { OrDiscard(nil).Record(t.Context(), RunStarted{}) })

	var got []Name
	rec := RecorderFunc(func(_ context.Context, e Event) { got = append(got, e.Name()) })
	assert.NotNil(t, OrDiscard(rec))
	OrDiscard(rec).Record(t.Context(), RunStarted{})
	OrDiscard(rec).Record(t.Context(), RunEnded{})
	assert.Equal(t, []Name{NameRunStarted, NameRunEnded}, got)
}

func TestRunScopedRecorder(t *testing.T) {
	t.Parallel()
	require.Nil(t, RecorderFrom(WithRecorder(t.Context(), nil)))
	require.Equal(t, Discard, RecorderFrom(WithRecorder(t.Context(), Discard)))
}
