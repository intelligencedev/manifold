package agentd

import (
	"context"
	"net/http"
	"sync"

	"manifold/internal/signals"
)

// The backend measures the interval between acknowledgments on its own
// clock. A reload or a second window cannot finish the same launch twice.
type frameObserver struct {
	mu      sync.Mutex
	launch  *signals.Launch
	mounted bool
	finish  func(signals.ErrorCode)
}

func (a *app) expectFrame(l *signals.Launch) {
	a.frame = &frameObserver{launch: l, finish: signals.StartLaunchPhase(l.Context(context.Background()), signals.PhaseMinimalUI)}
}

func (a *app) registerLaunchRoutes(mux *http.ServeMux) {
	f := a.frame
	if f == nil {
		return
	}
	mux.HandleFunc("POST /api/desktop/launch/mounted", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.mounted {
			f.mounted = true
			f.finish("")
			f.finish = signals.StartLaunchPhase(f.launch.Context(context.Background()), signals.PhaseFirstInteractiveFrame)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/desktop/launch/interactive", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.mounted {
			w.WriteHeader(http.StatusConflict)
			return
		}
		f.finish("")
		f.launch.End("")
		w.WriteHeader(http.StatusNoContent)
	})
}
