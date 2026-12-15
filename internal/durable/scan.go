package durable

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// rowScanner is the part of *sql.Row and *sql.Rows the scanners need.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(row rowScanner, task *Task) error {
	var params, headers, retryPolicy, result, failure []byte
	var completedAt *time.Time
	var status string
	if err := row.Scan(&task.ID, &task.Queue, &task.Name, &task.UserID, &params, &headers, &status, &task.IdempotencyKey, &task.ParentTaskID, &task.ParentRunID, &retryPolicy, &task.Attempt, &task.AvailableAt, &result, &failure, &task.Error, &task.CreatedAt, &task.UpdatedAt, &completedAt); err != nil {
		return err
	}
	task.Status = TaskStatus(status)
	_ = json.Unmarshal(params, &task.Params)
	_ = json.Unmarshal(headers, &task.Headers)
	_ = json.Unmarshal(retryPolicy, &task.RetryPolicy)
	task.RetryPolicy = normalizeRetryPolicy(task.RetryPolicy)
	if len(result) > 0 {
		task.Result = append(json.RawMessage(nil), result...)
	}
	if len(failure) > 0 {
		task.Failure = append(json.RawMessage(nil), failure...)
	}
	if completedAt != nil {
		t := completedAt.UTC()
		task.CompletedAt = &t
	}
	task.AvailableAt = task.AvailableAt.UTC()
	task.CreatedAt = task.CreatedAt.UTC()
	task.UpdatedAt = task.UpdatedAt.UTC()
	return nil
}

func scanEvent(row rowScanner) (Event, error) {
	var ev Event
	var payload []byte
	if err := row.Scan(&ev.ID, &ev.TaskID, &ev.Queue, &ev.Name, &ev.Sequence, &ev.EventKey, &payload, &ev.OccurredAt); err != nil {
		return Event{}, err
	}
	_ = json.Unmarshal(payload, &ev.Payload)
	ev.OccurredAt = ev.OccurredAt.UTC()
	return ev, nil
}
func reverseEvents(events []Event) {
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
}

func scanWait(row rowScanner) (Wait, error) {
	var wait Wait
	var kind string
	var wakeAt, firedAt *time.Time
	if err := row.Scan(&wait.ID, &wait.TaskID, &wait.RunID, &kind, &wait.EventName, &wait.ChildTaskID, &wakeAt, &wait.Status, &wait.CreatedAt, &firedAt); err != nil {
		return Wait{}, err
	}
	wait.Kind = WaitKind(kind)
	if wakeAt != nil {
		t := wakeAt.UTC()
		wait.WakeAt = &t
	}
	if firedAt != nil {
		t := firedAt.UTC()
		wait.FiredAt = &t
	}
	wait.CreatedAt = wait.CreatedAt.UTC()
	return wait, nil
}

func newID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

func nullJSON(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte(`{}`)
	}
	return raw
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func nonEmpty(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
