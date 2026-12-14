package browser

import (
	"context"
	"errors"
	"time"

	"manifold/internal/signals"
)

func (s *Service) driverKind() signals.BrowserDriver {
	if _, ok := s.driver.(*chromeLink); ok {
		return signals.BrowserChrome
	}
	return signals.BrowserManaged
}

func actionKind(c Command) signals.BrowserAction {
	switch c.Action {
	case "open", "follow":
		return signals.BrowserNavigate
	case "capture":
		return signals.BrowserCapture
	case "wait":
		return signals.BrowserWait
	}
	if c.write() {
		return signals.BrowserEdit
	}
	return signals.BrowserRead
}

func browserOutcome(err error) signals.Outcome {
	switch {
	case err == nil:
		return signals.OutcomeSuccess
	case errors.Is(err, context.Canceled):
		return signals.OutcomeCancelled
	case errors.Is(err, context.DeadlineExceeded):
		return signals.OutcomeTimeout
	default:
		return signals.OutcomeFailed
	}
}

func activity(ctx context.Context, driver signals.BrowserDriver, action signals.BrowserAction, start time.Time, err error) {
	if r := signals.RecorderFrom(ctx); r != nil {
		r.Record(ctx, signals.BrowserEnded{Driver: driver, Action: action, Duration: time.Since(start), Outcome: browserOutcome(err), Stale: errors.Is(err, Stale)})
	}
}

// Start timing only when the driver receives a command. Policy decisions,
// queue waits and verification of previously committed edits are separate.
type execution struct {
	driver  signals.BrowserDriver
	action  signals.BrowserAction
	started time.Time
}

func (x *execution) finish(ctx context.Context, out *Observation, err *error) {
	failure := recover()
	if failure != nil {
		defer func() { panic(failure) }()
	}
	r := signals.RecorderFrom(ctx)
	if r == nil {
		return
	}
	e := *err
	if failure != nil {
		e = Unavailable
	}
	if x.started.IsZero() {
		if e != nil {
			activity(ctx, x.driver, signals.BrowserCheck, time.Now(), e)
		}
		return
	}
	outcome := browserOutcome(e)
	duration := time.Since(x.started)
	tool := signals.ToolEnded{Class: signals.ToolBrowser, Outcome: outcome, Duration: duration}
	if outcome == signals.OutcomeFailed {
		tool.Error = signals.ErrUnknown
	}
	r.Record(ctx, tool)
	r.Record(ctx, signals.BrowserEnded{Driver: x.driver, Action: x.action, Outcome: outcome, Duration: duration, Partial: e == nil && out.Partial, Stale: errors.Is(e, Stale)})
}

// ActiveGrants returns a live count without waiting behind a browser action.
// A busy owner makes the sample unavailable, rather than reporting zero.
func ActiveGrants(managed *Chat, chrome *Chrome, safari *SafariSessions) (int, bool) {
	total := 0
	for _, chat := range []*Chat{managed, chrome.Chat()} {
		if chat == nil {
			continue
		}
		if !chat.mu.TryLock() {
			return 0, false
		}
		total += len(chat.active)
		chat.mu.Unlock()
	}
	if safari != nil {
		if !safari.mu.TryLock() {
			return 0, false
		}
		if safari.grant != nil && time.Now().Before(safari.grant.until) {
			total++
		}
		safari.mu.Unlock()
	}
	return total, true
}
