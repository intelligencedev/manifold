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

// abort finishes the open phase before diagnostics drain. The phase
// reports the same failure to the launch root exactly once.
func (f *frameObserver) abort(code signals.ErrorCode) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finish != nil {
		f.finish(code)
		f.finish = nil
	}
}

func (a *app) registerLaunchRoutes(mux *http.ServeMux) {
	f := a.frame
	if f == nil {
		return
	}
	mux.HandleFunc("POST /api/desktop/launch/mounted", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.mounted && f.finish != nil {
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
		if f.finish != nil {
			f.finish("")
			f.launch.End("")
			f.finish = nil
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
