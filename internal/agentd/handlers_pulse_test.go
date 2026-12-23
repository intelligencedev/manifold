package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"manifold/internal/durable"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/pulse"
)

func TestPulseTaskHandlersLifecycle(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	a.pulseRuntime = newPulseRuntime(a, databases.NewMemoryPulseStore())

	createReq := httptest.NewRequest(http.MethodPost, "/api/pulse/tasks", strings.NewReader(`{"title":"Daily digest","prompt":"Summarize status","intervalSeconds":900,"enabled":true}`))
	createReq.Header.Set("Content-Type", "application/json")
	createResp := httptest.NewRecorder()
	a.pulseTasksHandler().ServeHTTP(createResp, createReq)
	if createResp.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", createResp.Code, createResp.Body.String())
	}
	var created pulseTaskResponse
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.RouteTarget != "" || created.IntervalSeconds != 900 {
		t.Fatalf("unexpected created task: %#v", created)
	}

	listReq := httptest.NewRequest(http.MethodGet, "/api/pulse/tasks", nil)
	listResp := httptest.NewRecorder()
	a.pulseTasksHandler().ServeHTTP(listResp, listReq)
	if listResp.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", listResp.Code, listResp.Body.String())
	}
	if got := listResp.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("list Cache-Control = %q, want no-store", got)
	}
	var listBody struct {
		Tasks []pulseTaskResponse `json:"tasks"`
	}
	if err := json.NewDecoder(listResp.Body).Decode(&listBody); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(listBody.Tasks) != 1 || listBody.Tasks[0].ID != created.ID {
		t.Fatalf("expected created task in list, got %#v", listBody.Tasks)
	}

	patchReq := httptest.NewRequest(http.MethodPatch, "/api/pulse/tasks/"+created.ID, strings.NewReader(`{"scheduleType":"daily_time","specificTime":"09:15"}`))
	patchReq.Header.Set("Content-Type", "application/json")
	patchResp := httptest.NewRecorder()
	a.pulseTaskDetailHandler().ServeHTTP(patchResp, patchReq)
	if patchResp.Code != http.StatusOK {
		t.Fatalf("patch status = %d, body = %s", patchResp.Code, patchResp.Body.String())
	}
	var patched pulseTaskResponse
	if err := json.NewDecoder(patchResp.Body).Decode(&patched); err != nil {
		t.Fatalf("decode patch response: %v", err)
	}
	if patched.ScheduleType != pulse.ScheduleDailyTime || patched.SpecificTime != "09:15" {
		t.Fatalf("unexpected patched task: %#v", patched)
	}

	disableReq := httptest.NewRequest(http.MethodPost, "/api/pulse/tasks/"+created.ID+"/disable", nil)
	disableResp := httptest.NewRecorder()
	a.pulseTaskDetailHandler().ServeHTTP(disableResp, disableReq)
	if disableResp.Code != http.StatusOK {
		t.Fatalf("disable status = %d, body = %s", disableResp.Code, disableResp.Body.String())
	}
	var disabled pulseTaskResponse
	if err := json.NewDecoder(disableResp.Body).Decode(&disabled); err != nil {
		t.Fatalf("decode disable response: %v", err)
	}
	if disabled.Enabled {
		t.Fatalf("expected task disabled, got %#v", disabled)
	}

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/pulse/tasks/"+created.ID, nil)
	deleteResp := httptest.NewRecorder()
	a.pulseTaskDetailHandler().ServeHTTP(deleteResp, deleteReq)
	if deleteResp.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, body = %s", deleteResp.Code, deleteResp.Body.String())
	}
}

func TestPulseTaskReceiverChangePersists(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	a.pulseRuntime = newPulseRuntime(a, databases.NewMemoryPulseStore())

	created, err := a.upsertPulseTask(t.Context(), "", pulseTaskUpsertRequest{
		RouteTarget: "orchestrator", Title: "Daily digest", Prompt: "Summarize status", ScheduleType: pulse.ScheduleDailyTime, SpecificTime: "09:00",
	})
	if err != nil {
		t.Fatalf("create pulse task: %v", err)
	}
	newReceiver := "news-agent"
	title, prompt, scheduleType, specificTime := created.Title, created.Prompt, created.ScheduleType, created.SpecificTime
	patched, err := a.patchPulseTask(t.Context(), created.ID, pulseTaskPatchRequest{
		RouteTarget: &newReceiver, Title: &title, Prompt: &prompt, ScheduleType: &scheduleType, SpecificTime: &specificTime,
	})
	if err != nil {
		t.Fatalf("change receiver: %v", err)
	}
	if patched.RouteTarget != newReceiver {
		t.Fatalf("patched receiver = %q, want %q", patched.RouteTarget, newReceiver)
	}
	tasks, err := a.pulseTaskResponses(t.Context())
	if err != nil {
		t.Fatalf("list pulse tasks: %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != created.ID || tasks[0].RouteTarget != newReceiver {
		t.Fatalf("receiver change not persisted: %#v", tasks)
	}
}

func TestPulseFailureDoesNotAppendToReservedConversation(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	a.pulseRuntime = newPulseRuntime(a, databases.NewMemoryPulseStore())
	ctx := t.Context()
	if _, err := a.pulseRuntime.store.EnsureRoom(ctx, pulse.LocalRoomID, ""); err != nil {
		t.Fatalf("ensure pulse room: %v", err)
	}
	task, err := a.pulseRuntime.store.UpsertTask(ctx, persistence.PulseTask{
		RoomID: pulse.LocalRoomID, Title: "Digest", Prompt: "Summarize", IntervalSeconds: 300, Enabled: true,
	})
	if err != nil {
		t.Fatalf("create pulse task: %v", err)
	}
	run := durablePulseRunParams{roomID: pulse.LocalRoomID, taskID: task.ID}
	if _, err := ensurePulseChatSession(ctx, a.chatStore, pulse.LocalRoomID, pulseAgentSessionID()); err != nil {
		t.Fatal(err)
	}
	if err := a.completeDurablePulseRun(ctx, "run-1", run, "", errors.New("provider unavailable")); err != nil {
		t.Fatalf("record failure: %v", err)
	}
	messages, err := a.chatStore.ListMessages(ctx, nil, pulseAgentSessionID(), 0)
	if err != nil || len(messages) != 0 {
		t.Fatalf("Pulse Agent failure message = %#v, error = %v", messages, err)
	}
}

// A durable record that no longer exists (pruned, or lost to a crash mid-run)
// must not leave the task pinned to an active run forever.
func TestPulseTaskWithMissingDurableRecordIsNotReportedActive(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	store := databases.NewMemoryPulseStore()
	a.pulseRuntime = newPulseRuntime(a, store)
	ctx := context.Background()

	if _, err := store.EnsureRoom(ctx, pulse.LocalRoomID, ""); err != nil {
		t.Fatalf("EnsureRoom() error = %v", err)
	}
	created, err := store.UpsertTask(ctx, persistence.PulseTask{
		RoomID:          pulse.LocalRoomID,
		Title:           "Daily digest",
		Prompt:          "Summarize status",
		IntervalSeconds: 900,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("UpsertTask() error = %v", err)
	}
	if _, err := store.MarkTaskRunQueued(ctx, pulse.LocalRoomID, "", created.ID, "durable-task-that-no-longer-exists"); err != nil {
		t.Fatalf("MarkTaskRunQueued() error = %v", err)
	}

	tasks, err := a.pulseTaskResponses(ctx)
	if err != nil {
		t.Fatalf("pulseTaskResponses() error = %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("expected 1 task, got %#v", tasks)
	}
	if tasks[0].ReviewRunID == "" || tasks[0].Due || tasks[0].ActiveRunID != "" || tasks[0].ActiveRunStatus != "" {
		t.Fatalf("expected no active run for a missing durable record, got %#v", tasks[0])
	}
}

// Once a run reaches a terminal state it is the task's last run, never its
// active one — otherwise the card would keep showing it as in flight.
func TestPulseTaskTerminalRunIsReportedAsLastRun(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	a.pulseRuntime = newPulseRuntime(a, databases.NewMemoryPulseStore())
	ctx := context.Background()

	createReq := httptest.NewRequest(http.MethodPost, "/api/pulse/tasks", strings.NewReader(`{"title":"Daily digest","prompt":"Summarize status","intervalSeconds":900,"enabled":true}`))
	createReq.Header.Set("Content-Type", "application/json")
	createResp := httptest.NewRecorder()
	a.pulseTasksHandler().ServeHTTP(createResp, createReq)
	if createResp.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", createResp.Code, createResp.Body.String())
	}
	var created pulseTaskResponse
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}

	runReq := httptest.NewRequest(http.MethodPost, "/api/pulse/tasks/"+created.ID+"/run-now", nil)
	runResp := httptest.NewRecorder()
	a.pulseTaskDetailHandler().ServeHTTP(runResp, runReq)
	if runResp.Code != http.StatusAccepted {
		t.Fatalf("run status = %d, body = %s", runResp.Code, runResp.Body.String())
	}
	var running pulseTaskResponse
	if err := json.NewDecoder(runResp.Body).Decode(&running); err != nil {
		t.Fatalf("decode run response: %v", err)
	}
	if running.ActiveRunID == "" {
		t.Fatalf("expected an active run right after run-now, got %#v", running)
	}

	if err := a.durableClient.Cancel(ctx, systemUserID, running.ActiveRunID); err != nil {
		t.Fatalf("cancel durable task: %v", err)
	}

	tasks, err := a.pulseTaskResponses(ctx)
	if err != nil {
		t.Fatalf("pulseTaskResponses() error = %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("expected 1 task, got %#v", tasks)
	}
	if tasks[0].ActiveRunID != "" {
		t.Fatalf("expected terminal run to clear the active run, got %#v", tasks[0])
	}
	if tasks[0].ReviewRunID == "" || tasks[0].Due {
		t.Fatal("interrupted task should require review")
	}
	if err := a.pulseRuntime.pollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if got := listPulseDurableTasks(t, a); len(got) != 1 {
		t.Fatalf("automatic replay after cancellation: %v", got)
	}
	for _, review := range []string{"", "stale", running.ActiveRunID} {
		req := httptest.NewRequest(http.MethodPost, "/api/pulse/tasks/"+created.ID+"/run-now", nil)
		req.Header.Set("X-Pulse-Reviewed-Run", review)
		res := httptest.NewRecorder()
		a.pulseTaskDetailHandler().ServeHTTP(res, req)
		if (res.Code == http.StatusAccepted) != (review == running.ActiveRunID) {
			t.Fatalf("review %q status %d", review, res.Code)
		}
	}
	if tasks[0].LastRunID != running.ActiveRunID || tasks[0].LastRunStatus != string(durable.TaskStatusCancelled) {
		t.Fatalf("expected terminal run reported as last run, got %#v", tasks[0])
	}
}

func TestPulseTaskRunNowEnqueuesDisabledTask(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	a.pulseRuntime = newPulseRuntime(a, databases.NewMemoryPulseStore())

	createReq := httptest.NewRequest(http.MethodPost, "/api/pulse/tasks", strings.NewReader(`{"title":"Daily digest","prompt":"Summarize status","intervalSeconds":900,"enabled":false}`))
	createReq.Header.Set("Content-Type", "application/json")
	createResp := httptest.NewRecorder()
	a.pulseTasksHandler().ServeHTTP(createResp, createReq)
	if createResp.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", createResp.Code, createResp.Body.String())
	}
	var created pulseTaskResponse
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}

	runReq := httptest.NewRequest(http.MethodPost, "/api/pulse/tasks/"+created.ID+"/run-now", nil)
	runResp := httptest.NewRecorder()
	a.pulseTaskDetailHandler().ServeHTTP(runResp, runReq)
	if runResp.Code != http.StatusAccepted {
		t.Fatalf("run status = %d, body = %s", runResp.Code, runResp.Body.String())
	}
	var runTask pulseTaskResponse
	if err := json.NewDecoder(runResp.Body).Decode(&runTask); err != nil {
		t.Fatalf("decode run response: %v", err)
	}
	if runTask.Enabled || runTask.ActiveRunID == "" || runTask.ActiveRunStatus != string(durable.TaskStatusQueued) {
		t.Fatalf("expected queued active durable run, got %#v", runTask)
	}
}

// Toggling a task must not move it in the list. Sorting on Enabled/Due made the
// card jump the moment it was clicked, which moved the button out from under
// the pointer and made the toggle look like it had done nothing.
func TestPulseTaskListOrderIsStableAcrossToggles(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	a.pulseRuntime = newPulseRuntime(a, databases.NewMemoryPulseStore())

	create := func(title string) pulseTaskResponse {
		body := `{"title":"` + title + `","prompt":"do the thing","intervalSeconds":900,"enabled":true}`
		req := httptest.NewRequest(http.MethodPost, "/api/pulse/tasks", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		a.pulseTasksHandler().ServeHTTP(resp, req)
		if resp.Code != http.StatusCreated {
			t.Fatalf("create %s: status %d, body %s", title, resp.Code, resp.Body.String())
		}
		var task pulseTaskResponse
		if err := json.NewDecoder(resp.Body).Decode(&task); err != nil {
			t.Fatalf("decode create %s: %v", title, err)
		}
		return task
	}

	titles := func() []string {
		req := httptest.NewRequest(http.MethodGet, "/api/pulse/tasks", nil)
		resp := httptest.NewRecorder()
		a.pulseTasksHandler().ServeHTTP(resp, req)
		var body struct {
			Tasks []pulseTaskResponse `json:"tasks"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode list: %v", err)
		}
		out := make([]string, 0, len(body.Tasks))
		for _, task := range body.Tasks {
			out = append(out, task.Title)
		}
		return out
	}

	first := create("Alpha")
	create("Bravo")
	create("Charlie")

	before := titles()
	if len(before) != 3 {
		t.Fatalf("expected 3 tasks, got %v", before)
	}

	toggle := func(action string) {
		req := httptest.NewRequest(http.MethodPost, "/api/pulse/tasks/"+first.ID+"/"+action, nil)
		resp := httptest.NewRecorder()
		a.pulseTaskDetailHandler().ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("%s: status %d, body %s", action, resp.Code, resp.Body.String())
		}
	}

	toggle("disable")
	if got := titles(); !reflect.DeepEqual(got, before) {
		t.Fatalf("order changed after disable: before=%v after=%v", before, got)
	}
	toggle("enable")
	if got := titles(); !reflect.DeepEqual(got, before) {
		t.Fatalf("order changed after enable: before=%v after=%v", before, got)
	}
}
