package agentd

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

func TestChatTerminalSignals(t *testing.T) {
	for _, tc := range []struct {
		err     error
		outcome signals.Outcome
	}{
		{nil, signals.OutcomeSuccess}, {errors.New("fixture-private"), signals.OutcomeFailed}, {context.Canceled, signals.OutcomeCancelled}, {context.DeadlineExceeded, signals.OutcomeTimeout},
	} {
		t.Run(string(tc.outcome), func(t *testing.T) {
			recorder := signalstest.New(t, nil)
			a := &app{recorder: recorder}
			ctx := chatRunContext(t.Context(), "root")
			end := a.startChatObservation(ctx, "root")
			a.startChatObservation(ctx, "nested")(signals.ModeNonStream, nil)
			end(signals.ModeStreamed, tc.err)
			require.Equal(t, []signals.Name{signals.NameRunStarted, signals.NameRunEnded}, recorder.Names())
			entries := recorder.Entries()
			require.Equal(t, entries[0].Correlation, entries[1].Correlation)
			require.Equal(t, tc.outcome, entries[1].Event.(signals.RunEnded).Outcome)
		})
	}
}
