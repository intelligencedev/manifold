package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/warpp"

	"github.com/stretchr/testify/require"
)

const twoStageWorkflow = `{"document":{"id":"chain","name":"Chain",
 "nodes":[
 {"id":"first","type":"llm.generate","inputs":{"input":{"value":"start"}}},
 {"id":"second","type":"llm.generate","inputs":{"instruction":{"value":"original"},"input":{"from":"first.text"}}}],
 "outputs":{"out":{"from":"second.text"}}}}`

func startChain(t *testing.T, a *app) string {
	t.Helper()
	put := doWarppReq(t, a, http.MethodPut, "/api/warpp/workflows/chain", twoStageWorkflow)
	require.Equal(t, http.StatusCreated, put.Code, put.Body.String())
	post := doWarppReq(t, a, http.MethodPost, "/api/warpp/runs", `{"workflow_id":"chain"}`)
	require.Equal(t, http.StatusAccepted, post.Code, post.Body.String())
	var reply warppRunHTTPResponse
	require.NoError(t, json.Unmarshal(post.Body.Bytes(), &reply))
	require.NotEmpty(t, reply.RunID)
	return reply.RunID
}

type workflowProvider struct {
	llm.Provider
	respond func(context.Context, []llm.Message) (llm.Message, error)
}

func (p workflowProvider) Chat(ctx context.Context, m []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	return p.respond(ctx, m)
}

func TestLocalWorkflowJoinedOnQuit(t *testing.T) {
	a := newWarppTestApp()
	entered, stopped := make(chan struct{}), make(chan struct{})
	release, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.llm = workflowProvider{respond: func(ctx context.Context, _ []llm.Message) (llm.Message, error) {
		close(entered)
		defer close(stopped)
		select {
		case <-ctx.Done():
			return llm.Message{}, ctx.Err()
		case <-release.Done():
			return llm.Message{}, release.Err()
		}
	}}
	id := startChain(t, a)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("workflow did not start")
	}
	a.close()
	select {
	case <-stopped:
	default:
		t.Fatal("Quit returned before the workflow stopped")
	}
	_, status, found := a.warppState().GetRunEvents(systemUserID, id)
	require.True(t, found)
	require.Equal(t, warpp.StatusCancelled, status)
	late := doWarppReq(t, a, http.MethodPost, "/api/warpp/runs", `{"workflow_id":"chain"}`)
	require.Equal(t, http.StatusServiceUnavailable, late.Code)
}

func TestWorkflowResumeKeepsGraphAndFirstOutput(t *testing.T) {
	ctx := t.Context()
	store := durable.NewMemoryStore()
	client := durable.NewClient(store)
	workflows := newFakeWarppStore()
	a := newWarppTestApp()
	a.durableClient = client
	a.warpp = newWarppService(workflows, client)
	var calls []string
	a.llm = workflowProvider{respond: func(_ context.Context, m []llm.Message) (llm.Message, error) {
		calls = append(calls, m[0].Content)
		if len(calls) == 2 {
			return llm.Message{}, errors.New("interrupted stage")
		}
		if len(m) > 1 {
			return llm.Message{Content: m[0].Content + " " + m[1].Content}, nil
		}
		return llm.Message{Content: "checkpoint"}, nil
	}}
	id := startChain(t, a)
	claim := func() (context.Context, durable.Task, durable.Run) {
		task, run, ok, err := store.ClaimNext(ctx, []string{warppDurableQueue}, "test", time.Minute)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, id, task.ID)
		return durable.WithTaskContext(ctx, durable.TaskContext{Task: task, Run: run, Client: client, Store: store}), task, run
	}
	first, task, run := claim()
	_, err := a.runDurableWarppTask(first, task.Params)
	require.Error(t, err)
	require.NoError(t, store.FailTask(first, id, run.ID, nil, "interrupted", time.Now()))
	update := doWarppReq(t, a, http.MethodPut, "/api/warpp/workflows/chain", strings.Replace(twoStageWorkflow, "original", "changed", 1))
	require.Equal(t, http.StatusOK, update.Code)
	a.warpp = newWarppService(workflows, client)
	second, task, run := claim()
	result, err := a.runDurableWarppTask(second, task.Params)
	require.NoError(t, err)
	require.Equal(t, []string{"start", "original", "original"}, calls)
	require.Equal(t, "original checkpoint", result["outputs"].(map[string]any)["out"])
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	require.NoError(t, store.CompleteTask(second, id, run.ID, raw))
	a.warpp = newWarppService(workflows, client)
	get := doWarppReq(t, a, http.MethodGet, "/api/warpp/runs/"+id+"/events", "")
	require.Equal(t, http.StatusOK, get.Code)
	var snapshot struct {
		Status string
		Events []warpp.Event
	}
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &snapshot))
	require.Equal(t, warpp.StatusCompleted, snapshot.Status)
	require.NotEmpty(t, snapshot.Events)
	require.Equal(t, warpp.EventRunCompleted, snapshot.Events[len(snapshot.Events)-1].Type)
}

func TestWorkflowSubflowCheckpointsArePerInvocation(t *testing.T) {
	ctx := t.Context()
	store := durable.NewMemoryStore()
	client := durable.NewClient(store)
	a := newWarppTestApp()
	a.durableClient = client
	a.warpp = newWarppService(newFakeWarppStore(), client)
	saveDoc(t, a, linDoc("child"))
	const parent = `{"document":{"id":"parent","name":"Parent","settings":{"max_concurrency":1},
 "nodes":[
 {"id":"left","type":"flow.child","inputs":{"topic":{"value":"one"}}},
 {"id":"right","type":"flow.child","inputs":{"topic":{"value":"two"}}}],
 "outputs":{"left":{"from":"left.out"},"right":{"from":"right.out"}}}}`
	put := doWarppReq(t, a, http.MethodPut, "/api/warpp/workflows/parent", parent)
	require.Equal(t, http.StatusCreated, put.Code, put.Body.String())
	post := doWarppReq(t, a, http.MethodPost, "/api/warpp/runs", `{"workflow_id":"parent"}`)
	require.Equal(t, http.StatusAccepted, post.Code, post.Body.String())
	task, run, ok, err := store.ClaimNext(ctx, []string{warppDurableQueue}, "test", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	call := durable.WithTaskContext(ctx, durable.TaskContext{Task: task, Run: run, Store: store, Client: client})
	result, err := a.runDurableWarppTask(call, task.Params)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"left": "about one", "right": "about two"}, result["outputs"])
	events, _, _, err := client.ListEvents(ctx, systemUserID, task.ID, 0)
	require.NoError(t, err)
	terminals := 0
	for _, ev := range events {
		if ev.Name == "warpp."+string(warpp.EventRunCompleted) {
			terminals++
		}
	}
	require.Equal(t, 1, terminals, "subflows must not complete the parent stream")
}
