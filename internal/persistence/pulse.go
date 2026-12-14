package persistence

import (
	"context"
	"time"
)

// PulseRoom stores per-scope automation settings for scheduled agent runs.
type PulseRoom struct {
	RoomID               string    `json:"roomId"`
	RouteTarget          string    `json:"routeTarget,omitempty"`
	ProjectID            string    `json:"projectId,omitempty"`
	Enabled              bool      `json:"enabled"`
	Revision             int64     `json:"revision"`
	ActiveClaimToken     string    `json:"activeClaimToken,omitempty"`
	ActiveClaimUntil     time.Time `json:"activeClaimUntil"`
	LastPulseAttemptAt   time.Time `json:"lastPulseAttemptAt"`
	LastPulseCompletedAt time.Time `json:"lastPulseCompletedAt"`
	LastPulseSummary     string    `json:"lastPulseSummary,omitempty"`
	LastPulseError       string    `json:"lastPulseError,omitempty"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

// PulseTask stores a recurring automated agent run.
type PulseTask struct {
	ID                  string    `json:"id"`
	RoomID              string    `json:"roomId"`
	RouteTarget         string    `json:"routeTarget,omitempty"`
	Title               string    `json:"title"`
	Prompt              string    `json:"prompt"`
	ScheduleType        string    `json:"scheduleType,omitempty"`
	IntervalSeconds     int       `json:"intervalSeconds"`
	SpecificTime        string    `json:"specificTime,omitempty"`
	SpecificAt          time.Time `json:"specificAt"`
	Enabled             bool      `json:"enabled"`
	LastRunAt           time.Time `json:"lastRunAt"`
	LastResultSummary   string    `json:"lastResultSummary,omitempty"`
	ActiveDurableTaskID string    `json:"activeDurableTaskId,omitempty"`
	LastDurableTaskID   string    `json:"lastDurableTaskId,omitempty"`
	CreatedAt           time.Time `json:"createdAt"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

type RoomPulseCompletion struct {
	RoomID        string
	RouteTarget   string
	Token         string
	DurableTaskID string
	CompletedAt   time.Time
	Summary       string
	Error         string
	DueTaskIDs    []string
}

// PulseStore persists scope-scoped automation tasks used by the pulse loop.
type PulseStore interface {
	Init(ctx context.Context) error
	EnsureRoom(ctx context.Context, roomID, routeTarget string) (PulseRoom, error)
	GetRoom(ctx context.Context, roomID, routeTarget string) (PulseRoom, error)
	ListRooms(ctx context.Context, routeTarget string) ([]PulseRoom, error)
	UpsertRoom(ctx context.Context, room PulseRoom) (PulseRoom, error)
	ListTasks(ctx context.Context, roomID, routeTarget string) ([]PulseTask, error)
	UpsertTask(ctx context.Context, task PulseTask) (PulseTask, error)
	MarkTaskRunQueued(ctx context.Context, roomID, routeTarget, taskID, durableTaskID string) (PulseTask, error)
	DeleteTask(ctx context.Context, roomID, routeTarget, taskID string) error
	ClaimRoom(ctx context.Context, roomID, routeTarget, token string, leaseUntil time.Time) (bool, error)
	ClearRoomClaim(ctx context.Context, roomID, routeTarget, token string) error
	CompleteRoomPulse(ctx context.Context, completion RoomPulseCompletion) error
}
