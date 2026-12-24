package playground

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/playground/dataset"
	"manifold/internal/playground/eval"
	"manifold/internal/playground/experiment"
	"manifold/internal/playground/registry"
	"manifold/internal/playground/worker"
)

const interruptedRunError = "interrupted: the app closed before this run finished"

// localOwnerID is the single desktop owner of experiments and runs.
const localOwnerID int64 = 0

var (
	// ErrActiveRun indicates the service refuses to start another run while one is active for the same experiment.
	ErrActiveRun = errors.New("playground: experiment already has an active run")
	// ErrClosed is returned when a run is requested while the service shuts down.
	ErrClosed = errors.New("playground: shutting down")
	// ErrUnknownExperiment is returned when attempting to interact with an experiment that has not been registered.
	ErrUnknownExperiment = errors.New("playground: unknown experiment")
	// ErrAgentNotFound is returned when a configured agent runner cannot be found.
	ErrAgentNotFound = errors.New("playground: agent not found")
	// ErrAgentPaused is returned when a configured agent runner is paused.
	ErrAgentPaused = errors.New("playground: agent is paused")
	// ErrAgentRunnerUnavailable is returned when agent execution is configured but no validator/runner is available.
	ErrAgentRunnerUnavailable = errors.New("playground: agent runner unavailable")
)

// Service wires together the playground components and provides a cohesive
// interface for orchestration layers and HTTP handlers. The service is
// intentionally thin; business logic lives inside the dedicated packages.
type Service struct {
	cfg      Config
	registry *registry.Registry
	datasets *dataset.Service
	active   sync.Map // experiment ID -> admitted run or deletion
	planner  *experiment.Planner
	workers  worker.Executor
	evals    *eval.Runner
	store    RunStore

	// Runs outlive the request that starts them and end only with the service.
	lifetime context.Context
	stop     context.CancelFunc
	running  sync.WaitGroup
	closing  sync.Mutex
}

// RunStore captures the persistence requirements the service expects.
type RunStore interface {
	CreateExperiment(ctx context.Context, spec experiment.ExperimentSpec) (experiment.ExperimentSpec, error)
	GetExperiment(ctx context.Context, id string) (experiment.ExperimentSpec, bool, error)
	ListExperiments(ctx context.Context) ([]experiment.ExperimentSpec, error)
	CreateRun(ctx context.Context, run Run) (Run, error)
	UpdateRunStatus(ctx context.Context, id string, status RunStatus, endedAt time.Time, errMsg string, metrics map[string]float64) error
	AppendResults(ctx context.Context, runID string, results []RunResult) error
	ListRuns(ctx context.Context, experimentID string) ([]Run, error)
	ListRunResults(ctx context.Context, runID string) ([]RunResult, error)
	DeleteExperiment(ctx context.Context, id string) error
}

// AgentValidator validates experiment agent execution settings.
type AgentValidator interface {
	ValidateAgent(ctx context.Context, ownerID int64, name string) error
}

// Config tunes runtime aspects of the service.
type Config struct {
	MaxConcurrentShards int
	AgentValidator      AgentValidator
}

type Dependencies struct {
	Registry *registry.Registry
	Datasets *dataset.Service

	Planner *experiment.Planner
	Workers worker.Executor
	Evals   *eval.Runner
	Store   RunStore
}

// NewService assembles the playground service.
func NewService(cfg Config, deps Dependencies) *Service {
	lifetime, stop := context.WithCancel(context.Background())
	return &Service{
		lifetime: lifetime,
		stop:     stop,

		cfg:      cfg,
		registry: deps.Registry,
		datasets: deps.Datasets,

		planner: deps.Planner,
		workers: deps.Workers,
		evals:   deps.Evals,
		store:   deps.Store,
	}
}

// ListPrompts proxies prompt listing to the registry to keep handlers lean.
func (s *Service) ListPrompts(ctx context.Context, filter registry.ListFilter) ([]registry.Prompt, error) {
	return s.registry.ListPrompts(ctx, filter)
}

// CreatePrompt registers a new prompt in the registry and persists it.
func (s *Service) CreatePrompt(ctx context.Context, prompt registry.Prompt) (registry.Prompt, error) {
	return s.registry.CreatePrompt(ctx, prompt)
}

// CreatePromptVersion stores a new version for a prompt and returns the persisted value.
func (s *Service) CreatePromptVersion(ctx context.Context, promptID string, version registry.PromptVersion) (registry.PromptVersion, error) {
	return s.registry.CreatePromptVersion(ctx, promptID, version)
}

// GetPrompt fetches a prompt by ID.
func (s *Service) GetPrompt(ctx context.Context, id string) (registry.Prompt, bool, error) {
	return s.registry.GetPrompt(ctx, id)
}

// GetPromptVersion fetches a prompt version by ID.
func (s *Service) GetPromptVersion(ctx context.Context, id string) (registry.PromptVersion, bool, error) {
	return s.registry.GetPromptVersion(ctx, id)
}

// ListPromptVersions lists prompt versions.
func (s *Service) ListPromptVersions(ctx context.Context, promptID string) ([]registry.PromptVersion, error) {
	return s.registry.ListPromptVersions(ctx, promptID)
}

// DeletePrompt removes a prompt and associated versions.
func (s *Service) DeletePrompt(ctx context.Context, id string) error {
	return s.registry.DeletePrompt(ctx, id)
}

// RegisterDataset writes the dataset metadata and rows.
func (s *Service) RegisterDataset(ctx context.Context, ds dataset.Dataset, rows []dataset.Row) (dataset.Dataset, error) {
	return s.datasets.CreateDataset(ctx, ds, rows)
}

// UpdateDataset updates dataset metadata and rows.
func (s *Service) UpdateDataset(ctx context.Context, ds dataset.Dataset, rows []dataset.Row) (dataset.Dataset, error) {
	return s.datasets.UpdateDataset(ctx, ds, rows)
}

// ListDatasets returns dataset metadata for UI listing.
func (s *Service) ListDatasets(ctx context.Context) ([]dataset.Dataset, error) {
	return s.datasets.ListDatasets(ctx)
}

// GetDataset fetches a dataset and indicates whether it exists.
func (s *Service) GetDataset(ctx context.Context, id string) (dataset.Dataset, bool, error) {
	return s.datasets.GetDataset(ctx, id)
}

// DeleteDataset removes dataset metadata and rows.
func (s *Service) DeleteDataset(ctx context.Context, id string) error {
	return s.datasets.DeleteDataset(ctx, id)
}

// ListDatasetRows returns the current rows for the dataset's initial snapshot.
func (s *Service) ListDatasetRows(ctx context.Context, id string) ([]dataset.Row, error) {
	return s.datasets.ResolveSnapshotRows(ctx, id, "", "")
}

// CreateExperiment registers an experiment specification and persists it.
func (s *Service) CreateExperiment(ctx context.Context, spec experiment.ExperimentSpec) (experiment.ExperimentSpec, error) {
	spec.Execution = experiment.NormalizeExecution(spec.Execution)
	// The desktop has one local owner; a requested owner is never stored.
	spec.OwnerID = localOwnerID
	if err := s.validateExecution(ctx, spec.OwnerID, spec.Execution); err != nil {
		return experiment.ExperimentSpec{}, err
	}
	return s.store.CreateExperiment(ctx, spec)
}

// ListExperiments returns all experiment specifications persisted in the store.
func (s *Service) ListExperiments(ctx context.Context) ([]experiment.ExperimentSpec, error) {
	return s.store.ListExperiments(ctx)
}

// GetExperiment fetches a stored experiment specification.
func (s *Service) GetExperiment(ctx context.Context, id string) (experiment.ExperimentSpec, bool, error) {
	return s.store.GetExperiment(ctx, id)
}

// DeleteExperiment removes an experiment spec and associated runs/results.
func (s *Service) DeleteExperiment(ctx context.Context, id string) error {
	if _, loaded := s.active.LoadOrStore(id, struct{}{}); loaded {
		return ErrActiveRun
	}
	defer s.active.Delete(id)
	return s.store.DeleteExperiment(ctx, id)
}

// StartRun plans a run for an experiment and returns it while it executes in
// the background. Its progress and outcome are read from the run store.
func (s *Service) StartRun(ctx context.Context, experimentID string) (Run, error) {
	// Keep admission atomic without holding a lock over model calls.
	if _, loaded := s.active.LoadOrStore(experimentID, struct{}{}); loaded {
		return Run{}, ErrActiveRun
	}
	// The lock orders this against Close, which waits for every admitted run.
	s.closing.Lock()
	defer s.closing.Unlock()
	if s.lifetime.Err() != nil {
		s.active.Delete(experimentID)
		return Run{}, ErrClosed
	}
	spec, run, err := s.prepareRun(ctx, experimentID)
	if err != nil {
		s.active.Delete(experimentID)
		return Run{}, err
	}

	// Keep the request's values but not its cancellation: the client may stop
	// waiting long before the run is done.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	unhook := context.AfterFunc(s.lifetime, cancel)
	s.running.Go(func() {
		defer s.active.Delete(experimentID)
		defer cancel()
		defer unhook()
		s.execute(runCtx, spec, run)
	})
	return run, nil
}

func (s *Service) execute(ctx context.Context, spec experiment.ExperimentSpec, run Run) {
	results, err := s.executeRunPlan(ctx, spec, run)
	if err == nil {
		_, err = s.completeRun(ctx, spec, run, results)
	} else {
		_, err = s.failRun(ctx, run, err)
	}
	if err != nil {
		log.Warn().Err(err).Str("run_id", run.ID).Msg("playground_run_failed")
	}
}

// Wait blocks until no run is executing.
func (s *Service) Wait() { s.running.Wait() }

// Close stops executing runs, records them as interrupted and waits for them.
// No run starts afterwards.
func (s *Service) Close() {
	s.closing.Lock()
	s.stop()
	s.closing.Unlock()
	s.running.Wait()
}

func (s *Service) prepareRun(ctx context.Context, experimentID string) (experiment.ExperimentSpec, Run, error) {
	spec, ok, err := s.store.GetExperiment(ctx, experimentID)
	if err != nil {
		return experiment.ExperimentSpec{}, Run{}, err
	}
	if !ok {
		return experiment.ExperimentSpec{}, Run{}, ErrUnknownExperiment
	}
	spec.Execution = experiment.NormalizeExecution(spec.Execution)
	// Runs belong to the local owner even when an older stored spec names another.
	ownerID := localOwnerID
	if err := s.validateExecution(ctx, ownerID, spec.Execution); err != nil {
		return experiment.ExperimentSpec{}, Run{}, err
	}
	spec.OwnerID = ownerID

	runs, err := s.store.ListRuns(ctx, experimentID)
	if err != nil {
		return experiment.ExperimentSpec{}, Run{}, err
	}
	for _, r := range runs {
		if r.Status == RunStatusRunning || r.Status == RunStatusPending {
			return experiment.ExperimentSpec{}, Run{}, ErrActiveRun
		}
	}

	runID := worker.NewRunID()
	plan, enrichedSpec, err := s.planRun(ctx, spec)
	if err != nil {
		return experiment.ExperimentSpec{}, Run{}, err
	}
	spec = enrichedSpec

	now := time.Now().UTC()
	run := Run{
		ID:           runID,
		ExperimentID: experimentID,
		OwnerID:      ownerID,
		Plan:         plan,
		Execution:    experiment.CloneExecution(spec.Execution),
		Status:       RunStatusRunning,
		CreatedAt:    now,
		StartedAt:    now,
	}

	run, err = s.store.CreateRun(ctx, run)
	if err != nil {
		return experiment.ExperimentSpec{}, Run{}, err
	}

	return spec, run, nil
}

// executeRunPlan runs every task and saves each result as it arrives, so a
// failed, cancelled or interrupted run keeps what it finished.
func (s *Service) executeRunPlan(ctx context.Context, spec experiment.ExperimentSpec, run Run) ([]worker.Result, error) {
	var workerResults []worker.Result
	for _, shard := range run.Plan.Shards {
		for _, task := range worker.TasksFromShard(run.ID, spec, shard) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			res, execErr := s.workers.ExecuteTask(ctx, task)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if execErr != nil {
				res = worker.FailedResult(task, execErr)
			}
			if err := s.store.AppendResults(ctx, run.ID, []RunResult{RunResultFromWorker(res)}); err != nil {
				return nil, err
			}
			workerResults = append(workerResults, res)
		}
	}
	return workerResults, ctx.Err()
}

// completeRun scores the rows that produced output and closes the run. The run
// fails only when no row succeeded.
func (s *Service) completeRun(ctx context.Context, spec experiment.ExperimentSpec, run Run, workerResults []worker.Result) (Run, error) {
	var succeeded []worker.Result
	var firstFailure string
	for _, res := range workerResults {
		if res.Error == "" {
			succeeded = append(succeeded, res)
		} else if firstFailure == "" {
			firstFailure = res.Error
		}
	}
	failed := len(workerResults) - len(succeeded)
	if failed > 0 && len(succeeded) == 0 {
		return s.failRun(ctx, run, fmt.Errorf("all %d rows failed; first error: %s", failed, firstFailure))
	}

	metrics, scored, err := s.evals.Evaluate(ctx, spec, succeeded)
	if err != nil {
		return s.failRun(ctx, run, fmt.Errorf("evaluate run: %w", err))
	}
	if len(spec.Evaluators) > 0 {
		results := make([]RunResult, 0, len(scored))
		for _, res := range scored {
			results = append(results, RunResultFromWorker(res))
		}
		if err := s.store.AppendResults(ctx, run.ID, results); err != nil {
			return s.failRun(ctx, run, err)
		}
	}

	run.Status = RunStatusCompleted
	run.EndedAt = time.Now().UTC()
	run.Metrics = metrics
	if failed > 0 {
		run.Error = fmt.Sprintf("%d of %d rows failed; first error: %s", failed, len(workerResults), firstFailure)
	}
	if err := s.store.UpdateRunStatus(ctx, run.ID, run.Status, run.EndedAt, run.Error, run.Metrics); err != nil {
		return s.failRun(ctx, run, err)
	}
	return run, nil
}

// FailInterruptedRuns marks runs that an earlier process left pending or
// running as failed, so their experiments can run again. Call it only before
// the service accepts requests.
func (s *Service) FailInterruptedRuns(ctx context.Context) error {
	specs, err := s.store.ListExperiments(ctx)
	if err != nil {
		return err
	}
	for _, spec := range specs {
		runs, err := s.store.ListRuns(ctx, spec.ID)
		if err != nil {
			return err
		}
		for _, run := range runs {
			if run.Status != RunStatusRunning && run.Status != RunStatusPending {
				continue
			}
			if err := s.store.UpdateRunStatus(ctx, run.ID, RunStatusFailed, time.Now().UTC(), interruptedRunError, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// ListRuns returns existing runs for an experiment.
func (s *Service) ListRuns(ctx context.Context, experimentID string) ([]Run, error) {
	return s.store.ListRuns(ctx, experimentID)
}

func (s *Service) planRun(ctx context.Context, spec experiment.ExperimentSpec) (experiment.RunPlan, experiment.ExperimentSpec, error) {
	enriched, err := s.enrichVariants(ctx, spec)
	if err != nil {
		return experiment.RunPlan{}, experiment.ExperimentSpec{}, err
	}
	rows, err := s.datasets.ResolveSnapshotRows(ctx, enriched.DatasetID, enriched.SnapshotID, enriched.SliceExpr)
	if err != nil {
		return experiment.RunPlan{}, experiment.ExperimentSpec{}, err
	}
	plan, err := s.planner.Plan(ctx, enriched, rows)
	if err != nil {
		return experiment.RunPlan{}, experiment.ExperimentSpec{}, err
	}
	return plan, enriched, nil
}

func (s *Service) validateExecution(ctx context.Context, ownerID int64, execution *experiment.ExecutionConfig) error {
	execution = experiment.NormalizeExecution(execution)
	if execution == nil {
		return nil
	}
	if s.cfg.AgentValidator == nil {
		return ErrAgentRunnerUnavailable
	}
	return s.cfg.AgentValidator.ValidateAgent(ctx, ownerID, execution.AgentName)
}

func (s *Service) enrichVariants(ctx context.Context, spec experiment.ExperimentSpec) (experiment.ExperimentSpec, error) {
	enriched := spec
	enriched.Variants = make([]experiment.Variant, len(spec.Variants))
	copy(enriched.Variants, spec.Variants)
	for i, variant := range enriched.Variants {
		if variant.PromptTemplate != "" {
			continue
		}
		version, ok, err := s.registry.GetPromptVersion(ctx, variant.PromptVersionID)
		if err != nil {
			return experiment.ExperimentSpec{}, fmt.Errorf("load prompt version %s: %w", variant.PromptVersionID, err)
		}
		if !ok {
			return experiment.ExperimentSpec{}, fmt.Errorf("prompt version %s not found", variant.PromptVersionID)
		}
		variant.PromptTemplate = version.Template
		variant.Variables = version.Variables
		enriched.Variants[i] = variant
	}
	return enriched, nil
}

func (s *Service) failRun(ctx context.Context, run Run, err error) (Run, error) {
	run.Status = RunStatusFailed
	if errors.Is(err, context.Canceled) {
		run.Status = RunStatusCancelled
	}
	run.EndedAt = time.Now().UTC()
	run.Error = err.Error()
	if s.lifetime.Err() != nil {
		run.Status = RunStatusFailed
		run.Error = interruptedRunError
	}
	run.Metrics = nil
	// Keep owner values for the status update even after the client disconnects.
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if saveErr := s.store.UpdateRunStatus(save, run.ID, run.Status, run.EndedAt, run.Error, nil); saveErr != nil {
		return run, errors.Join(err, fmt.Errorf("persist terminal experiment status: %w", saveErr))
	}
	return run, err
}

// ListRunResults returns row-level outputs for a run.
func (s *Service) ListRunResults(ctx context.Context, runID string) ([]RunResult, error) {
	return s.store.ListRunResults(ctx, runID)
}

// RunResultFromWorker adapts worker results into the public RunResult type.
func RunResultFromWorker(res worker.Result) RunResult {
	return RunResult{
		ID:              res.ID,
		RunID:           res.RunID,
		RowID:           res.RowID,
		VariantID:       res.VariantID,
		PromptVersionID: res.PromptVersionID,
		Model:           res.Model,
		Rendered:        res.RenderedPrompt,
		Output:          res.Output,
		Tokens:          res.Tokens,
		Latency:         res.Latency,
		ProviderName:    res.ProviderName,
		Execution:       experiment.CloneExecution(res.Execution),
		Artifacts:       cloneStringMap(res.Artifacts),
		Scores:          cloneScores(res.Scores),
		Expected:        res.Expected,
		Reason:          res.Reason,
		Error:           res.Error,
	}
}

func cloneScores(in map[string]float64) map[string]float64 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]float64, len(in))
	maps.Copy(out, in)
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}
