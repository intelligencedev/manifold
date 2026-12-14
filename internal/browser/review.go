package browser

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	"manifold/internal/signals"
)

type FieldDescriber interface {
	Describe(Binding, Command) (string, error)
}
type Review struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Value  string `json:"value"`
	Action string `json:"action"`
}
type pendingReview struct {
	review Review
	digest string
	done   chan bool
}

func (a *Chat) Decide(user int64, chat, project, id string, accept bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.active[session{user, chat}]
	if p == nil || p.project != project || p.pending == nil || id == "" || id != p.pending.review.ID {
		return Denied
	}
	p.pending.done <- accept
	p.pending = nil
	return nil
}
func (a *Chat) review(ctx context.Context, b Binding, c Command) error {
	if !a.edits || !b.Write || len(c.Values) != 1 || len(c.Values[0]) > 256 || strings.ContainsAny(c.Values[0], "\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069") || c.Action != "fill" && c.Action != "select" {
		return Denied
	}
	driver, ok := a.svc.driver.(FieldDescriber)
	if !ok {
		return Unavailable
	}
	label, e := driver.Describe(b, c)
	if e != nil {
		return Stale
	}
	l, e := a.svc.get(b)
	if e != nil {
		return Stale
	}
	req := &pendingReview{Review{rand.Text(), label, c.Values[0], c.Action}, b.Digest(c), make(chan bool, 1)}
	a.mu.Lock()
	p := a.active[session{b.User, b.Chat}]
	if p == nil || p.binding != b || p.pending != nil {
		a.mu.Unlock()
		return Denied
	}
	p.pending = req
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if p.pending == req {
			p.pending = nil
		}
		a.mu.Unlock()
	}()
	started := time.Now()
	outcome := error(Stale)
	defer func() { activity(ctx, a.svc.driverKind(), signals.BrowserReview, started, outcome) }()
	timer := time.NewTimer(90 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		outcome = ctx.Err()
		return Denied
	case <-l.canceled.Done():
		return Stale
	case <-timer.C:
		outcome = context.DeadlineExceeded
		return Denied
	case yes := <-req.done:
		if !yes {
			outcome = context.Canceled
			return Denied
		}
		current, e := driver.Describe(b, c)
		if e != nil || current != label {
			return Stale
		}
		outcome = a.svc.Approve(ctx, b, c, req.digest)
		return outcome
	}
}
