package playground

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/playground/dataset"
	"manifold/internal/playground/eval"
	"manifold/internal/playground/experiment"
	"manifold/internal/playground/provider"
	"manifold/internal/playground/worker"
)

func TestStartRunValidatesUnknownAgent(t *testing.T) {
	t.Parallel()

	store := newFakePlaygroundStore()
	store.experiments["exp-1"] = experiment.ExperimentSpec{
		ID:        "exp-1",
		DatasetID: "dataset-1",
		Variants:  []experiment.Variant{{ID: "variant-1", PromptTemplate: "Hi"}},
		Execution: &experiment.ExecutionConfig{AgentName: "missing"},
	}
	service := NewService(
		Config{AgentValidator: fakeAgentValidator{err: ErrAgentNotFound}},
		Dependencies{
			Datasets: dataset.NewService(fakeDatasetStore{}),

			Planner: experiment.NewPlanner(experiment.PlannerConfig{}),
			Workers: worker.NewWorker(fakePlaygroundProvider{}, nil),
			Evals:   eval.NewRunner(eval.NewRegistry(), fakePlaygroundProvider{}),
			Store:   store,
		},
	)

	_, err := service.StartRun(context.Background(), "exp-1")
	require.ErrorIs(t, err, ErrAgentNotFound)
}

func TestStartRunValidatesPausedAgent(t *testing.T) {
	t.Parallel()

	store := newFakePlaygroundStore()
	store.experiments["exp-1"] = experiment.ExperimentSpec{
		ID:        "exp-1",
		DatasetID: "dataset-1",
		Variants:  []experiment.Variant{{ID: "variant-1", PromptTemplate: "Hi"}},
		Execution: &experiment.ExecutionConfig{AgentName: "paused"},
	}
	service := NewService(
		Config{AgentValidator: fakeAgentValidator{err: ErrAgentPaused}},
		Dependencies{
			Datasets: dataset.NewService(fakeDatasetStore{}),

			Planner: experiment.NewPlanner(experiment.PlannerConfig{}),
			Workers: worker.NewWorker(fakePlaygroundProvider{}, nil),
			Evals:   eval.NewRunner(eval.NewRegistry(), fakePlaygroundProvider{}),
			Store:   store,
		},
	)

	_, err := service.StartRun(context.Background(), "exp-1")
	require.ErrorIs(t, err, ErrAgentPaused)
}

func TestStartRunDirectProviderStillExecutes(t *testing.T) {
	t.Parallel()

	store := newFakePlaygroundStore()
	store.experiments["exp-1"] = experiment.ExperimentSpec{
		ID:        "exp-1",
		DatasetID: "dataset-1",
		Variants: []experiment.Variant{{
			ID:             "variant-1",
			Model:          "direct-model",
			PromptTemplate: "Hello {{name}}",
		}},
	}
	datasets := fakeDatasetStore{
		rows: []dataset.Row{{
			ID:     "row-1",
			Inputs: map[string]any{"name": "Ada"},
		}},
	}
	prov := fakePlaygroundProvider{}
	service := NewService(
		Config{},
		Dependencies{
			Datasets: dataset.NewService(datasets),

			Planner: experiment.NewPlanner(experiment.PlannerConfig{}),
			Workers: worker.NewWorker(prov, nil),
			Evals:   eval.NewRunner(eval.NewRegistry(), prov),
			Store:   store,
		},
	)

	run, err := service.StartRun(context.Background(), "exp-1")
	require.NoError(t, err)
	require.Equal(t, RunStatusCompleted, run.Status)
	require.Len(t, store.results[run.ID], 1)
	result := store.results[run.ID][0]
	require.Equal(t, "Hello Ada -> direct-model", result.Output)
	require.Equal(t, "direct-model", result.Model)
	require.Equal(t, "fake", result.ProviderName)
	require.Nil(t, result.Execution)
}

type fakeAgentValidator struct {
	err error
}

func (v fakeAgentValidator) ValidateAgent(context.Context, int64, string) error {
	return v.err
}

type fakePlaygroundProvider struct{}

func (fakePlaygroundProvider) Name() string { return "fake" }

func (fakePlaygroundProvider) Complete(_ context.Context, req provider.Request) (provider.Response, error) {
	return provider.Response{
		Output:       req.Prompt + " -> " + req.Model,
		Tokens:       7,
		ProviderName: "fake",
		Model:        req.Model,
	}, nil
}

type fakeDatasetStore struct {
	rows []dataset.Row
}

func (s fakeDatasetStore) CreateDataset(context.Context, dataset.Dataset) (dataset.Dataset, error) {
	return dataset.Dataset{}, nil
}

func (s fakeDatasetStore) UpdateDataset(context.Context, dataset.Dataset) (dataset.Dataset, error) {
	return dataset.Dataset{}, nil
}

func (s fakeDatasetStore) GetDataset(context.Context, string) (dataset.Dataset, bool, error) {
	return dataset.Dataset{}, false, nil
}

func (s fakeDatasetStore) ListDatasets(context.Context) ([]dataset.Dataset, error) {
	return nil, nil
}

func (s fakeDatasetStore) CreateSnapshot(context.Context, dataset.Snapshot, []dataset.Row) (dataset.Snapshot, error) {
	return dataset.Snapshot{}, nil
}

func (s fakeDatasetStore) ListSnapshotRows(context.Context, string, string) ([]dataset.Row, error) {
	return append([]dataset.Row(nil), s.rows...), nil
}

func (s fakeDatasetStore) DeleteDataset(context.Context, string) error {
	return nil
}

type fakePlaygroundStore struct {
	experiments map[string]experiment.ExperimentSpec
	runs        map[string][]Run
	results     map[string][]RunResult
}

func newFakePlaygroundStore() *fakePlaygroundStore {
	return &fakePlaygroundStore{
		experiments: make(map[string]experiment.ExperimentSpec),
		runs:        make(map[string][]Run),
		results:     make(map[string][]RunResult),
	}
}

func (s *fakePlaygroundStore) CreateExperiment(_ context.Context, spec experiment.ExperimentSpec) (experiment.ExperimentSpec, error) {
	s.experiments[spec.ID] = spec
	return spec, nil
}

func (s *fakePlaygroundStore) GetExperiment(_ context.Context, id string) (experiment.ExperimentSpec, bool, error) {
	spec, ok := s.experiments[id]
	return spec, ok, nil
}

func (s *fakePlaygroundStore) ListExperiments(context.Context) ([]experiment.ExperimentSpec, error) {
	out := make([]experiment.ExperimentSpec, 0, len(s.experiments))
	for _, spec := range s.experiments {
		out = append(out, spec)
	}
	return out, nil
}

func (s *fakePlaygroundStore) CreateRun(_ context.Context, run Run) (Run, error) {
	s.runs[run.ExperimentID] = append(s.runs[run.ExperimentID], run)
	return run, nil
}

func (s *fakePlaygroundStore) UpdateRunStatus(_ context.Context, id string, status RunStatus, endedAt time.Time, errMsg string, metrics map[string]float64) error {
	for expID, runs := range s.runs {
		for i := range runs {
			if runs[i].ID != id {
				continue
			}
			runs[i].Status = status
			runs[i].EndedAt = endedAt
			runs[i].Error = errMsg
			runs[i].Metrics = metrics
			s.runs[expID] = runs
			return nil
		}
	}
	return nil
}

func (s *fakePlaygroundStore) AppendResults(_ context.Context, runID string, results []RunResult) error {
	s.results[runID] = append(s.results[runID], results...)
	return nil
}

func (s *fakePlaygroundStore) ListRuns(_ context.Context, experimentID string) ([]Run, error) {
	return append([]Run(nil), s.runs[experimentID]...), nil
}

func (s *fakePlaygroundStore) ListRunResults(_ context.Context, runID string) ([]RunResult, error) {
	return append([]RunResult(nil), s.results[runID]...), nil
}

func (s *fakePlaygroundStore) DeleteExperiment(_ context.Context, id string) error {
	delete(s.experiments, id)
	delete(s.runs, id)
	return nil
}

type interruptingRunStore struct {
	*fakePlaygroundStore
	appendErr, terminalErr error
}

func (s interruptingRunStore) UpdateRunStatus(ctx context.Context, id string, status RunStatus, at time.Time, msg string, metrics map[string]float64) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if s.terminalErr != nil && status != RunStatusRunning {
		return s.terminalErr
	}
	return s.fakePlaygroundStore.UpdateRunStatus(ctx, id, status, at, msg, metrics)
}
func (s interruptingRunStore) AppendResults(ctx context.Context, id string, results []RunResult) error {
	if s.appendErr != nil {
		return s.appendErr
	}
	return s.fakePlaygroundStore.AppendResults(ctx, id, results)
}

type taskFunc func(context.Context, worker.Task) (worker.Result, error)

func (f taskFunc) ExecuteTask(ctx context.Context, task worker.Task) (worker.Result, error) {
	return f(ctx, task)
}

func TestInterruptedExperimentIsRetryable(t *testing.T) {
	for _, mode := range []string{"cancel", "late-success", "append", "terminal"} {
		t.Run(mode, func(t *testing.T) {
			store := &interruptingRunStore{fakePlaygroundStore: newFakePlaygroundStore()}
			store.experiments["exp"] = experiment.ExperimentSpec{ID: "exp", DatasetID: "d", Variants: []experiment.Variant{{ID: "one", Model: "fixture", PromptTemplate: "test"}}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			provider := fakePlaygroundProvider{}
			runErr := errors.New("write interrupted")
			if mode == "append" || mode == "terminal" {
				store.appendErr = runErr
			}
			if mode == "terminal" {
				store.terminalErr = errors.New("status unavailable")
			}
			service := NewService(Config{}, Dependencies{
				Datasets: dataset.NewService(fakeDatasetStore{rows: []dataset.Row{{ID: "a"}, {ID: "b"}}}),
				Planner:  experiment.NewPlanner(experiment.PlannerConfig{MaxRowsPerShard: 2}),
				Workers: taskFunc(func(ctx context.Context, task worker.Task) (worker.Result, error) {
					calls++
					if calls == 1 {
						switch mode {
						case "cancel":
							cancel()
							return worker.Result{}, ctx.Err()
						case "late-success":
							cancel()
						}
					}
					return worker.Result{RowID: task.Row.ID}, nil
				}), Evals: eval.NewRunner(eval.NewRegistry(), provider), Store: store,
			})
			run, err := service.StartRun(ctx, "exp")
			require.Error(t, err)
			if mode == "terminal" {
				require.ErrorIs(t, err, runErr)
				require.ErrorIs(t, err, store.terminalErr)
				return
			}
			require.NotEmpty(t, run.ID)
			saved := store.runs["exp"][0]
			if mode == "append" {
				require.ErrorIs(t, err, runErr)
				require.Equal(t, RunStatusFailed, saved.Status)
			} else {
				require.ErrorIs(t, err, context.Canceled)
				require.Equal(t, RunStatus("cancelled"), saved.Status)
				require.Equal(t, 1, calls)
			}
			require.False(t, saved.EndedAt.IsZero())
			require.Empty(t, store.results[run.ID])
			store.appendErr = nil
			retry, err := service.StartRun(t.Context(), "exp")
			require.NoError(t, err)
			require.Equal(t, RunStatusCompleted, retry.Status)
		})
	}
}

func TestExperimentAdmission(t *testing.T) {
	store := newFakePlaygroundStore()
	store.experiments["exp"] = experiment.ExperimentSpec{ID: "exp", DatasetID: "d", Variants: []experiment.Variant{{ID: "one", Model: "fixture", PromptTemplate: "test"}}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	svc := NewService(Config{}, Dependencies{
		Datasets: dataset.NewService(fakeDatasetStore{rows: []dataset.Row{{ID: "one"}}}), Planner: experiment.NewPlanner(experiment.PlannerConfig{}),
		Workers: taskFunc(func(ctx context.Context, _ worker.Task) (worker.Result, error) {
			close(started)
			<-ctx.Done()
			return worker.Result{}, ctx.Err()
		}),
		Store: store,
	})
	done := make(chan error, 1)
	go func() { _, err := svc.StartRun(ctx, "exp"); done <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("task did not start")
	}
	_, err := svc.StartRun(ctx, "exp")
	require.ErrorIs(t, err, ErrActiveRun)
	require.ErrorIs(t, svc.DeleteExperiment(ctx, "exp"), ErrActiveRun)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	require.NoError(t, svc.DeleteExperiment(t.Context(), "exp"))
}

type ownerRecordingValidator struct{ owners *[]int64 }

func (v ownerRecordingValidator) ValidateAgent(_ context.Context, owner int64, _ string) error {
	*v.owners = append(*v.owners, owner)
	return nil
}

func TestExperimentsAndRunsBelongToTheLocalOwner(t *testing.T) {
	t.Parallel()

	var owners []int64
	store := newFakePlaygroundStore()
	prov := fakePlaygroundProvider{}
	service := NewService(
		Config{AgentValidator: ownerRecordingValidator{owners: &owners}},
		Dependencies{
			Datasets: dataset.NewService(fakeDatasetStore{rows: []dataset.Row{{ID: "row-1", Inputs: map[string]any{"name": "Ada"}}}}),
			Planner:  experiment.NewPlanner(experiment.PlannerConfig{}),
			Workers:  worker.NewWorker(prov, nil),
			Evals:    eval.NewRunner(eval.NewRegistry(), prov),
			Store:    store,
		},
	)

	created, err := service.CreateExperiment(t.Context(), experiment.ExperimentSpec{
		ID: "requested", DatasetID: "dataset-1", OwnerID: 99,
		Variants:  []experiment.Variant{{ID: "v", Model: "m", PromptTemplate: "Hi"}},
		Execution: &experiment.ExecutionConfig{AgentName: "writer"},
	})
	require.NoError(t, err)
	require.Zero(t, created.OwnerID, "a requested owner is never stored")
	require.Zero(t, store.experiments["requested"].OwnerID)

	// An experiment stored by an older release under another owner still runs locally.
	store.experiments["older"] = experiment.ExperimentSpec{
		ID: "older", DatasetID: "dataset-1", OwnerID: 42,
		Variants: []experiment.Variant{{ID: "v", Model: "m", PromptTemplate: "Hi"}},
	}
	run, err := service.StartRun(t.Context(), "older")
	require.NoError(t, err)
	require.Zero(t, run.OwnerID)
	require.Zero(t, store.runs["older"][0].OwnerID)
	require.Equal(t, []int64{0}, owners)
}

func TestFailInterruptedRunsFreesTheExperiment(t *testing.T) {
	t.Parallel()

	store := newFakePlaygroundStore()
	store.experiments["exp"] = experiment.ExperimentSpec{ID: "exp", DatasetID: "d", Variants: []experiment.Variant{{ID: "one", Model: "fixture", PromptTemplate: "test"}}}
	store.runs["exp"] = []Run{
		{ID: "running", ExperimentID: "exp", Status: RunStatusRunning},
		{ID: "pending", ExperimentID: "exp", Status: RunStatusPending},
		{ID: "done", ExperimentID: "exp", Status: RunStatusCompleted},
	}
	service := NewService(Config{}, Dependencies{Store: store})

	require.NoError(t, service.FailInterruptedRuns(t.Context()))

	runs := store.runs["exp"]
	for _, run := range runs[:2] {
		require.Equal(t, RunStatusFailed, run.Status, run.ID)
		require.Equal(t, interruptedRunError, run.Error, run.ID)
		require.False(t, run.EndedAt.IsZero(), run.ID)
	}
	require.Equal(t, RunStatusCompleted, runs[2].Status)
	require.Empty(t, runs[2].Error)
}
