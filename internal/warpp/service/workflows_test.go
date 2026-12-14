package service

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"manifold/internal/durable"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/tools"
	"manifold/internal/warpp"
	"manifold/internal/warpp/runtime"

	"github.com/stretchr/testify/require"
)

func localWorkflows(t *testing.T) (*Service, durable.Store) {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.Open(ctx, sqlite.Config{Path: filepath.Join(t.TempDir(), "local.db")})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := databases.NewSQLiteWarppStore(db)
	require.NoError(t, store.Init(ctx))
	tasks := durable.NewSQLiteStore(db)
	require.NoError(t, tasks.Init(ctx))
	state := runtime.New(store, durable.NewClient(tasks))
	s := New(Deps{State: state})
	return s.WithDeps(Deps{SaveWorkflow: func(ctx context.Context, uid int64, doc warpp.Document, c warpp.Canvas) (bool, error) {
		_, created, err := s.UpsertWorkflow(ctx, uid, doc, c)
		return created, err
	}, Chat: func(ctx context.Context, _, input, _ string) (string, error) {
		return "echo " + input, ctx.Err()
	}}), tasks
}

func exampleFlow(t *testing.T) warpp.Document {
	t.Helper()
	var doc warpp.Document
	require.NoError(t, json.Unmarshal([]byte(`{"id":"sample","name":"Sample","publish":{"tool":true},
 "nodes":[{"id":"answer","type":"llm.generate","inputs":{"input":{"value":"message"}}}],
 "outputs":{"reply":{"from":"answer.text"}}}`), &doc))
	return doc
}

func TestWorkflowAuthoringAndExecution(t *testing.T) {
	t.Parallel()
	s, _ := localWorkflows(t)
	ctx := t.Context()
	reg := tools.NewRegistry()
	s.RegisterAuthoringTools(reg)
	require.Len(t, reg.Schemas(), 5)
	for _, tool := range []tools.Tool{s.GetTool(), s.RunTool(), s.SaveTool(), s.ListTool(), s.CatalogTool()} {
		require.Equal(t, tool.Name(), tool.JSONSchema()["name"])
	}
	call := func(name string, body any, ok bool) map[string]any {
		t.Helper()
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reply, err := reg.Dispatch(ctx, name, raw)
		require.NoError(t, err)
		var data map[string]any
		require.NoError(t, json.Unmarshal(reply, &data))
		require.Equal(t, ok, data["ok"], "%s: %s", name, reply)
		return data
	}
	request := map[string]string{"id": "sample"}
	call("workflow_get", request, false)
	call("workflow_run", request, false)
	call("workflow_save", map[string]any{"document": warpp.Document{}}, false)
	doc := exampleFlow(t)
	call("workflow_save", map[string]any{"document": doc}, true)
	require.Len(t, call("workflow_list", nil, true)["workflows"], 1)
	require.NotEmpty(t, call("workflow_catalog", nil, true)["manifests"])
	require.NotNil(t, call("workflow_get", request, true)["document"])
	_, _, found, err := s.GetWorkflow(ctx, 42, doc.ID)
	require.NoError(t, err)
	require.False(t, found)
	require.Len(t, s.PublishedWorkflowManifests(ctx, 0), 1)
	_, resolved := s.SubflowResolver(ctx, 0)("flow.sample")
	require.True(t, resolved)
	reply := call("workflow_run", request, true)
	require.Equal(t, "echo message", reply["outputs"].(map[string]any)["reply"])
	events, status, found := s.GetRunEvents(0, reply["run_id"].(string))
	require.True(t, found)
	require.Equal(t, warpp.StatusCompleted, status)
	require.Equal(t, warpp.EventRunCompleted, events[len(events)-1].Type)
	names := s.SyncPublishedWorkflowTools(ctx, 0, reg, nil)
	require.Equal(t, []string{"warpp_sample"}, names)
	require.Len(t, reg.Schemas(), 6)
	require.Equal(t, reply["outputs"], call(names[0], nil, true)["outputs"])
	out, err := s.SubflowRunner(0, doc.ID)(ctx, warpp.RunnerCtx{Path: "parent"}, warpp.NodeInputs{})
	require.NoError(t, err)
	require.Equal(t, "echo message", out["reply"].Data)
	deleted, err := s.DeleteWorkflow(ctx, 0, doc.ID)
	require.NoError(t, err)
	require.True(t, deleted)
	call(names[0], nil, false)
	require.Empty(t, s.SyncPublishedWorkflowTools(ctx, 0, reg, names))
	require.Len(t, reg.Schemas(), 5)
}

func TestWorkflowEventsAndOwnership(t *testing.T) {
	t.Parallel()
	s, _ := localWorkflows(t)
	id := s.CreateRun(0, "one", nil)
	require.NotEmpty(t, id)
	require.True(t, s.AppendRunEvent(0, id, warpp.Event{Type: warpp.EventRunStarted}))
	history, ch, done, found := s.SubscribeRun(0, id)
	require.True(t, found)
	require.False(t, done)
	require.Len(t, history, 1)
	defer s.UnsubscribeRun(id, ch)
	require.False(t, s.AppendRunEvent(1, id, warpp.Event{Type: warpp.EventRunCancelled}))
	require.Equal(t, id, s.CreateRunWithID(0, "one", id, nil))
	require.Empty(t, s.CreateRunWithID(1, "one", id, nil))
	require.Empty(t, s.CreateRunWithID(0, "two", id, nil))
	require.True(t, s.AppendRunEvent(0, id, warpp.Event{Type: warpp.EventRunCompleted}))
	select {
	case ev := <-ch:
		require.Equal(t, int64(2), ev.Sequence)
	default:
		t.Fatal("subscriber missed terminal event")
	}
	_, _, _, found = s.SubscribeRun(1, id)
	require.False(t, found)
}

func TestWorkflowDurableReplay(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, tasks := localWorkflows(t)
	doc := exampleFlow(t)
	_, _, err := s.UpsertWorkflow(ctx, 0, doc, warpp.Canvas{})
	require.NoError(t, err)
	client := durable.NewClient(tasks)
	params := map[string]any{"workflow_id": doc.ID}
	spawn, err := client.Spawn(ctx, durable.SpawnRequest{Name: runtime.RunTask, Queue: runtime.Queue, Params: params})
	require.NoError(t, err)
	task, run, ok, err := tasks.ClaimNext(ctx, []string{runtime.Queue}, "local", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	attempt := durable.WithTaskContext(ctx, durable.TaskContext{Task: task, Run: run, Store: tasks, Client: client})
	_, err = s.RunDurableTask(ctx, params)
	require.ErrorContains(t, err, "task context")
	_, err = s.RunDurableTask(attempt, nil)
	require.ErrorContains(t, err, "workflow_id")
	result, err := s.RunDurableTask(attempt, params)
	require.NoError(t, err)
	require.Equal(t, spawn.TaskID, result["run_id"])
	require.Equal(t, warpp.StatusCompleted, result["status"])
	replay := s.WithDeps(Deps{Chat: func(context.Context, string, string, string) (string, error) { return "", errors.New("duplicate") }})
	_, err = s.DeleteWorkflow(ctx, 0, doc.ID)
	require.NoError(t, err)
	after, err := replay.RunDurableTask(attempt, params)
	require.NoError(t, err)
	require.Equal(t, result, after)
	canceled, stop := context.WithCancel(attempt)
	stop()
	_, err = s.RunDurableTask(canceled, params)
	require.Error(t, err)
}

func TestNestedWorkflowCannotReenterAnAncestor(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _ := localWorkflows(t)
	// An older or concurrently edited pair can bypass the authoring check.
	flow := func(id, ref string) warpp.Document {
		return warpp.Document{
			ID: id, Name: id, ProjectID: "local", Nodes: []warpp.Node{{ID: "child", Type: "flow." + ref}},
		}
	}
	a, b := flow("a", "b"), flow("b", "a")
	for _, doc := range []warpp.Document{a, b} {
		_, _, err := s.UpsertWorkflow(ctx, 0, doc, warpp.Canvas{})
		require.NoError(t, err)
	}
	require.True(t, warpp.HasErrors(s.CheckSubflowCycles(ctx, 0, a)))
	require.Empty(t, s.CheckSubflowCycles(ctx, 7, a))
	require.Empty(t, s.CheckSubflowCycles(ctx, 0, flow("outside", "a")))
	guard := errors.New("project opened more than once")
	var calls atomic.Int32
	nested := s.WithDeps(Deps{ProjectContext: func(ctx context.Context, owner int64, project, name string) (context.Context, error) {
		if calls.Add(1) > 2 {
			return nil, guard
		}
		return ctx, nil
	}})
	_, err := nested.ExecuteSync(ctx, 0, "a", nil)
	require.ErrorContains(t, err, "cycle")
	require.LessOrEqual(t, calls.Load(), int32(2))
}

func TestProjectFailureAndInvalidSubflow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _ := localWorkflows(t)
	failure := errors.New("project unavailable")
	scoped := s.WithDeps(Deps{ProjectContext: func(context.Context, int64, string, string) (context.Context, error) { return nil, failure }})
	doc := exampleFlow(t)
	doc.ProjectID = "missing"
	result, id, err := scoped.RunSync(ctx, 0, doc, nil)
	require.ErrorIs(t, err, failure)
	require.Equal(t, warpp.StatusFailed, result.Status)
	events, status, ok := s.GetRunEvents(0, id)
	require.True(t, ok)
	require.Equal(t, warpp.StatusFailed, status)
	require.Len(t, events, 2)
	require.Equal(t, warpp.EventRunFailed, events[1].Type)
	doc.Nodes[0].Type = "not.registered"
	_, id, err = s.RunSync(ctx, 0, doc, nil)
	require.ErrorContains(t, err, "validation failed")
	require.Empty(t, id)
	_, err = s.SubflowRunner(0, "missing")(ctx, warpp.RunnerCtx{}, warpp.NodeInputs{})
	require.ErrorContains(t, err, "unavailable")
}
