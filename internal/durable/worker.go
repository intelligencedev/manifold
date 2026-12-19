package durable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

type Worker struct {
	priorTiming      func(context.Context, TaskContext) *PriorTiming
	onTransition     func(context.Context, Task, TaskStatus)
	onInterrupt      func(context.Context, Task, string)
	paused           bool
	pausedRuns       map[string]bool
	store            Store
	client           *Client
	registry         *Registry
	workerID         string
	lease            time.Duration
	poll             time.Duration
	queueConcurrency map[string]int
	soleOwner        bool
	activeMu         sync.Mutex
	active           map[string]map[string]context.CancelFunc
	cancel           context.CancelFunc
	done             chan struct{}
}

type WorkerOptions struct {
	// PriorTiming optionally prepares diagnostics at resume, outside the claim transaction.
	PriorTiming func(context.Context, TaskContext) *PriorTiming
	// OnTransition observes committed changes only. It must not block.
	OnTransition func(context.Context, Task, TaskStatus)
	// OnInterrupt observes a run that stopped without ending its task: a
	// pause for system sleep, or the lost claim of the run before a reclaim.
	// The reason is one of the RunError constants. It must not block.
	OnInterrupt      func(context.Context, Task, string)
	WorkerID         string
	Lease            time.Duration
	PollInterval     time.Duration
	QueueConcurrency map[string]int
	// SoleOwner promises that no other worker uses the store, as when a
	// profile lock admits one process. Start then releases runs an earlier
	// process left running instead of waiting out their leases.
	SoleOwner bool
}

type workerQueueGroup struct {
	queues      []string
	concurrency int
}

func NewWorker(store Store, client *Client, registry *Registry, opts WorkerOptions) *Worker {
	workerID := opts.WorkerID
	if workerID == "" {
		workerID = fmt.Sprintf("worker-%d", time.Now().UnixNano())
	}
	lease := opts.Lease
	if lease <= 0 {
		lease = 5 * time.Minute
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = 500 * time.Millisecond
	}
	return &Worker{
		priorTiming: opts.PriorTiming, onTransition: opts.OnTransition, onInterrupt: opts.OnInterrupt,
		store: store, client: client, registry: registry,
		workerID: workerID, lease: lease, poll: poll,
		queueConcurrency: normalizeQueueConcurrency(opts.QueueConcurrency),
		soleOwner:        opts.SoleOwner,
		active:           map[string]map[string]context.CancelFunc{},
	}
}

func (w *Worker) Start(ctx context.Context) {
	if w == nil || w.store == nil || w.registry == nil {
		return
	}
	if w.cancel != nil {
		return
	}
	if w.soleOwner {
		w.releaseStaleRuns(ctx)
	}
	runCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.done = make(chan struct{})
	groups := w.workerQueueGroups()
	var wg sync.WaitGroup
	for _, group := range groups {
		group := group
		for range group.concurrency {
			wg.Add(1)
			go func() {
				defer wg.Done()
				w.loop(runCtx, group.queues)
			}()
		}
	}
	go func() {
		wg.Wait()
		close(w.done)
	}()
}

// runReleasedError marks a run whose worker was gone when the store's sole
// worker started.
const runReleasedError = "worker stopped"

// releaseStaleRuns requeues runs an earlier process left running. Their worker
// is gone, so waiting out the lease would leave a reopened chat on an empty
// streaming reply for minutes.
func (w *Worker) releaseStaleRuns(ctx context.Context) {
	released, err := w.store.ReleaseRunsNotHeldBy(ctx, w.workerID)
	if err != nil {
		log.Warn().Err(err).Msg("durable_release_stale_runs_failed")
		return
	}
	if released > 0 {
		log.Info().Int64("runs", released).Msg("durable_stale_runs_released")
	}
}

func (w *Worker) Close() error {
	if w == nil {
		return nil
	}
	if w.cancel != nil {
		w.cancel()
	}
	if w.done != nil {
		<-w.done
	}
	w.cancel = nil
	w.done = nil
	return nil
}

func (w *Worker) loop(ctx context.Context, queues []string) {
	ticker := time.NewTicker(w.poll)
	defer ticker.Stop()
	for {
		activeQueues := queues
		if activeQueues == nil {
			activeQueues = w.registry.Queues()
		}
		_ = w.runOnce(ctx, activeQueues)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *Worker) RunOnce(ctx context.Context) error {
	if w == nil || w.store == nil || w.registry == nil {
		return nil
	}
	return w.runOnce(ctx, w.registry.Queues())
}

func (w *Worker) runOnce(ctx context.Context, queues []string) error {
	if w == nil || w.store == nil || w.registry == nil {
		return nil
	}
	_, _ = w.store.FireDueTimers(ctx, time.Now().UTC(), 100)
	if len(queues) == 0 || w.Paused() {
		return nil
	}
	task, run, ok, err := w.store.ClaimNext(ctx, queues, w.workerID, w.lease)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	tc := TaskContext{Task: task, Run: run, Store: w.store, Client: w.client}
	if task.Attempt > 1 && w.priorTiming != nil {
		tc.Prior = w.priorTiming(ctx, tc)
	}
	observed := WithTaskContext(ctx, tc)
	w.reportReclaim(observed, task)
	if w.onTransition != nil {
		w.onTransition(observed, task, TaskStatusRunning)
	}
	transition := func(status TaskStatus, err error) error {
		if err == nil && w.onTransition != nil {
			w.onTransition(observed, task, status)
		}
		return err
	}
	fail := func(failure []byte, message string, next time.Time) error {
		status := TaskStatusFailed
		if !next.IsZero() {
			status = TaskStatusQueued
		}
		return transition(status, w.store.FailTask(ctx, task.ID, run.ID, failure, message, next))
	}
	spec, ok := w.registry.Get(task.Queue, task.Name)
	if !ok {
		return fail([]byte(`{"error":"handler not found"}`), ErrHandlerNotFound.Error(), time.Time{})
	}
	runCtx, cancelTask := context.WithCancel(observed)
	unregister := w.registerActive(task.ID, run.ID, cancelTask)
	// Pause may have run between the claim and the registration above.
	if w.pauseClaimed(run.ID) {
		cancelTask()
	}
	defer unregister()
	defer cancelTask()
	result, runErr := func() (map[string]any, error) {
		stopWatcher := w.watchAttempt(runCtx, tc, cancelTask)
		defer stopWatcher()
		return spec.Fn(runCtx, cloneMap(task.Params))
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	if paused := w.takePaused(run.ID); paused && runErr != nil && !w.taskWasCancelled(ctx, task) {
		if w.release(ctx, task, run) {
			return transition(TaskStatusQueued, nil)
		}
	}
	if runErr != nil {
		if errors.Is(runErr, ErrSuspended) {
			if w.taskWasCancelled(ctx, task) {
				return nil
			}
			return transition(TaskStatusWaiting, w.store.MarkTaskWaiting(ctx, task.ID, run.ID))
		}
		if errors.Is(runErr, context.Canceled) && w.taskWasCancelled(ctx, task) {
			return nil
		}
		if errors.Is(runErr, ErrCancelled) {
			if w.taskWasCancelled(ctx, task) {
				return nil
			}
			return transition(TaskStatusCancelled, w.store.CancelTask(runCtx, task.UserID, task.ID))
		}
		next := nextAttemptAt(task.RetryPolicy, run.Attempt)
		failure, _ := json.Marshal(map[string]any{"error": runErr.Error()})
		return fail(failure, runErr.Error(), next)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		next := nextAttemptAt(task.RetryPolicy, run.Attempt)
		failure, _ := json.Marshal(map[string]any{"error": err.Error()})
		return fail(failure, err.Error(), next)
	}
	if err := w.store.CompleteTask(ctx, task.ID, run.ID, raw); err != nil {
		log.Warn().Err(err).Str("task_id", task.ID).Msg("durable_complete_task_failed")
		return err
	}
	return transition(TaskStatusCompleted, nil)
}

func normalizeQueueConcurrency(in map[string]int) map[string]int {
	if len(in) == 0 {
		return nil
	}
	out := map[string]int{}
	for queue, concurrency := range in {
		if concurrency <= 0 {
			continue
		}
		out[normalizeQueue(queue)] = concurrency
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (w *Worker) workerQueueGroups() []workerQueueGroup {
	if w == nil || w.registry == nil || len(w.queueConcurrency) == 0 {
		return []workerQueueGroup{{concurrency: 1}}
	}
	queues := w.registry.Queues()
	if len(queues) == 0 {
		return []workerQueueGroup{{concurrency: 1}}
	}
	groups := make([]workerQueueGroup, 0, len(queues)+1)
	configured := map[string]bool{}
	for _, queue := range queues {
		queue = normalizeQueue(queue)
		concurrency := w.queueConcurrency[queue]
		if concurrency <= 0 {
			continue
		}
		groups = append(groups, workerQueueGroup{queues: []string{queue}, concurrency: concurrency})
		configured[queue] = true
	}
	remaining := make([]string, 0, len(queues))
	for _, queue := range queues {
		queue = normalizeQueue(queue)
		if !configured[queue] {
			remaining = append(remaining, queue)
		}
	}
	if len(remaining) > 0 {
		groups = append(groups, workerQueueGroup{queues: remaining, concurrency: 1})
	}
	if len(groups) == 0 {
		return []workerQueueGroup{{concurrency: 1}}
	}
	return groups
}

func (w *Worker) CancelTask(ctx context.Context, userID int64, taskID string) error {
	if w == nil {
		return ErrNotFound
	}
	var taskIDs []string
	var err error
	if w.client != nil {
		taskIDs, err = w.client.CancelTree(ctx, userID, taskID)
	} else if w.store != nil {
		taskIDs, err = w.store.CancelTaskTree(ctx, userID, taskID)
	} else {
		err = ErrNotFound
	}
	if err != nil {
		return err
	}
	w.cancelActive(taskIDs)
	if w.onTransition != nil && w.store != nil {
		for _, id := range taskIDs {
			if id != taskID {
				continue
			}
			if task, ok, err := w.store.GetTask(ctx, userID, id); err == nil && ok && task.Status == TaskStatusCancelled {
				w.onTransition(ctx, task, TaskStatusCancelled)
			}
		}
	}
	return nil
}

func (w *Worker) registerActive(taskID, runID string, cancel context.CancelFunc) func() {
	w.activeMu.Lock()
	if w.active[taskID] == nil {
		w.active[taskID] = map[string]context.CancelFunc{}
	}
	w.active[taskID][runID] = cancel
	w.activeMu.Unlock()
	return func() {
		w.activeMu.Lock()
		delete(w.active[taskID], runID)
		if len(w.active[taskID]) == 0 {
			delete(w.active, taskID)
		}
		w.activeMu.Unlock()
	}
}

func (w *Worker) cancelActive(taskIDs []string) {
	w.activeMu.Lock()
	var cancels []context.CancelFunc
	for _, taskID := range taskIDs {
		for _, cancel := range w.active[taskID] {
			cancels = append(cancels, cancel)
		}
	}
	w.activeMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// One watcher per claimed attempt renews all handler types. Stopping it
// interrupts any pending database call and waits for the goroutine to exit.
func (w *Worker) watchAttempt(ctx context.Context, tc TaskContext, cancelTask context.CancelFunc) func() {
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		poll := time.NewTicker(w.poll)
		defer poll.Stop()
		renew := time.NewTicker(max(w.lease/3, time.Nanosecond))
		defer renew.Stop()
		for {
			select {
			case <-watch.Done():
				return
			case <-poll.C:
				task, found, err := w.store.GetTask(watch, tc.Task.UserID, tc.Task.ID)
				if err == nil && (!found || task.Status != TaskStatusRunning || task.Attempt != tc.Run.Attempt) {
					cancelTask()
					return
				}
			case <-renew.C:
				if err := Heartbeat(watch, w.lease); err != nil {
					if watch.Err() == nil {
						cancelTask()
					}
					return
				}
			}
		}
	}()
	return func() { stop(); <-done }
}

func (w *Worker) taskWasCancelled(ctx context.Context, task Task) bool {
	if task.Status == TaskStatusCancelled {
		return true
	}
	if w == nil || w.store == nil {
		return false
	}
	latest, found, err := w.store.GetTask(ctx, task.UserID, task.ID)
	return err == nil && found && latest.Status == TaskStatusCancelled
}

func nextAttemptAt(policy RetryPolicy, attempt int) time.Time {
	max := policy.MaxAttempts
	if max <= 0 {
		max = 3
	}
	if attempt >= max {
		return time.Time{}
	}
	base := policy.BaseDelaySeconds
	if base <= 0 {
		base = 1
	}
	delay := time.Duration(base) * time.Second
	switch policy.Backoff {
	case "exponential":
		for i := 1; i < attempt; i++ {
			delay *= 2
		}
	case "none":
		delay = 0
	}
	if policy.MaxDelaySeconds > 0 && delay > time.Duration(policy.MaxDelaySeconds)*time.Second {
		delay = time.Duration(policy.MaxDelaySeconds) * time.Second
	}
	return time.Now().UTC().Add(delay)
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	raw, _ := json.Marshal(in)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}
