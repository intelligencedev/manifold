package agentd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"manifold/internal/config"
	"manifold/internal/durable"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/pulse"
)

func TestPulseRuntimePollOnceEnqueuesDurableTaskAndWorkerCompletesWithoutPostingFinalReply(t *testing.T) {
	t.Parallel()

	specialistServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"specialist response","tool_calls":[]}}]}`))
	}))
	defer specialistServer.Close()

	a := newSpecialistTestApp(t, specialistServer.URL, []config.SpecialistConfig{{
		Name:        "weather",
		Description: "Weather specialist",
		System:      "Respond as the weather specialist.",
		Model:       "spec-model",
	}})
	store := databases.NewMemoryPulseStore()
	ctx := context.Background()
	room, err := store.EnsureRoom(ctx, pulse.LocalRoomID, "weather")
	if err != nil {
		t.Fatalf("EnsureRoom() error = %v", err)
	}
	_, err = store.UpsertTask(ctx, persistence.PulseTask{
		RoomID:          room.RoomID,
		RouteTarget:     room.RouteTarget,
		Title:           "Check updates",
		Prompt:          "Review the latest updates.",
		IntervalSeconds: 60,
		Enabled:         true,
		LastRunAt:       time.Now().UTC().Add(-2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("UpsertTask() error = %v", err)
	}

	runtime := newPulseRuntime(a, store)
	runtime.interval = time.Minute
	runtime.lease = time.Minute
	if err := runtime.pollOnce(ctx); err != nil {
		t.Fatalf("pollOnce() error = %v", err)
	}

	queued := listPulseDurableTasks(t, a)
	if len(queued) != 1 {
		t.Fatalf("expected one durable pulse task, got %#v", queued)
	}
	if queued[0].Status != durable.TaskStatusQueued {
		t.Fatalf("expected queued durable task, got %#v", queued[0])
	}
	queuedTasks, err := store.ListTasks(ctx, room.RoomID, room.RouteTarget)
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if queuedTasks[0].ActiveDurableTaskID != queued[0].ID {
		t.Fatalf("expected active durable task id %q, got %#v", queued[0].ID, queuedTasks[0])
	}
	if err := runtime.pollOnce(ctx); err != nil {
		t.Fatalf("second pollOnce() error = %v", err)
	}
	if duplicateQueued := listPulseDurableTasks(t, a); len(duplicateQueued) != 1 {
		t.Fatalf("expected active durable run to prevent duplicate enqueue, got %#v", duplicateQueued)
	}

	runPulseDurableWorkerOnce(t, a)

	updatedRoom, err := store.GetRoom(ctx, room.RoomID, room.RouteTarget)
	if err != nil {
		t.Fatalf("GetRoom() error = %v", err)
	}
	if updatedRoom.LastPulseSummary != "specialist response" {
		t.Fatalf("expected stored pulse summary, got %q", updatedRoom.LastPulseSummary)
	}
	if updatedRoom.LastPulseError != "" {
		t.Fatalf("expected empty pulse error, got %q", updatedRoom.LastPulseError)
	}
	chatStore := a.chatStore.(*promptHandlerChatStore)
	scopeSessionID := pulseAgentSessionID()
	if _, ok := chatStore.sessions[scopeSessionID]; !ok {
		t.Fatalf("expected reserved pulse chat session %q to exist", scopeSessionID)
	}
	storeMessages := chatStore.messages[scopeSessionID]
	if len(storeMessages) < 2 {
		t.Fatalf("expected stored pulse chat turn in reserved session, got %#v", storeMessages)
	}
	if got := storeMessages[len(storeMessages)-2].Content; got != "Pulse run: Check updates" {
		t.Fatalf("expected readable Pulse run label, got %q", got)
	}
	if got := storeMessages[len(storeMessages)-1].Content; got != "specialist response" {
		t.Fatalf("expected stored pulse assistant response, got %q", got)
	}
	completedTasks, err := store.ListTasks(ctx, room.RoomID, room.RouteTarget)
	if err != nil {
		t.Fatalf("ListTasks(completed) error = %v", err)
	}
	if completedTasks[0].ActiveDurableTaskID != "" || completedTasks[0].LastDurableTaskID != queued[0].ID {
		t.Fatalf("expected completed durable linkage, got %#v", completedTasks[0])
	}
}

func TestPulseRuntimeRunsSameSpecialistTasksSeparatelyAndSequentially(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var active int
	var overlapped bool
	var requestBodies []string
	specialistServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		mu.Lock()
		active++
		if active > 1 {
			overlapped = true
		}
		requestBodies = append(requestBodies, string(body))
		mu.Unlock()

		time.Sleep(25 * time.Millisecond)

		mu.Lock()
		active--
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"specialist response","tool_calls":[]}}]}`))
	}))
	defer specialistServer.Close()

	a := newSpecialistTestApp(t, specialistServer.URL, []config.SpecialistConfig{{
		Name:        "weather",
		Description: "Weather specialist",
		System:      "Respond as the weather specialist.",
		Model:       "spec-model",
	}})
	store := databases.NewMemoryPulseStore()
	ctx := context.Background()
	room, err := store.EnsureRoom(ctx, pulse.LocalRoomID, "weather")
	if err != nil {
		t.Fatalf("EnsureRoom() error = %v", err)
	}
	firstTask, err := store.UpsertTask(ctx, persistence.PulseTask{
		ID:              "task-1",
		RoomID:          room.RoomID,
		RouteTarget:     room.RouteTarget,
		Title:           "First pulse task",
		Prompt:          "Run the first pulse task only.",
		IntervalSeconds: 60,
		Enabled:         true,
		LastRunAt:       time.Now().UTC().Add(-2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("UpsertTask(first) error = %v", err)
	}
	secondTask, err := store.UpsertTask(ctx, persistence.PulseTask{
		ID:              "task-2",
		RoomID:          room.RoomID,
		RouteTarget:     room.RouteTarget,
		Title:           "Second pulse task",
		Prompt:          "Run the second pulse task only.",
		IntervalSeconds: 60,
		Enabled:         true,
		LastRunAt:       time.Now().UTC().Add(-2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("UpsertTask(second) error = %v", err)
	}

	runtime := newPulseRuntime(a, store)
	runtime.interval = time.Minute
	runtime.lease = time.Minute
	if err := runtime.pollOnce(ctx); err != nil {
		t.Fatalf("pollOnce() error = %v", err)
	}
	queued := listPulseDurableTasks(t, a)
	if len(queued) != 2 {
		t.Fatalf("expected two queued durable pulse tasks, got %#v", queued)
	}

	runPulseDurableWorkerOnce(t, a)
	runPulseDurableWorkerOnce(t, a)

	mu.Lock()
	bodies := append([]string(nil), requestBodies...)
	gotOverlap := overlapped
	mu.Unlock()

	if gotOverlap {
		t.Fatalf("expected tasks assigned to one specialist to run sequentially")
	}
	if len(bodies) != 2 {
		t.Fatalf("expected two separate specialist requests, got %d", len(bodies))
	}
	if !strings.Contains(bodies[0], "First pulse task") || strings.Contains(bodies[0], "Second pulse task") {
		t.Fatalf("expected first request to contain only first task, got %s", bodies[0])
	}
	if !strings.Contains(bodies[1], "Second pulse task") || strings.Contains(bodies[1], "First pulse task") {
		t.Fatalf("expected second request to contain only second task, got %s", bodies[1])
	}

	tasks, err := store.ListTasks(ctx, room.RoomID, room.RouteTarget)
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	lastRunByID := map[string]time.Time{}
	for _, task := range tasks {
		lastRunByID[task.ID] = task.LastRunAt
	}
	if !lastRunByID[firstTask.ID].After(firstTask.LastRunAt) || !lastRunByID[secondTask.ID].After(secondTask.LastRunAt) {
		t.Fatalf("expected both tasks to be marked complete, got %#v", lastRunByID)
	}
}

func TestPulseRuntimeEnqueuesDifferentSpecialistTasks(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var requestBodies []string
	specialistServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		mu.Lock()
		requestBodies = append(requestBodies, string(body))
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"specialist response","tool_calls":[]}}]}`))
	}))
	defer specialistServer.Close()

	a := newSpecialistTestApp(t, specialistServer.URL, []config.SpecialistConfig{
		{
			Name:        "weather",
			Description: "Weather specialist",
			System:      "Respond as the weather specialist.",
			Model:       "weather-model",
		},
		{
			Name:        "planner",
			Description: "Planner specialist",
			System:      "Respond as the planner specialist.",
			Model:       "planner-model",
		},
	})
	store := databases.NewMemoryPulseStore()
	ctx := context.Background()
	weatherRoom, err := store.EnsureRoom(ctx, pulse.LocalRoomID, "weather")
	if err != nil {
		t.Fatalf("EnsureRoom(weather) error = %v", err)
	}
	plannerRoom, err := store.EnsureRoom(ctx, pulse.LocalRoomID, "planner")
	if err != nil {
		t.Fatalf("EnsureRoom(planner) error = %v", err)
	}
	for _, task := range []persistence.PulseTask{
		{
			RoomID:          weatherRoom.RoomID,
			RouteTarget:     weatherRoom.RouteTarget,
			Title:           "Weather pulse task",
			Prompt:          "Run the weather pulse task.",
			IntervalSeconds: 60,
			Enabled:         true,
			LastRunAt:       time.Now().UTC().Add(-2 * time.Minute),
		},
		{
			RoomID:          plannerRoom.RoomID,
			RouteTarget:     plannerRoom.RouteTarget,
			Title:           "Planner pulse task",
			Prompt:          "Run the planner pulse task.",
			IntervalSeconds: 60,
			Enabled:         true,
			LastRunAt:       time.Now().UTC().Add(-2 * time.Minute),
		},
	} {
		if _, err := store.UpsertTask(ctx, task); err != nil {
			t.Fatalf("UpsertTask(%s) error = %v", task.Title, err)
		}
	}

	runtime := newPulseRuntime(a, store)
	runtime.interval = time.Minute
	runtime.lease = time.Minute
	if err := runtime.pollOnce(ctx); err != nil {
		t.Fatalf("pollOnce() error = %v", err)
	}

	queued := listPulseDurableTasks(t, a)
	if len(queued) != 2 {
		t.Fatalf("expected two queued durable pulse tasks, got %#v", queued)
	}
	for _, task := range queued {
		if task.Status != durable.TaskStatusQueued {
			t.Fatalf("expected queued durable task, got %#v", task)
		}
	}
	runPulseDurableWorkerOnce(t, a)
	runPulseDurableWorkerOnce(t, a)

	mu.Lock()
	bodies := append([]string(nil), requestBodies...)
	mu.Unlock()

	if len(bodies) != 2 {
		t.Fatalf("expected two specialist requests, got %d", len(bodies))
	}
}

func listPulseDurableTasks(t *testing.T, a *app) []durable.Task {
	t.Helper()
	tasks, err := a.durableClient.ListTasks(context.Background(), systemUserID, durable.TaskListFilter{
		Queue: durablePulseQueue,
		Name:  durablePulseRunTaskName,
	})
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	return tasks
}

func runPulseDurableWorkerOnce(t *testing.T, a *app) {
	t.Helper()
	worker := durable.NewWorker(a.durableStore, a.durableClient, a.durableRegistry, durable.WorkerOptions{
		WorkerID: "pulse-test-worker",
	})
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
}

func TestRunPulseScopeDoesNotIncludeScopeChatHistory(t *testing.T) {
	t.Parallel()

	var requests []map[string]any
	specialistServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		requests = append(requests, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"pulse response","tool_calls":[]}}]}`))
	}))
	defer specialistServer.Close()

	a := newSpecialistTestApp(t, specialistServer.URL, []config.SpecialistConfig{{
		Name:        "weather",
		Description: "Weather specialist",
		System:      "Respond as the weather specialist.",
		Model:       "spec-model",
	}})
	ctx := context.Background()
	scopeSessionID := pulseSessionID(pulse.LocalRoomID)
	if _, err := ensurePulseChatSession(ctx, a.chatStore, pulse.LocalRoomID, scopeSessionID); err != nil {
		t.Fatalf("ensurePulseChatSession() error = %v", err)
	}
	if err := a.chatStore.AppendMessages(ctx, nil, scopeSessionID, []persistence.ChatMessage{
		{Role: "user", Content: "previous scope question"},
		{Role: "assistant", Content: "previous scope answer"},
	}, "", ""); err != nil {
		t.Fatalf("AppendMessages() error = %v", err)
	}

	result, err := a.runPulseScope(ctx, pulse.LocalRoomID, "weather", "", "run the scheduled pulse", "Weather")
	if err != nil {
		t.Fatalf("runPulseScope() error = %v", err)
	}
	if result != "pulse response" {
		t.Fatalf("expected pulse response, got %q", result)
	}
	if len(requests) != 1 {
		t.Fatalf("expected one provider request, got %d", len(requests))
	}
	encodedMessages, _ := json.Marshal(requests[0]["messages"])
	if strings.Contains(string(encodedMessages), "previous scope question") || strings.Contains(string(encodedMessages), "previous scope answer") {
		t.Fatalf("expected pulse request to exclude prior scope history, got %s", string(encodedMessages))
	}
	store := a.chatStore.(*promptHandlerChatStore)
	if got := store.messages[scopeSessionID][len(store.messages[scopeSessionID])-1].Content; got != "pulse response" {
		t.Fatalf("expected pulse response to be stored in the pulse session, got %q", got)
	}
}

func TestPulseOccurrenceIdentity(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 2, 8, 0, 0, 0, time.Local)
	for _, task := range []persistence.PulseTask{
		{ID: "once", SpecificAt: now},
		{ID: "daily", SpecificTime: "08:00"},
		{ID: "interval", IntervalSeconds: 60, LastRunAt: now.Add(-time.Hour)},
	} {
		key := func(at time.Time) string {
			return pulseRunIdempotencyKey(pulseRunReasonScheduled, "one", "target", task, at)
		}
		first := key(now)
		if key(now.Add(6*time.Hour)) != first {
			t.Errorf("%s duplicated on wake", task.ID)
		}
		task.LastRunAt = now.Add(time.Minute)
		if got := key(now.AddDate(0, 0, 1)); (got == first) != (task.ID == "once") {
			t.Errorf("wrong next occurrence for %s", task.ID)
		}
		manual := pulseRunIdempotencyKey(pulseRunReasonManual, "one", "target", task, now)
		if manual == pulseRunIdempotencyKey(pulseRunReasonManual, "one", "target", task, now) {
			t.Fatal("different manual requests collapsed")
		}
	}
}

func TestPulseReclaimCrossesEffectBoundaryOnce(t *testing.T) {
	for _, started := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			store := durable.NewMemoryStore()
			if _, _, err := store.SpawnTask(t.Context(), durable.SpawnRequest{UserID: systemUserID, Queue: durablePulseQueue, Name: durablePulseRunTaskName}); err != nil {
				t.Fatal(err)
			}
			claim := func(worker string) (context.Context, durable.TaskContext) {
				task, run, ok, err := store.ClaimNext(t.Context(), []string{durablePulseQueue}, worker, time.Minute)
				if !ok || err != nil {
					t.Fatalf("claim %v %v", ok, err)
				}
				tc := durable.TaskContext{Store: store, Task: task, Run: run}
				return durable.WithTaskContext(t.Context(), tc), tc
			}
			ctx, tc := claim("before")
			if started {
				if err := beginPulseEffect(ctx, tc); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(2 * time.Minute)
			next, reclaimed := claim("after")
			if err := beginPulseEffect(next, reclaimed); (err != nil) != started {
				t.Fatalf("effect started=%v, err=%v", started, err)
			}
			if err := beginPulseEffect(ctx, tc); err == nil {
				t.Fatal("expired attempt was admitted")
			}
		})
	}
}
