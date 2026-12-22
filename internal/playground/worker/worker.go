package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"manifold/internal/playground/artifacts"
	"manifold/internal/playground/dataset"
	"manifold/internal/playground/experiment"
	"manifold/internal/playground/provider"
	"manifold/internal/playground/registry"
)

// Task represents a unit of work for a worker.
type Task struct {
	RunID          string
	ShardID        string
	Variant        experiment.Variant
	Row            dataset.Row
	PromptTemplate string
	Variables      map[string]registry.VariableSchema
	ProjectID      string
	OwnerID        int64
	Execution      *experiment.ExecutionConfig
}

// Result contains the output from executing a task.
type Result struct {
	ID              string
	RunID           string
	ShardID         string
	RowID           string
	VariantID       string
	PromptVersionID string
	Model           string
	RenderedPrompt  string
	Output          string
	Tokens          int
	Latency         time.Duration
	ProviderName    string
	Execution       *experiment.ExecutionConfig
	Artifacts       map[string]string
	Expected        any
	Scores          map[string]float64
	// Reason explains a score, when the evaluator gives one.
	Reason string
	// Error is why the task produced no output.
	Error string
}

// FailedResult records a task that produced no output, so the rest of its run
// can continue.
func FailedResult(task Task, err error) Result {
	res := Result{
		ID:              uuid.NewString(),
		RunID:           task.RunID,
		ShardID:         task.ShardID,
		RowID:           task.Row.ID,
		VariantID:       task.Variant.ID,
		PromptVersionID: task.Variant.PromptVersionID,
		Model:           task.Variant.Model,
		Execution:       experiment.CloneExecution(task.Execution),
		Expected:        task.Row.Expected,
		Error:           err.Error(),
	}
	if prompt, renderErr := renderPrompt(task.PromptTemplate, task.Row.Inputs); renderErr == nil {
		res.RenderedPrompt = prompt.String()
	}
	return res
}

// Executor defines the worker behaviour required by the service.
type Executor interface {
	ExecuteTask(ctx context.Context, task Task) (Result, error)
}

// Prompt is a rendered task prompt. System is empty when the template placed
// every input itself, or when there is no template text.
type Prompt struct {
	System string
	User   string
}

// String joins the parts for callers that take a single message.
func (p Prompt) String() string {
	if p.System == "" {
		return p.User
	}
	return p.System + "\n\n" + p.User
}

// TaskRunner executes an already-rendered task prompt.
type TaskRunner interface {
	RunTask(ctx context.Context, task Task, prompt Prompt) (provider.Response, error)
}

// ProviderRunner executes tasks against a playground provider.
type ProviderRunner struct {
	provider provider.Provider
}

// NewProviderRunner adapts a provider into a task runner.
func NewProviderRunner(provider provider.Provider) *ProviderRunner {
	return &ProviderRunner{provider: provider}
}

// RunTask invokes the provider with the rendered prompt.
func (r *ProviderRunner) RunTask(ctx context.Context, task Task, prompt Prompt) (provider.Response, error) {
	return r.provider.Complete(ctx, provider.Request{
		Model:  task.Variant.Model,
		System: prompt.System,
		Prompt: prompt.User,
		Inputs: task.Row.Inputs,
		Params: task.Variant.Params,
	})
}

// Worker executes prompt rendering against a provider.
type Worker struct {
	runner    TaskRunner
	artifacts artifacts.Store
}

// NewWorker constructs a worker.
func NewWorker(provider provider.Provider, artifacts artifacts.Store) *Worker {
	return NewWorkerWithRunner(NewProviderRunner(provider), artifacts)
}

// NewWorkerWithRunner constructs a worker with a custom task runner.
func NewWorkerWithRunner(runner TaskRunner, artifacts artifacts.Store) *Worker {
	return &Worker{runner: runner, artifacts: artifacts}
}

// ExecuteTask renders the prompt, invokes the provider, and persists artifacts.
func (w *Worker) ExecuteTask(ctx context.Context, task Task) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	prompt, err := renderPrompt(task.PromptTemplate, task.Row.Inputs)
	if err != nil {
		return Result{}, fmt.Errorf("render template: %w", err)
	}

	resp, err := w.runner.RunTask(ctx, task, prompt)
	if err != nil {
		return Result{}, fmt.Errorf("provider execute: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	resultID := uuid.NewString()
	ares := make(map[string]string)
	if w.artifacts != nil {
		artifactName := resultID + ".txt"
		path, storeErr := w.artifacts.Save(ctx, task.RunID, artifacts.Artifact{
			Name:        artifactName,
			ContentType: "text/plain",
			Bytes:       []byte(resp.Output),
		})
		if storeErr != nil {
			return Result{}, fmt.Errorf("save response artifact: %w", storeErr)
		}
		ares[artifactName] = path
	}

	model := resp.Model
	if model == "" {
		model = task.Variant.Model
	}

	return Result{
		ID:              resultID,
		RunID:           task.RunID,
		ShardID:         task.ShardID,
		RowID:           task.Row.ID,
		VariantID:       task.Variant.ID,
		PromptVersionID: task.Variant.PromptVersionID,
		Model:           model,
		RenderedPrompt:  prompt.String(),
		Output:          resp.Output,
		Tokens:          resp.Tokens,
		Latency:         resp.Latency,
		ProviderName:    resp.ProviderName,
		Execution:       experiment.CloneExecution(task.Execution),
		Artifacts:       ares,
		Expected:        task.Row.Expected,
	}, nil
}

// renderPrompt fills the template. Inputs the template does not mention would
// otherwise be lost, so they become the user message and the template becomes
// the system prompt.
func renderPrompt(template string, inputs map[string]any) (Prompt, error) {
	rendered, err := renderTemplate(template, inputs)
	if err != nil {
		return Prompt{}, err
	}
	var unused []string
	for _, key := range slices.Sorted(maps.Keys(inputs)) {
		if !strings.Contains(template, "{{"+key+"}}") {
			unused = append(unused, key)
		}
	}
	if len(unused) == 0 {
		return Prompt{User: rendered}, nil
	}
	lines := make([]string, len(unused))
	for i, key := range unused {
		lines[i] = inputText(inputs[key])
		if len(unused) > 1 {
			lines[i] = key + ": " + lines[i]
		}
	}
	message := strings.Join(lines, "\n")
	if strings.TrimSpace(rendered) == "" {
		return Prompt{User: message}, nil
	}
	return Prompt{System: rendered, User: message}, nil
}

func inputText(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}

func renderTemplate(template string, inputs map[string]any) (string, error) {
	rendered := template
	for key, value := range inputs {
		placeholder := fmt.Sprintf("{{%s}}", key)
		rendered = strings.ReplaceAll(rendered, placeholder, fmt.Sprintf("%v", value))
	}
	if strings.Contains(rendered, "{{") {
		return "", fmt.Errorf("unbound placeholders remain in template")
	}
	return rendered, nil
}

// NewRunID generates an identifier for runs.
func NewRunID() string {
	return uuid.NewString()
}

// TasksFromShard expands a shard into concrete tasks.
func TasksFromShard(runID string, spec experiment.ExperimentSpec, shard experiment.Shard) []Task {
	tasks := make([]Task, 0, len(shard.Rows)*len(shard.Variants))
	for _, row := range shard.Rows {
		for _, variant := range shard.Variants {
			tasks = append(tasks, Task{
				RunID:          runID,
				ShardID:        shard.ID,
				Variant:        variant,
				Row:            row,
				PromptTemplate: variant.PromptTemplate,
				Variables:      variant.Variables,
				ProjectID:      spec.ProjectID,
				OwnerID:        spec.OwnerID,
				Execution:      experiment.CloneExecution(spec.Execution),
			})
		}
	}
	return tasks
}
