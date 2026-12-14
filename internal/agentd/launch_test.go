package agentd

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

func TestInteractiveFrameEndsLaunchOnce(t *testing.T) {
	t.Parallel()
	rec := signalstest.New(t, nil)
	launch := signals.NewLaunch(rec, time.Time{})
	a := &app{}
	a.expectFrame(launch)
	mux := http.NewServeMux()
	a.registerLaunchRoutes(mux)
	handler := desktopAccessHandler("fixture", false, mux)
	post := func(phase, token string) int {
		r := httptest.NewRequest("POST", "/api/desktop/launch/"+phase, nil)
		r.Header.Set("X-Manifold-Desktop-Token", token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	require.NotEqual(t, 204, post("mounted", ""))
	require.Len(t, rec.Entries(), 1)
	require.Equal(t, 409, post("interactive", "fixture"))
	for range 2 {
		require.Equal(t, 204, post("mounted", "fixture"))
		require.Equal(t, 204, post("interactive", "fixture"))
	}
	a.close()
	require.Equal(t, []signals.Name{signals.NameLaunchStarted, signals.NameLaunchPhaseEnded, signals.NameLaunchPhaseEnded, signals.NameLaunchEnded}, rec.Names())
	phases := signalstest.Of[signals.LaunchPhaseEnded](rec)
	require.Equal(t, signals.PhaseMinimalUI, phases[0].Phase)
	require.Equal(t, signals.PhaseFirstInteractiveFrame, phases[1].Phase)
}

func TestQuitBeforeInteractiveEndsTheCurrentLaunchPhase(t *testing.T) {
	t.Parallel()
	for _, mounted := range []bool{false, true} {
		rec := signalstest.New(t, nil)
		a := &app{}
		a.expectFrame(signals.NewLaunch(rec, time.Time{}))
		mux := http.NewServeMux()
		a.registerLaunchRoutes(mux)
		post := func(step string) {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/desktop/launch/"+step, nil))
		}
		phase := signals.PhaseMinimalUI
		if mounted {
			post("mounted")
			phase = signals.PhaseFirstInteractiveFrame
		}
		a.close()
		// A delayed renderer notification cannot start or complete another phase.
		post("mounted")
		post("interactive")
		phases := signalstest.Of[signals.LaunchPhaseEnded](rec)
		require.NotEmpty(t, phases)
		final := phases[len(phases)-1]
		require.Equal(t, phase, final.Phase)
		require.Equal(t, signals.ErrInterrupted, final.Error)
		end := signalstest.Of[signals.LaunchEnded](rec)
		require.Len(t, end, 1)
		require.Equal(t, signals.ErrInterrupted, end[0].Error)
	}
}
