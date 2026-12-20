package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	"manifold/internal/computeruse/provider"
)

const maxInferenceAttempts = 3

// Only wrap a tool-free inference call and its decoding. No desktop session,
// dispatch or journal transition belongs inside this loop. Each attempt gets a
// fresh timeout, bounded by the original operation deadline.
func infer[T any](ctx context.Context, r *routing, stage string, timeout time.Duration, call func(context.Context) (T, error)) (T, error) {
	var zero T
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		if attempt > 1 && r.checkRetry != nil {
			if err := r.checkRetry(); err != nil {
				return zero, err
			}
		}
		one, cancel := context.WithTimeout(ctx, timeout)
		result, err := call(one)
		timedOut := errors.Is(one.Err(), context.DeadlineExceeded)
		cancel()
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if err == nil && !timedOut {
			return result, nil
		}
		if timedOut {
			err = fmt.Errorf("request timed out after %s: %w", timeout, context.DeadlineExceeded)
		}
		// Destination errors can contain endpoint details, which do not belong
		// in chat, transient UI status or the durable operation journal.
		if errors.Is(err, provider.ErrEgressDenied) {
			err = provider.ErrEgressDenied
		}
		if errors.Is(err, provider.ErrRedirectDenied) {
			err = provider.ErrRedirectDenied
		}
		last := fmt.Errorf("%s failed (attempt %d/%d): %w", stage, attempt, maxInferenceAttempts, err)
		if attempt >= maxInferenceAttempts || !provider.Retryable(err) {
			return zero, last
		}
		delay := 400 * time.Millisecond << (attempt - 1)
		var status *provider.StatusError
		if errors.As(err, &status) && status.RetryAfter > delay {
			delay = status.RetryAfter
			if delay > 30*time.Second {
				return zero, fmt.Errorf("%w; server requested a %s wait", last, delay.Round(time.Second))
			}
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
			return zero, last
		}
		if r.retryPhase != nil {
			r.retryPhase(fmt.Sprintf("%s • retrying %d/%d in %s", last, attempt+1, maxInferenceAttempts, delay.Round(time.Millisecond)))
		}
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(delay):
		}
	}
}
