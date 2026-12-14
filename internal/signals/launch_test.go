package signals_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

func TestLaunchEndsOnceAcrossConcurrentFrames(t *testing.T) {
	t.Parallel()
	rec := signalstest.New(t, nil)
	launch := signals.NewLaunch(rec, time.Now())
	ctx := launch.Context(t.Context())
	end := signals.StartLaunchPhase(ctx, signals.PhaseSettings)
	end("")
	end(signals.ErrUnknown)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { launch.End("") })
	}
	wg.Wait()
	require.Equal(t, []signals.Name{signals.NameLaunchStarted, signals.NameLaunchPhaseEnded, signals.NameLaunchEnded}, rec.Names())
	entries := rec.Entries()
	require.NotEmpty(t, entries[0].Correlation.TraceID)
	require.Equal(t, entries[0].Correlation, entries[2].Correlation)
	require.Equal(t, entries[0].Correlation.SpanID, entries[1].Correlation.ParentSpanID)
	require.Equal(t, signals.OutcomeSuccess, entries[2].Event.(signals.LaunchEnded).Outcome)
}

func TestLaunchPhaseFailure(t *testing.T) {
	t.Parallel()
	rec := signalstest.New(t, nil)
	launch := signals.NewLaunch(rec, time.Time{})
	signals.StartLaunchPhase(context.Background(), signals.PhaseMigrations)("")
	end := signals.StartLaunchPhase(launch.Context(t.Context()), signals.PhaseLocalDatabase)
	end(signals.ErrStorageUnavailable)
	launch.End(signals.ErrUnknown)
	require.Len(t, rec.Entries(), 3)
	require.Equal(t, signals.ErrStorageUnavailable, rec.Entries()[2].Event.(signals.LaunchEnded).Error)
}
