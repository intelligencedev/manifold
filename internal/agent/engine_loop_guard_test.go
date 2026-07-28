package agent

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func TestIsToolErrorPayload(t *testing.T) {
	require.True(t, isToolErrorPayload(`{"error":"boom"}`))
	require.False(t, isToolErrorPayload(`{"result":"ok"}`))
	require.False(t, isToolErrorPayload(`not json`))
	require.False(t, isToolErrorPayload(`{"error":""}`))
}

func TestRepeatedToolErrorLimit(t *testing.T) {
	require.Equal(t, defaultMaxRepeatedToolErrors, (&Engine{}).repeatedToolErrorLimit())
	require.Equal(t, 3, (&Engine{MaxRepeatedToolErrors: 3}).repeatedToolErrorLimit())
	require.Equal(t, 0, (&Engine{MaxRepeatedToolErrors: -1}).repeatedToolErrorLimit()) // disabled
}

func TestRepeatedToolErrorErrorMessage(t *testing.T) {
	err := RepeatedToolErrorError{Tool: "brave_web_search", Count: 6, LastError: "401"}
	require.Contains(t, err.Error(), "brave_web_search")
	require.ErrorIs(t, err, ErrRepeatedToolErrors)
}

func TestRecordToolOutcomeTripsAfterLimit(t *testing.T) {
	e := &Engine{MaxRepeatedToolErrors: 3}
	tc := llm.ToolCall{Name: "brave_web_search", Args: []byte(`{"q":"x"}`)}
	require.NoError(t, e.recordToolOutcome(tc, `{"error":"401"}`))                        // streak 1
	require.NoError(t, e.recordToolOutcome(tc, `{"error":"401"}`))                        // streak 2
	require.ErrorIs(t, e.recordToolOutcome(tc, `{"error":"401"}`), ErrRepeatedToolErrors) // streak 3 trips
}

func TestRecordToolOutcomeResetsOnSuccess(t *testing.T) {
	e := &Engine{MaxRepeatedToolErrors: 2}
	tc := llm.ToolCall{Name: "t", Args: []byte(`{}`)}
	require.NoError(t, e.recordToolOutcome(tc, `{"error":"x"}`))                        // streak 1
	require.NoError(t, e.recordToolOutcome(tc, `{"ok":true}`))                          // success resets streak to 0
	require.NoError(t, e.recordToolOutcome(tc, `{"error":"x"}`))                        // streak 1 after reset
	require.ErrorIs(t, e.recordToolOutcome(tc, `{"error":"x"}`), ErrRepeatedToolErrors) // streak 2 trips
}

func TestRepeatedToolGuardDisabled(t *testing.T) {
	e := &Engine{MaxRepeatedToolErrors: -1}
	tc := llm.ToolCall{Name: "t", Args: []byte(`{}`)}
	for range 20 {
		require.NoError(t, e.recordToolOutcome(tc, `{"error":"x"}`))
	}
}
