package agentd

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	remoteStartupCheckAttempts     = 3
	remoteStartupCheckInitialDelay = time.Second
)

// retryRemoteStartupCheck gives remote optional services a short opportunity to
// become available during application startup. It never outlives ctx.
func retryRemoteStartupCheck(ctx context.Context, service string, check func(context.Context) error) error {
	return retryStartupCheck(ctx, service, remoteStartupCheckAttempts, remoteStartupCheckInitialDelay, check)
}

func retryStartupCheck(ctx context.Context, service string, attempts int, initialDelay time.Duration, check func(context.Context) error) error {
	if attempts < 1 {
		attempts = 1
	}

	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err = check(ctx); err == nil {
			return nil
		}
		if attempt == attempts {
			break
		}

		delay := initialDelay * time.Duration(1<<(attempt-1))
		log.Warn().Err(err).Str("service", service).Int("attempt", attempt).Int("max_attempts", attempts).Dur("retry_in", delay).Msg("remote startup check failed; retrying")
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return fmt.Errorf("%s startup check cancelled: %w", service, ctx.Err())
		case <-timer.C:
		}
	}

	return fmt.Errorf("%s startup check failed after %d attempts: %w", service, attempts, err)
}
