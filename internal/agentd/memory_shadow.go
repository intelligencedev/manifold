package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/config"
	"manifold/internal/judgment"
	"manifold/internal/persistence/databases"

	"github.com/rs/zerolog/log"
)

const shadowWriteTimeout = 8 * time.Second

// A single background consumer bounds load on the LAN model. Its transport and
// breaker are independent of the foreground Decisions relevance filter.
type shadowWriteWorker struct {
	queues           []databases.ShadowWriteQueue
	next             int
	classify         func(context.Context, *databases.ShadowWriteJob) (json.RawMessage, error)
	cancel           context.CancelFunc
	done             chan struct{}
	allowedEndpoints []string
}

func (a *app) startShadowWrites(ctx context.Context, store memory.EvolvingMemoryStore, allowedEndpoints []string) error {
	q, ok := store.(databases.ShadowWriteQueue)
	if !ok {
		return errors.New("shadow write classification requires SQLite evolving memory")
	}
	if err := q.EnableShadowWrites(ctx); err != nil {
		return err
	}
	queues := []databases.ShadowWriteQueue{q}
	if chat, ok := a.chatStore.(interface {
		FeedbackShadowQueue() databases.ShadowWriteQueue
	}); ok {
		feedback := chat.FeedbackShadowQueue()
		if err := feedback.EnableShadowWrites(ctx); err != nil {
			q.DisableShadowWrites()
			return err
		}
		queues = append(queues, feedback)
	}
	var service judgment.Service
	workerCtx, cancel := context.WithCancel(ctx)
	w := &shadowWriteWorker{queues: queues, cancel: cancel, done: make(chan struct{}), allowedEndpoints: slices.Clone(allowedEndpoints)}
	classifier := shadowClassifier{defaults: a.decisionDefaults, apiKey: a.decisionAPIKey, service: &service, allowedEndpoints: w.allowedEndpoints}
	w.classify = classifier.classify
	a.shadowWrites = w
	go w.run(workerCtx)
	return nil
}

func (w *shadowWriteWorker) stop() {
	for _, q := range w.queues {
		q.DisableShadowWrites()
	}
	w.cancel()
	<-w.done
}

// Called at startup or under settingsMu. Re-enabling resumes existing jobs.
func (a *app) configureShadowWrites(cfg config.EvolvingMemoryConfig) error {
	if a.shadowWrites != nil {
		if cfg.Enabled && cfg.ShadowWriteClassification && slices.Equal(cfg.ShadowWriteAllowedEndpoints, a.shadowWrites.allowedEndpoints) {
			return nil
		}
		a.shadowWrites.stop()
		a.shadowWrites = nil
	}
	if !cfg.Enabled || !cfg.ShadowWriteClassification {
		a.shadowConfig = &cfg
		return nil
	}
	if a.mgr == nil || a.runtimeCtx == nil || a.runtimeCtx.Err() != nil {
		return errors.New("SQLite memory store unavailable")
	}
	if err := a.startShadowWrites(a.runtimeCtx, a.mgr.EvolvingMemory, cfg.ShadowWriteAllowedEndpoints); err != nil {
		return err
	}
	a.shadowConfig = &cfg
	return nil
}

func (w *shadowWriteWorker) run(ctx context.Context) {
	defer close(w.done)
	for ctx.Err() == nil {
		worked, err := w.process(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Warn().Msg("shadow_memory_write_deferred")
		}
		if worked && err == nil {
			continue
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (w *shadowWriteWorker) process(ctx context.Context) (bool, error) {
	for range w.queues {
		q := w.queues[w.next]
		w.next = (w.next + 1) % len(w.queues)
		job, err := q.ClaimShadowWrite(ctx, time.Now(), 3*shadowWriteTimeout)
		if err != nil {
			return false, err
		}
		if job == nil {
			continue
		}
		return w.evaluateJob(ctx, q, job)
	}
	return false, nil
}
func (w *shadowWriteWorker) evaluateJob(ctx context.Context, q databases.ShadowWriteQueue, job *databases.ShadowWriteJob) (bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, shadowWriteTimeout)
	result, err := w.classify(callCtx, job)
	if err == nil {
		err = callCtx.Err()
	}
	cancel()
	if err != nil {
		// The persisted lease will expire after shutdown.
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		delay := time.Second * time.Duration(1<<min(job.Attempts, 8))
		return true, errors.Join(err, q.RetryShadowWrite(ctx, job, time.Now().Add(delay)))
	}
	_, err = q.FinishShadowWrite(ctx, job, result)
	return true, err
}
