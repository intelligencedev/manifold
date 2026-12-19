package agentd

import (
	"context"
	"sync"
	"time"

	"manifold/internal/signals"
)

// Wall time is deliberate. Some systems stop the monotonic clock while
// asleep. Bound history independently of the number of active chats.
type sleepPeriod struct{ start, end time.Time }
type systemPower struct {
	transition    sync.Mutex
	mu            sync.Mutex
	pending       time.Time
	unknownBefore time.Time
	recent        []sleepPeriod
}

func (p *systemPower) observe(now time.Time, sleeping bool) signals.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	if sleeping {
		if !p.pending.IsZero() {
			return nil
		}
		p.pending = now
		return signals.SleepStarted{}
	}
	start := p.pending
	p.pending = time.Time{}
	// After a wall-clock reversal, old intervals can overlap a new pair.
	// Keep a conservative cutoff so no run spanning the gap is timed twice.
	n := len(p.recent)
	if start.IsZero() || !now.After(start) || (n > 0 && start.Before(p.recent[n-1].end)) {
		p.discardThrough(now)
		p.discardThrough(start)
		if n > 0 {
			p.discardThrough(p.recent[n-1].end)
		}
		p.recent = nil
		return signals.WakeObserved{}
	}
	const limit = 64
	if len(p.recent) == limit {
		p.discardThrough(p.recent[0].end)
		p.recent = p.recent[1:]
	}
	p.recent = append(p.recent, sleepPeriod{start, now})
	return signals.WakeObserved{Duration: now.Sub(start)}
}

func (p *systemPower) discardThrough(at time.Time) {
	if at.After(p.unknownBefore) {
		p.unknownBefore = at
	}
}

func (p *systemPower) annotate(start time.Time, event *signals.RunEnded) {
	if start.IsZero() || event.Resumed {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.pending.IsZero() || start.Before(p.unknownBefore) {
		event.Resumed = true
		event.Active = 0
		return
	}
	var interrupted time.Duration
	for _, period := range p.recent {
		if period.end.After(start) {
			from := period.start
			if start.After(from) {
				from = start
			}
			interrupted += period.end.Sub(from)
		}
	}
	if interrupted > 0 {
		event.Resumed = true
		event.Active = 0
		event.Wall = max(0, time.Now().UTC().Sub(start.UTC()))
		if interrupted <= event.Wall {
			event.Interrupted = interrupted
		}
	}
}

// SetSystemSleeping is called by the native host on suspend and resume.
// A wake with no matching sleep must also discard outstanding grants.
func (s *Server) SetSystemSleeping(sleeping bool) {
	if s == nil {
		return
	}
	s.admission.Lock()
	a := s.app
	if s.draining || a == nil || !a.singleUser {
		s.admission.Unlock()
		return
	}
	s.requests.Add(1)
	s.admission.Unlock()
	defer s.requests.Done()
	a.power.transition.Lock()
	defer a.power.transition.Unlock()
	// Stop model requests and tools before the process is suspended. A run
	// left executing cannot renew its claim, and a request left open across
	// sleep is billed and then lost. Dark wakes send no wake notification, so
	// the worker stays paused until the user's session is back.
	if sleeping {
		a.durableWorker.Pause()
	} else {
		a.durableWorker.Resume()
	}
	event := a.power.observe(time.Now().UTC(), sleeping)
	if event == nil {
		return
	}
	if a.recorder != nil {
		a.recorder.Record(context.Background(), event)
	}
	wake, ok := event.(signals.WakeObserved)
	if sleeping || ok && wake.Duration == 0 {
		a.chromeBrowser.SetSleeping(true)
		a.safariSessions.SetSleeping(true)
		a.browserChat.SetSleeping(true)
	}
	if !sleeping {
		a.chromeBrowser.SetSleeping(false)
		a.safariSessions.SetSleeping(false)
		a.browserChat.SetSleeping(false)
	}
}
