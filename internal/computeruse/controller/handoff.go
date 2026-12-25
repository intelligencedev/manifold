package controller

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	cu "manifold/internal/computeruse"
)

type stepRecord struct {
	step                                 int
	planner, action, target, label, code string
	dispatched, changed                  bool
	revision                             uint64
}

func writeLedger(b *strings.Builder, records []stepRecord) {
	for _, r := range records {
		fmt.Fprintf(b, "Step %d %s %s target=%q label=%q dispatched=%t receipt=%q tree_changed=%t\n", r.step, r.planner, r.action, r.target, r.label, r.dispatched, r.code, r.changed)
	}
}

type selectorGuard struct {
	tripReason                           string
	cooldown, failures, timeouts, synced int
	ledger                               []stepRecord
	pending                              bool
}

// Compare revisions on the next settled observation, without a redundant driver call.
func (g *selectorGuard) observe(s cu.WindowSnapshot) {
	if !g.pending {
		return
	}
	g.pending = false
	last := &g.ledger[len(g.ledger)-1]
	last.changed = s.UITreeRevision != last.revision
	log.Printf("computeruse step=%d planner=%s ui_tree_changed=%t", last.step, last.planner, last.changed)
	if last.planner != "decisions" || last.code == "dry_run" {
		return
	}
	if last.dispatched && last.changed {
		g.failures = 0
		return
	}
	g.failures++
	if g.failures >= 2 {
		g.tripReason = "no_progress"
	}
}

func (g *selectorGuard) record(r stepRecord) {
	g.ledger = append(g.ledger, r)
	g.pending = true
	if r.planner == "vision" {
		g.synced = len(g.ledger)
		if g.cooldown > 0 && (r.dispatched || r.code == r.action) {
			g.cooldown--
		}
	}
	if r.action == "zoom" || r.action == "draw_path" || r.action == "inspect" || r.code == "dry_run" || (!r.dispatched && r.code != r.action) {
		g.cooldown = max(1, g.cooldown)
	}
}

func (g *selectorGuard) handoff(reason string) string {
	var b strings.Builder
	if len(g.ledger) > g.synced {
		b.WriteString("Prior fast-path steps completed since last screenshot (check receipts before repeating):\n")
		writeLedger(&b, g.ledger[g.synced:])
		g.synced = len(g.ledger)
	}
	switch reason {
	case "done":
		b.WriteString("Fast-path selector believes the goal is complete; verify visually and return done with a complete summary if confirmed, or continue acting.\n")
	case "loop":
		b.WriteString("Loop warning: repeated click proposed. Check progress and try another method.\n")
	}
	return b.String()
}

func (g *selectorGuard) pick(o *operation, s cu.WindowSnapshot, lastSig string, streak int) (selectorResult, modelAction) {
	cs, why := extractCandidates(s)
	if why != "" {
		g.cooldown = 1
		return selectorResult{FallbackReason: why}, modelAction{}
	}
	timeout := selectorTimeout
	if o.route.view != "" {
		timeout = selectorMediaTimeout
	}
	ctx, cancel := context.WithTimeout(o.ctx, timeout)
	defer cancel()
	start := time.Now()
	o.selectorCalls++
	media, note := o.reel.media(o.route.view)
	r, err := o.route.selector.Select(ctx, selectorInput{media: media, mediaNote: note, goal: o.scope.Goal, title: s.Title, bundle: o.scope.Bundle, readout: selectorReadout(s), recent: g.ledger, candidates: cs})
	r.LatencyMs = time.Since(start).Milliseconds()
	o.compare.selectorMs += r.LatencyMs
	if err != nil || ctx.Err() != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			g.timeouts++
			r.FallbackReason = "timeout"
			if g.timeouts >= 2 {
				g.tripReason = "timeout"
			} else {
				g.cooldown = 2
			}
			return r, modelAction{}
		}
		g.tripReason = "error"
		r.FallbackReason = g.tripReason
		return r, modelAction{}
	}
	g.timeouts = 0
	a := r.resolve(cs)
	if a.Action != "" && streak >= 1 && actionSignature(a) == lastSig {
		r.FallbackReason = "loop"
		a = modelAction{}
	}
	switch r.FallbackReason {
	case "":
		return r, a
	case "done":
		g.cooldown = 1
	default:
		g.cooldown = 2
	}
	return r, a
}
