package durable

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type MemoryStore struct {
	mu          sync.Mutex
	tasks       map[string]Task
	runs        map[string]Run
	checkpoints map[string]json.RawMessage
	events      []Event
	waits       map[string]Wait
	nextTaskID  int64
	nextRunID   int64
	nextEventID int64
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		tasks:       map[string]Task{},
		runs:        map[string]Run{},
		checkpoints: map[string]json.RawMessage{},
		waits:       map[string]Wait{},
	}
}

func (s *MemoryStore) Init(context.Context) error { return nil }

func (s *MemoryStore) Close() {}

func (s *MemoryStore) SpawnTask(ctx context.Context, req SpawnRequest) (Task, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tc, ok := FromContext(ctx); ok {
		if err := s.checkWriterLocked(ctx, tc.Task.ID); err != nil {
			return Task{}, false, err
		}
	}
	req.Queue = normalizeQueue(req.Queue)
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return Task{}, false, fmt.Errorf("durable task name required")
	}
	if req.IdempotencyKey != "" {
		for _, task := range s.tasks {
			if task.Queue == req.Queue && task.IdempotencyKey == req.IdempotencyKey && task.UserID == req.UserID {
				return cloneTask(task), false, nil
			}
		}
	}
	now := time.Now().UTC()
	if req.AvailableAt.IsZero() {
		req.AvailableAt = now
	}
	s.nextTaskID++
	id := fmt.Sprintf("dtask_%d", s.nextTaskID)
	task := Task{
		ID:             id,
		Queue:          req.Queue,
		Name:           req.Name,
		UserID:         req.UserID,
		Status:         TaskStatusQueued,
		Params:         cloneMap(req.Params),
		Headers:        cloneMap(req.Headers),
		IdempotencyKey: req.IdempotencyKey,
		ParentTaskID:   req.ParentTaskID,
		ParentRunID:    req.ParentRunID,
		RetryPolicy:    normalizeRetryPolicy(req.RetryPolicy),
		AvailableAt:    req.AvailableAt.UTC(),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	s.tasks[id] = task
	return cloneTask(task), true, nil
}

func (s *MemoryStore) GetTask(_ context.Context, userID int64, taskID string) (Task, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[taskID]
	if !ok || task.UserID != userID {
		return Task{}, false, nil
	}
	return cloneTask(task), true, nil
}

func (s *MemoryStore) ListTasks(_ context.Context, userID int64, filter TaskListFilter) ([]Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	page := s.listTasksPageLocked(userID, filter)
	return page.Tasks, nil
}

func (s *MemoryStore) ListTasksPage(_ context.Context, userID int64, filter TaskListFilter) (TaskListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listTasksPageLocked(userID, filter), nil
}

func (s *MemoryStore) listTasksPageLocked(userID int64, filter TaskListFilter) TaskListPage {
	filter.Queue = strings.TrimSpace(filter.Queue)
	filter.Name = strings.TrimSpace(filter.Name)
	limit := normalizeTaskListLimit(filter.Limit)
	offset := normalizeTaskListOffset(filter.Offset)
	out := make([]Task, 0, len(s.tasks))
	for _, task := range s.tasks {
		if task.UserID != userID {
			continue
		}
		if filter.Queue != "" && task.Queue != filter.Queue {
			continue
		}
		if filter.Status != "" && task.Status != filter.Status {
			continue
		}
		if filter.Name != "" && task.Name != filter.Name {
			continue
		}
		out = append(out, cloneTask(task))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	total := int64(len(out))
	if offset > len(out) {
		offset = len(out)
	}
	end := offset + limit
	if end > len(out) {
		end = len(out)
	}
	return TaskListPage{
		Tasks:   out[offset:end],
		Limit:   limit,
		Offset:  offset,
		Total:   total,
		HasMore: end < len(out),
	}
}

func (s *MemoryStore) ListTaskEvents(_ context.Context, userID int64, taskID string, afterSequence int64) ([]Event, TaskStatus, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[taskID]
	if !ok || task.UserID != userID {
		return nil, "", false, nil
	}
	out := []Event{}
	for _, ev := range s.events {
		if ev.TaskID == taskID && ev.Sequence > afterSequence {
			out = append(out, cloneEvent(ev))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	return out, task.Status, true, nil
}

func (s *MemoryStore) ListTaskEventsNamed(ctx context.Context, userID int64, taskID string, names []string) ([]Event, error) {
	events, _, _, err := s.ListTaskEvents(ctx, userID, taskID, 0)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Concat([]Event{}, events), func(event Event) bool { return !slices.Contains(names, event.Name) }), nil
}

func (s *MemoryStore) ListTaskEventsPage(_ context.Context, userID int64, taskID string, filter EventListFilter) (EventPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[taskID]
	if !ok || task.UserID != userID {
		return EventPage{}, nil
	}
	events := s.collectTaskEvents(taskID)
	return buildMemoryEventPage(events, task.Status, filter), nil
}

func (s *MemoryStore) collectTaskEvents(taskID string) []Event {
	out := []Event{}
	for _, ev := range s.events {
		if ev.TaskID == taskID {
			out = append(out, cloneEvent(ev))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	return out
}

func (s *MemoryStore) AppendTaskEvent(ctx context.Context, taskID string, name string, payload map[string]any) (Event, error) {
	return s.appendTaskEvent(ctx, taskID, "", name, payload)
}

func (s *MemoryStore) AppendTaskEventOnce(ctx context.Context, taskID string, eventKey string, name string, payload map[string]any) (Event, error) {
	return s.appendTaskEvent(ctx, taskID, strings.TrimSpace(eventKey), name, payload)
}

func (s *MemoryStore) appendTaskEvent(ctx context.Context, taskID string, eventKey string, name string, payload map[string]any) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWriterLocked(ctx, taskID); err != nil {
		return Event{}, err
	}
	task, ok := s.tasks[taskID]
	if !ok {
		return Event{}, ErrTaskNotFound
	}
	if eventKey != "" {
		for _, ev := range s.events {
			if ev.TaskID == taskID && ev.EventKey == eventKey {
				return cloneEvent(ev), nil
			}
		}
	}
	return s.appendTaskEventLocked(task, eventKey, name, payload), nil
}

func (s *MemoryStore) appendTaskEventLocked(task Task, eventKey, name string, payload map[string]any) Event {
	taskID := task.ID
	seq := int64(1)
	for _, ev := range s.events {
		if ev.TaskID == taskID && ev.Sequence >= seq {
			seq = ev.Sequence + 1
		}
	}
	s.nextEventID++
	ev := Event{ID: s.nextEventID, TaskID: taskID, Queue: task.Queue, Name: name, Sequence: seq, EventKey: eventKey, Payload: cloneMap(payload), OccurredAt: time.Now().UTC()}
	s.events = append(s.events, ev)
	return cloneEvent(ev)
}

func (s *MemoryStore) EmitEvent(_ context.Context, userID int64, queue string, name string, payload map[string]any) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	queue = normalizeQueue(queue)
	name = strings.TrimSpace(name)
	s.nextEventID++
	ev := Event{ID: s.nextEventID, Queue: queue, Name: name, Payload: cloneMap(payload), OccurredAt: time.Now().UTC()}
	s.events = append(s.events, ev)
	for id, wait := range s.waits {
		task := s.tasks[wait.TaskID]
		if task.UserID != userID || task.Queue != queue || wait.Kind != WaitKindEvent || wait.EventName != name || wait.Status != "waiting" {
			continue
		}
		firedAt := ev.OccurredAt
		wait.Status = "fired"
		wait.FiredAt = &firedAt
		s.waits[id] = wait
		s.queueWaiterLocked(task.ID, firedAt)
		raw, _ := json.Marshal(payload)
		s.checkpoints[checkpointKey(task.ID, EventCheckpointKey(name))] = raw
	}
	return cloneEvent(ev), nil
}

func (s *MemoryStore) ReleaseRunsNotHeldBy(_ context.Context, workerID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	var released int64
	for runID, run := range s.runs {
		if run.Status != RunStatusRunning || run.WorkerID == workerID {
			continue
		}
		task := s.tasks[run.TaskID]
		if task.Status == TaskStatusRunning {
			task.Status = TaskStatusQueued
			task.UpdatedAt = now
			s.tasks[task.ID] = task
		}
		run.Status = RunStatusFailed
		run.Error = runReleasedError
		completedAt := now
		run.CompletedAt = &completedAt
		s.runs[runID] = run
		released++
	}
	return released, nil
}

func (s *MemoryStore) ClaimNext(_ context.Context, queues []string, workerID string, lease time.Duration) (Task, Run, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	queueSet := map[string]bool{}
	for _, q := range queues {
		queueSet[normalizeQueue(q)] = true
	}
	now := time.Now().UTC()
	for runID, run := range s.runs {
		if run.Status != RunStatusRunning || run.LeaseUntil.After(now) {
			continue
		}
		task := s.tasks[run.TaskID]
		if task.Status == TaskStatusRunning {
			task.Status = TaskStatusQueued
			task.UpdatedAt = now
			s.tasks[task.ID] = task
		}
		run.Status = RunStatusFailed
		run.Error = "lease expired"
		completedAt := now
		run.CompletedAt = &completedAt
		s.runs[runID] = run
	}
	var ids []string
	for id, task := range s.tasks {
		if !queueSet[task.Queue] || task.AvailableAt.After(now) {
			continue
		}
		if task.Status == TaskStatusQueued {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return Task{}, Run{}, false, nil
	}
	task := s.tasks[ids[0]]
	task.Status = TaskStatusRunning
	task.Attempt++
	task.UpdatedAt = now
	s.tasks[task.ID] = task
	s.nextRunID++
	run := Run{ID: fmt.Sprintf("drun_%d", s.nextRunID), TaskID: task.ID, Attempt: task.Attempt, Status: RunStatusRunning, WorkerID: workerID, LeaseUntil: now.Add(lease), StartedAt: now}
	s.runs[run.ID] = run
	return cloneTask(task), run, true, nil
}

func (s *MemoryStore) Heartbeat(ctx context.Context, taskID, runID, workerID string, leaseUntil time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, run, err := s.activeRunLocked(ctx, taskID, runID)
	if err != nil {
		return err
	}
	if run.WorkerID != workerID {
		return ErrStaleRun
	}
	run.LeaseUntil = leaseUntil.UTC()
	s.runs[runID] = run
	return nil
}

func (s *MemoryStore) activeRunLocked(ctx context.Context, taskID, runID string) (Task, Run, error) {
	task, ok := s.tasks[taskID]
	if !ok {
		return Task{}, Run{}, ErrTaskNotFound
	}
	if task.Status == TaskStatusCancelled {
		return Task{}, Run{}, ErrCancelled
	}
	run, ok := s.runs[runID]
	if !ok || run.TaskID != taskID || run.Status != RunStatusRunning || task.Status != TaskStatusRunning {
		return Task{}, Run{}, ErrStaleRun
	}
	return task, run, validateLease(ctx, taskID, runID, run.WorkerID, run.LeaseUntil)
}

func (s *MemoryStore) CompleteTask(ctx context.Context, taskID, runID string, result json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	task, run, err := s.activeRunLocked(ctx, taskID, runID)
	if err != nil {
		return err
	}
	task.Status = TaskStatusCompleted
	task.Result = append(json.RawMessage(nil), result...)
	task.CompletedAt = &now
	task.UpdatedAt = now
	s.tasks[taskID] = task
	run.Status = RunStatusCompleted
	run.CompletedAt = &now
	s.runs[runID] = run
	s.appendTaskEventLocked(task, "", "task_completed", map[string]any{"result": json.RawMessage(nullJSON(result))})
	s.wakeChildWaitsLocked(taskID, now)
	return nil
}

func (s *MemoryStore) FailTask(ctx context.Context, taskID, runID string, failure json.RawMessage, errText string, nextAttemptAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	task, run, err := s.activeRunLocked(ctx, taskID, runID)
	if err != nil {
		return err
	}
	run.Status = RunStatusFailed
	run.Error = errText
	run.CompletedAt = &now
	s.runs[runID] = run
	maxAttempts := task.RetryPolicy.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if !nextAttemptAt.IsZero() && task.Attempt < maxAttempts {
		task.Status = TaskStatusQueued
		task.AvailableAt = nextAttemptAt.UTC()
	} else {
		task.Status = TaskStatusFailed
		task.Failure = append(json.RawMessage(nil), failure...)
		task.Error = errText
		task.CompletedAt = &now
		s.appendTaskEventLocked(task, "", "task_failed", map[string]any{"status": "failed"})
		s.wakeChildWaitsLocked(taskID, now)
	}
	task.UpdatedAt = now
	s.tasks[taskID] = task
	return nil
}

func (s *MemoryStore) MarkTaskWaiting(ctx context.Context, taskID, runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	task, run, err := s.activeRunLocked(ctx, taskID, runID)
	if err != nil {
		return err
	}
	if s.wakeFiredDuringRunLocked(taskID, run) {
		// A wake-up landed while this run was still executing. The waker could
		// not requeue the task (it was still "running"), so parking it now
		// would strand it. Requeue instead and let the next attempt consume the
		// checkpointed answer.
		task.Status = TaskStatusQueued
		task.AvailableAt = now
	} else {
		task.Status = TaskStatusWaiting
	}
	task.UpdatedAt = now
	s.tasks[taskID] = task
	run.Status = RunStatusWaiting
	completed := now
	run.CompletedAt = &completed
	s.runs[runID] = run
	return nil
}

func (s *MemoryStore) wakeFiredDuringRunLocked(taskID string, run Run) bool {
	if run.ID == "" || run.TaskID != taskID {
		return false
	}
	for _, wait := range s.waits {
		if wait.TaskID != taskID || wait.Status != "fired" || wait.FiredAt == nil {
			continue
		}
		// Child waits are registered for this specific attempt, even on
		// retry. Two successive attempts can share a timestamp.
		if wait.Kind == WaitKindChild && wait.RunID != "" {
			if wait.RunID == run.ID {
				return true
			}
			continue
		}
		if !wait.FiredAt.Before(run.StartedAt) {
			return true
		}
	}
	return false
}

func (s *MemoryStore) CancelTask(ctx context.Context, userID int64, taskID string) error {
	_, err := s.CancelTaskTree(ctx, userID, taskID)
	return err
}

func (s *MemoryStore) CancelTaskTree(ctx context.Context, userID int64, taskID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWriterLocked(ctx, taskID); err != nil {
		return nil, err
	}
	taskIDs, err := s.cancelTaskTreeLocked(userID, taskID)
	if err != nil {
		return nil, err
	}
	return append([]string(nil), taskIDs...), nil
}

func (s *MemoryStore) cancelTaskTreeLocked(userID int64, taskID string) ([]string, error) {
	root, ok := s.tasks[taskID]
	if !ok || root.UserID != userID {
		return nil, ErrTaskNotFound
	}
	now := time.Now().UTC()
	taskIDs := s.descendantTaskIDsLocked(userID, taskID)
	cancelled := make([]string, 0, len(taskIDs))
	cancelledSet := map[string]bool{}
	for _, id := range taskIDs {
		task := s.tasks[id]
		if task.Status == TaskStatusCompleted || task.Status == TaskStatusCancelled {
			continue
		}
		task.Status = TaskStatusCancelled
		task.Error = "cancelled"
		task.CompletedAt = &now
		task.UpdatedAt = now
		s.tasks[id] = task
		cancelled = append(cancelled, id)
		cancelledSet[id] = true
		s.cancelRunsForTaskLocked(id, now)
		s.appendTaskEventLocked(task, "", "task_cancelled", map[string]any{"status": "cancelled"})
	}
	s.cancelWaitsForTasksLocked(cancelledSet, now)
	return cancelled, nil
}

func (s *MemoryStore) descendantTaskIDsLocked(userID int64, rootID string) []string {
	out := []string{rootID}
	for i := 0; i < len(out); i++ {
		parentID := out[i]
		for _, task := range s.tasks {
			if task.UserID == userID && task.ParentTaskID == parentID {
				out = append(out, task.ID)
			}
		}
	}
	return out
}

func (s *MemoryStore) cancelRunsForTaskLocked(taskID string, now time.Time) {
	for runID, run := range s.runs {
		if run.TaskID != taskID || run.Status == RunStatusCompleted || run.Status == RunStatusCancelled {
			continue
		}
		run.Status = RunStatusCancelled
		run.Error = "cancelled"
		run.CompletedAt = &now
		s.runs[runID] = run
	}
}

func (s *MemoryStore) cancelWaitsForTasksLocked(cancelledSet map[string]bool, now time.Time) {
	for id, wait := range s.waits {
		if wait.Status != "waiting" {
			continue
		}
		if cancelledSet[wait.TaskID] {
			wait.Status = "cancelled"
			wait.FiredAt = &now
			s.waits[id] = wait
			continue
		}
		if cancelledSet[wait.ChildTaskID] {
			wait.Status = "fired"
			wait.FiredAt = &now
			s.waits[id] = wait
			s.queueWaiterLocked(wait.TaskID, now)
		}
	}
}

func (s *MemoryStore) RetryTask(_ context.Context, userID int64, taskID string, resetCheckpoints bool) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[taskID]
	if !ok || task.UserID != userID {
		return Task{}, ErrTaskNotFound
	}
	if task.Status != TaskStatusFailed && task.Status != TaskStatusCancelled {
		return Task{}, ErrInvalidState
	}
	now := time.Now().UTC()
	task.Status = TaskStatusQueued
	task.Attempt = 0
	task.AvailableAt = now
	task.Result = nil
	task.Failure = nil
	task.Error = ""
	task.CompletedAt = nil
	task.UpdatedAt = now
	s.tasks[taskID] = task
	if resetCheckpoints {
		prefix := taskID + "\x00"
		for key := range s.checkpoints {
			if strings.HasPrefix(key, prefix) {
				delete(s.checkpoints, key)
			}
		}
	}
	for id, wait := range s.waits {
		if wait.TaskID == taskID && wait.Status == "waiting" {
			wait.Status = "cancelled"
			wait.FiredAt = &now
			s.waits[id] = wait
		}
	}
	s.appendTaskEventLocked(task, "", "task_retried", map[string]any{"reset_checkpoints": resetCheckpoints})
	return cloneTask(task), nil
}

func (s *MemoryStore) GetCheckpoint(_ context.Context, taskID, stepKey string) (json.RawMessage, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, ok := s.checkpoints[checkpointKey(taskID, stepKey)]
	if !ok {
		return nil, false, nil
	}
	return append(json.RawMessage(nil), raw...), true, nil
}

func (s *MemoryStore) SaveCheckpoint(ctx context.Context, taskID, stepKey string, value json.RawMessage) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[taskID]; !ok {
		return nil, ErrTaskNotFound
	}
	if err := s.checkWriterLocked(ctx, taskID); err != nil {
		return nil, err
	}
	key := checkpointKey(taskID, stepKey)
	if existing, ok := s.checkpoints[key]; ok {
		return append(json.RawMessage(nil), existing...), nil
	}
	s.checkpoints[key] = append(json.RawMessage(nil), value...)
	return append(json.RawMessage(nil), value...), nil
}

func (s *MemoryStore) CreateWait(ctx context.Context, wait Wait) (Wait, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, _, err := s.activeRunLocked(ctx, wait.TaskID, wait.RunID); err != nil {
		return Wait{}, err
	}
	now := time.Now().UTC()
	wait.CreatedAt = now
	if existing, ok := s.waits[wait.ID]; ok {
		// A child may have been retried since the last notification. Unlike
		// an event timeout, its fired wait can be armed again.
		if existing.Status != "cancelled" && wait.Kind != WaitKindChild {
			return existing, nil
		}
		wait.CreatedAt = existing.CreatedAt
	}
	wait.Status = nonEmpty(wait.Status, "waiting")
	wait.FiredAt = nil
	if wait.Kind == WaitKindChild {
		child, found := s.tasks[wait.ChildTaskID]
		if found && child.UserID == s.tasks[wait.TaskID].UserID && isTerminalTaskStatus(child.Status) {
			wait.Status, wait.FiredAt = "fired", &now
		}
	}
	s.waits[wait.ID] = wait
	return wait, nil
}

func (s *MemoryStore) GetWait(_ context.Context, waitID string) (Wait, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wait, ok := s.waits[waitID]
	return wait, ok, nil
}

func (s *MemoryStore) FireDueTimers(_ context.Context, now time.Time, limit int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for id, wait := range s.waits {
		if limit > 0 && count >= limit {
			break
		}
		if wait.Status != "waiting" || wait.WakeAt == nil || wait.WakeAt.After(now) {
			continue
		}
		if wait.Kind != WaitKindTimer && wait.Kind != WaitKindEvent {
			continue
		}
		firedAt := now.UTC()
		wait.Status = "fired"
		wait.FiredAt = &firedAt
		s.waits[id] = wait
		s.queueWaiterLocked(wait.TaskID, time.Now().UTC())
		count++
	}
	return count, nil
}

func (s *MemoryStore) WakeChildWaits(_ context.Context, childTaskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wakeChildWaitsLocked(childTaskID, time.Now().UTC())
	return nil
}

func (s *MemoryStore) wakeChildWaitsLocked(childTaskID string, now time.Time) {
	for id, wait := range s.waits {
		if wait.Kind != WaitKindChild || wait.ChildTaskID != childTaskID || wait.Status != "waiting" {
			continue
		}
		wait.Status = "fired"
		wait.FiredAt = &now
		s.waits[id] = wait
		s.queueWaiterLocked(wait.TaskID, now)
	}
}

// A live run consumes the wake in MarkTaskWaiting. Queuing it now would
// allow a second worker to claim it before the handler returns.
func (s *MemoryStore) queueWaiterLocked(id string, now time.Time) {
	task := s.tasks[id]
	if task.Status == TaskStatusWaiting {
		task.Status = TaskStatusQueued
		task.AvailableAt = now
		task.UpdatedAt = now
		s.tasks[id] = task
	}
}

// Activity counts unfinished roots and outstanding matching event waits.
func (s *MemoryStore) Activity(ctx context.Context, owner int64, queue, name, prefix string) (OwnerActivity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	matches := func(t Task) bool {
		if t.UserID != owner || t.Queue != queue || t.Name != name || t.ParentTaskID != "" {
			return false
		}
		return t.Status == TaskStatusQueued || t.Status == TaskStatusRunning || t.Status == TaskStatusWaiting
	}
	var result OwnerActivity
	for _, task := range s.tasks {
		if err := ctx.Err(); err != nil {
			return OwnerActivity{}, err
		}
		if task.UserID != owner {
			continue
		}
		switch task.Status {
		case TaskStatusQueued:
			result.Queued++
		case TaskStatusRunning:
			result.Running++
		case TaskStatusWaiting:
			result.Waiting++
		}
		if matches(task) {
			result.Tasks++
		}
	}
	for _, w := range s.waits {
		if err := ctx.Err(); err != nil {
			return OwnerActivity{}, err
		}
		if w.Kind == WaitKindEvent && w.Status == "waiting" && strings.HasPrefix(w.EventName, prefix) && matches(s.tasks[w.TaskID]) {
			result.PendingEvents++
		}
	}
	return result, ctx.Err()
}

func (s *MemoryStore) QueueStats(_ context.Context) ([]QueueStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	byQueue := map[string]*QueueStats{}
	for _, task := range s.tasks {
		stats := byQueue[task.Queue]
		if stats == nil {
			stats = &QueueStats{Queue: task.Queue}
			byQueue[task.Queue] = stats
		}
		switch task.Status {
		case TaskStatusQueued:
			stats.Queued++
		case TaskStatusRunning:
			stats.Running++
		case TaskStatusWaiting:
			stats.Waiting++
		case TaskStatusCompleted:
			stats.Completed++
		case TaskStatusFailed:
			stats.Failed++
		case TaskStatusCancelled:
			stats.Cancelled++
		}
	}
	out := make([]QueueStats, 0, len(byQueue))
	for _, stats := range byQueue {
		out = append(out, *stats)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Queue < out[j].Queue })
	return out, nil
}

func (s *MemoryStore) PruneTerminalTasks(_ context.Context, before time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before = before.UTC()
	deleted := map[string]bool{}
	for id, task := range s.tasks {
		if !isTerminalTaskStatus(task.Status) || task.CompletedAt == nil || !task.CompletedAt.Before(before) {
			continue
		}
		deleted[id] = true
		delete(s.tasks, id)
	}
	if len(deleted) == 0 {
		return 0, nil
	}
	for runID, run := range s.runs {
		if deleted[run.TaskID] {
			delete(s.runs, runID)
		}
	}
	for waitID, wait := range s.waits {
		if deleted[wait.TaskID] || deleted[wait.ChildTaskID] {
			delete(s.waits, waitID)
		}
	}
	for key := range s.checkpoints {
		taskID, _, ok := strings.Cut(key, "\x00")
		if ok && deleted[taskID] {
			delete(s.checkpoints, key)
		}
	}
	events := s.events[:0]
	for _, event := range s.events {
		if event.TaskID != "" && deleted[event.TaskID] {
			continue
		}
		events = append(events, event)
	}
	s.events = events
	return int64(len(deleted)), nil
}

func checkpointKey(taskID, stepKey string) string {
	return taskID + "\x00" + stepKey
}

func normalizeRetryPolicy(policy RetryPolicy) RetryPolicy {
	if policy.MaxAttempts <= 0 {
		policy.MaxAttempts = 3
	}
	return policy
}

func normalizeTaskListLimit(limit int) int {
	switch {
	case limit <= 0:
		return DefaultTaskListLimit
	case limit > MaxTaskListLimit:
		return MaxTaskListLimit
	default:
		return limit
	}
}

func normalizeTaskListOffset(offset int) int {
	if offset < 0 {
		return 0
	}
	return offset
}

func isTerminalTaskStatus(status TaskStatus) bool {
	return status == TaskStatusCompleted || status == TaskStatusFailed || status == TaskStatusCancelled
}

func buildMemoryEventPage(events []Event, status TaskStatus, filter EventListFilter) EventPage {
	limit := normalizeEventListLimit(filter.Limit)
	page := EventPage{Status: status, Found: true, Limit: limit}
	switch {
	case filter.BeforeSequence > 0:
		return memoryEventPageBefore(page, events, filter.BeforeSequence, limit)
	case filter.AfterSequence > 0:
		return memoryEventPageAfter(page, events, filter.AfterSequence, limit)
	default:
		return memoryEventPageLatest(page, events, limit)
	}
}

func memoryEventPageBefore(page EventPage, events []Event, beforeSequence int64, limit int) EventPage {
	end := len(events)
	for end > 0 && events[end-1].Sequence >= beforeSequence {
		end--
	}
	start := end - limit
	if start < 0 {
		start = 0
	}
	page.HasMoreBefore = start > 0
	page.HasMoreAfter = end < len(events)
	return withEventPageEvents(page, events[start:end])
}

func memoryEventPageAfter(page EventPage, events []Event, afterSequence int64, limit int) EventPage {
	start := 0
	for start < len(events) && events[start].Sequence <= afterSequence {
		start++
	}
	end := start + limit
	if end > len(events) {
		end = len(events)
	}
	page.HasMoreBefore = start > 0
	page.HasMoreAfter = end < len(events)
	return withEventPageEvents(page, events[start:end])
}

func memoryEventPageLatest(page EventPage, events []Event, limit int) EventPage {
	start := len(events) - limit
	if start < 0 {
		start = 0
	}
	page.HasMoreBefore = start > 0
	return withEventPageEvents(page, events[start:])
}

func cloneTask(task Task) Task {
	task.Params = cloneMap(task.Params)
	task.Headers = cloneMap(task.Headers)
	task.Result = append(json.RawMessage(nil), task.Result...)
	task.Failure = append(json.RawMessage(nil), task.Failure...)
	if task.CompletedAt != nil {
		t := *task.CompletedAt
		task.CompletedAt = &t
	}
	return task
}

func cloneEvent(event Event) Event {
	event.Payload = cloneMap(event.Payload)
	return event
}
