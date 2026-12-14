package pulse

import (
	"strings"
	"testing"
	"time"

	"manifold/internal/persistence"
)

func TestEvaluateRoomMarksDueTasks(t *testing.T) {
	t.Parallel()

	svc := NewService()
	now := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	room := persistence.PulseRoom{RoomID: "local", RouteTarget: "manibot", Enabled: true}
	tasks := []persistence.PulseTask{
		{
			ID:              "task-due",
			RoomID:          room.RoomID,
			RouteTarget:     room.RouteTarget,
			Title:           "Check inbox",
			Prompt:          "Review new items",
			IntervalSeconds: 600,
			Enabled:         true,
			LastRunAt:       now.Add(-11 * time.Minute),
		},
		{
			ID:              "task-wait",
			RoomID:          room.RoomID,
			RouteTarget:     room.RouteTarget,
			Title:           "Review logs",
			Prompt:          "Check log anomalies",
			IntervalSeconds: 900,
			Enabled:         true,
			LastRunAt:       now.Add(-5 * time.Minute),
		},
	}

	plan := svc.EvaluateRoom(now, room, tasks, room.RouteTarget)
	if got := len(plan.DueTasks); got != 1 {
		t.Fatalf("expected 1 due task, got %d", got)
	}
	if plan.DueTasks[0].ID != "task-due" {
		t.Fatalf("expected task-due to be due, got %q", plan.DueTasks[0].ID)
	}
	if len(plan.Tasks) != 2 {
		t.Fatalf("expected 2 task statuses, got %d", len(plan.Tasks))
	}
	if !plan.Tasks[0].Due {
		t.Fatalf("expected first status to be due")
	}
	if plan.Tasks[1].Due {
		t.Fatalf("expected second status to be waiting")
	}
}

func TestBuildPromptIncludesTaskDetails(t *testing.T) {
	t.Parallel()

	svc := NewService()
	now := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	room := persistence.PulseRoom{RoomID: "local", RouteTarget: "manibot", Enabled: true, ProjectID: "project-1"}
	tasks := []persistence.PulseTask{{
		ID:              "task-1",
		RoomID:          room.RoomID,
		RouteTarget:     room.RouteTarget,
		Title:           "Prepare summary",
		Prompt:          "Collect updates and summarize them",
		IntervalSeconds: 300,
		Enabled:         true,
	}}

	plan := svc.EvaluateRoom(now, room, tasks, room.RouteTarget)
	prompt := svc.BuildPrompt(now, plan, 5*time.Minute)
	checks := []string{
		"[pulse mode]",
		"Route target: manibot",
		"Project ID: project-1",
		"route_target: manibot",
		"title: Prepare summary",
		"Collect updates and summarize them",
	}
	for _, check := range checks {
		if !strings.Contains(prompt, check) {
			t.Fatalf("expected prompt to contain %q, got %q", check, prompt)
		}
	}
}

func TestEvaluateRoomFiltersOtherBotsTasks(t *testing.T) {
	t.Parallel()

	svc := NewService()
	now := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	room := persistence.PulseRoom{RoomID: "local", RouteTarget: "gpt-bot", Enabled: true}
	tasks := []persistence.PulseTask{
		{ID: "task-gpt", RoomID: room.RoomID, RouteTarget: room.RouteTarget, Title: "GPT task", Prompt: "Do GPT work", IntervalSeconds: 60, Enabled: true},
		{ID: "task-other", RoomID: room.RoomID, RouteTarget: "manibot", Title: "Other task", Prompt: "Do code work", IntervalSeconds: 60, Enabled: true},
	}

	plan := svc.EvaluateRoom(now, room, tasks, room.RouteTarget)
	if len(plan.Tasks) != 1 {
		t.Fatalf("expected 1 visible task for bot, got %d", len(plan.Tasks))
	}
	if plan.Tasks[0].Task.ID != "task-gpt" {
		t.Fatalf("expected GPT task, got %q", plan.Tasks[0].Task.ID)
	}
}

func TestEvaluateRoomDailyTimeDueOncePerDay(t *testing.T) {
	t.Parallel()

	svc := NewService()
	room := persistence.PulseRoom{RoomID: "local", RouteTarget: "bot", Enabled: true}
	now := time.Date(2026, 5, 11, 9, 5, 0, 0, time.Local)
	tasks := []persistence.PulseTask{{
		ID:           "daily",
		RoomID:       room.RoomID,
		RouteTarget:  room.RouteTarget,
		Title:        "Daily check",
		Prompt:       "Check things",
		ScheduleType: ScheduleDailyTime,
		SpecificTime: "09:00",
		Enabled:      true,
		LastRunAt:    time.Date(2026, 5, 10, 9, 10, 0, 0, time.Local),
	}}

	plan := svc.EvaluateRoom(now, room, tasks, room.RouteTarget)
	if len(plan.DueTasks) != 1 || !plan.Tasks[0].Due {
		t.Fatalf("expected daily task to be due, got %#v", plan.Tasks)
	}

	tasks[0].LastRunAt = time.Date(2026, 5, 11, 9, 1, 0, 0, time.Local)
	plan = svc.EvaluateRoom(now, room, tasks, room.RouteTarget)
	if len(plan.DueTasks) != 0 || plan.Tasks[0].Due {
		t.Fatalf("expected daily task to run only once per day, got %#v", plan.Tasks)
	}
	if plan.Tasks[0].ScheduleLabel != "daily at 09:00 local time" {
		t.Fatalf("unexpected schedule label %q", plan.Tasks[0].ScheduleLabel)
	}
}

func TestEvaluateRoomWaitsForFirstSpecificSlot(t *testing.T) {
	t.Parallel()

	svc := NewService()
	now := time.Date(2026, 5, 11, 8, 0, 0, 0, time.Local)
	room := persistence.PulseRoom{RoomID: "local", RouteTarget: "bot", Enabled: true}
	tasks := []persistence.PulseTask{
		{ID: "daily", RoomID: room.RoomID, RouteTarget: room.RouteTarget, Title: "Daily", Prompt: "Daily", ScheduleType: ScheduleDailyTime, SpecificTime: "17:00", Enabled: true},
		{ID: "once", RoomID: room.RoomID, RouteTarget: room.RouteTarget, Title: "Once", Prompt: "Once", ScheduleType: ScheduleOnceAt, SpecificAt: now.Add(24 * time.Hour), Enabled: true},
	}

	plan := svc.EvaluateRoom(now, room, tasks, room.RouteTarget)
	if len(plan.DueTasks) != 0 || !plan.Tasks[0].NextRunAt.Equal(now.Add(9*time.Hour)) || !plan.Tasks[1].NextRunAt.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("future slots must wait for the configured time: %#v", plan.Tasks)
	}
	overdue := svc.EvaluateRoom(now.Add(34*time.Hour), room, tasks, room.RouteTarget)
	if len(overdue.DueTasks) != 2 {
		t.Fatalf("missed slots must run once: %+v", overdue)
	}
	room.Enabled = false
	if got := svc.EvaluateRoom(now.Add(34*time.Hour), room, tasks, room.RouteTarget); len(got.DueTasks) != 0 || !got.Tasks[0].NextRunAt.IsZero() || !got.Tasks[1].NextRunAt.IsZero() {
		t.Fatalf("paused: %+v", got)
	}
}

func TestEvaluateRoomOnceAtDoesNotRepeat(t *testing.T) {
	t.Parallel()

	svc := NewService()
	now := time.Date(2026, 5, 11, 8, 0, 0, 0, time.Local)
	room := persistence.PulseRoom{RoomID: "local", RouteTarget: "bot", Enabled: true}
	tasks := []persistence.PulseTask{{
		ID:           "once",
		RoomID:       room.RoomID,
		RouteTarget:  room.RouteTarget,
		Title:        "Once",
		Prompt:       "Once",
		ScheduleType: ScheduleOnceAt,
		SpecificAt:   now.Add(-time.Hour),
		Enabled:      true,
		LastRunAt:    now.Add(-30 * time.Minute),
	}}

	plan := svc.EvaluateRoom(now, room, tasks, room.RouteTarget)
	if len(plan.DueTasks) != 0 || plan.Tasks[0].Due {
		t.Fatalf("expected one-off task not to repeat, got %#v", plan.Tasks)
	}
}

func TestInvalidScheduleCannotTriggerActions(t *testing.T) {
	t.Parallel()
	for _, task := range []persistence.PulseTask{
		{Enabled: true, ScheduleType: "unsupported"},
		{Enabled: true, ScheduleType: ScheduleOnceAt},
		{Enabled: true, ScheduleType: ScheduleDailyTime, SpecificTime: "25:01"},
		{Enabled: true, IntervalSeconds: 1 << 62},
	} {
		got := buildTaskStatus(time.Now(), true, task)
		if got.Due || !got.NextRunAt.IsZero() {
			t.Errorf("unsafe fallback: %+v", got)
		}
	}
}

func TestDailySlotClockTransitions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		location, day string
		hour, minute  int
		want          string
	}{
		{"America/Chicago", "2026-03-08", 2, 30, "2026-03-08T03:00:00-05:00"},
		{"America/Chicago", "2026-11-01", 1, 30, "2026-11-01T01:30:00-05:00"},
		{"America/Chicago", "2026-11-01", 3, 0, "2026-11-01T03:00:00-06:00"},
		{"Europe/Berlin", "2026-10-25", 2, 30, "2026-10-25T02:30:00+02:00"},
		{"Australia/Lord_Howe", "2026-10-04", 2, 15, "2026-10-04T02:30:00+11:00"},
	} {
		zone, err := time.LoadLocation(tc.location)
		if err != nil {
			t.Fatal(err)
		}
		day, err := time.ParseInLocation(time.DateOnly, tc.day, zone)
		if err != nil {
			t.Fatal(err)
		}
		if got := dailySlot(day, tc.hour, tc.minute).Format(time.RFC3339); got != tc.want {
			t.Errorf("%s got %s want %s", tc.location, got, tc.want)
		}
	}
}
