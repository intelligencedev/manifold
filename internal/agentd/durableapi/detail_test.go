package durableapi

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"manifold/internal/durable"
)

type failingLookup struct{ durable.Store }

func (failingLookup) GetTask(context.Context, int64, string) (durable.Task, bool, error) {
	return durable.Task{}, false, errors.New("disk unavailable")
}

func TestTaskDetailHandlerRejectsWrongMethodsAndPaths(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	task := h.spawn(t, owner)
	handler := TaskDetailHandler(h.deps)
	base := "/api/durable/tasks/"
	tests := []struct {
		method, path, body string
		code               int
	}{
		{http.MethodPost, base + task, "", http.StatusMethodNotAllowed},
		{http.MethodDelete, base + task + "/events", "", http.StatusMethodNotAllowed},
		{http.MethodGet, base + task + "/cancel", "", http.StatusMethodNotAllowed},
		{http.MethodGet, base + task + "/retry", "", http.StatusMethodNotAllowed},
		{http.MethodPost, base + task + "/pause", "", http.StatusNotFound},
		{http.MethodGet, base, "", http.StatusNotFound},
		{http.MethodGet, base + task + "/events/extra", "", http.StatusNotFound},
		{http.MethodPost, base + task + "/retry", `{"reset_checkpoints":`, http.StatusBadRequest},
	}
	for _, tc := range tests {
		res := serve(handler, tc.method, tc.path, tc.body)
		assert.Equal(t, tc.code, res.Code, tc.method+" "+tc.path)
	}
	assert.Empty(t, h.cancelled, "refused requests must not cancel anything")
	stored, found, err := h.store.GetTask(t.Context(), owner, task)
	assert.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, durable.TaskStatusQueued, stored.Status, "refused requests must not change the task")
}

func TestTaskDetailHandlerReportsStoreFailure(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deps.Store = failingLookup{h.store}
	res := serve(TaskDetailHandler(h.deps), http.MethodGet, "/api/durable/tasks/t1", "")
	assert.Equal(t, http.StatusTeapot, res.Code)
	assert.Equal(t, "store: disk unavailable\n", res.Body.String())
}
