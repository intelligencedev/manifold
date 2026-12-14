package agentd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/mass"
)

// A local executor, evaluator and optimizer keep every phase deterministic.
type massFixture struct {
	calls atomic.Int32
	pause func(context.Context) error
}

func (f *massFixture) Name() string { return "fixture" }
func (f *massFixture) Execute(ctx context.Context, req mass.ExecuteRequest) (mass.RunResult, error) {
	n := f.calls.Add(1)
	if f.pause != nil {
		if err := f.pause(ctx); err != nil {
			return mass.RunResult{}, err
		}
	}
	answer := fmt.Sprintf("result-%d", n)
	return mass.RunResult{Workspace: mass.Workspace{Report: answer}, Tokens: 8, Trajectory: mass.Trajectory{ID: answer, Conversations: []mass.Conversation{{Agent: "orchestrator", Tokens: 8, Messages: []llm.Message{{Role: "system", Content: "test"}, {Role: "user", Content: mass.RenderWorkflowText(req.Spec, req.Task.Prompt)}, {Role: "assistant", Content: answer}}}}}}, nil
}
func (f *massFixture) Revise(_ context.Context, r mass.OptimizerRequest) (mass.WorkflowSpec, []mass.Diagnostic, error) {
	r.Spec.Version++
	return r.Spec, nil, nil
}
func (f *massFixture) Compare(_ context.Context, _ mass.Task, a, b mass.Workspace) (mass.Preference, error) {
	w := mass.WinnerB
	if a.Report > b.Report {
		w = mass.WinnerA
	}
	return mass.Preference{Winner: w, Confidence: 1}, nil
}

func massDesktopFixture(t *testing.T, f *massFixture) *app {
	t.Helper()
	a := &app{cfg: &config.Config{Workdir: t.TempDir()}, massRuntime: newMassRuntime(), singleUser: true}
	champion := mass.SeedWorkflow()
	study := &mass.Study{ID: "fixture", Task: mass.Task{ID: "task", Prompt: "synthetic question"}, Champion: &champion}
	store := a.massStoreFor(systemUserID)
	p := mass.NewPipeline(study, mass.SearchDeps{Store: store, Executor: f, Evaluator: f, Optimizer: f}, mass.PipelineConfig{
		Search:  mass.SearchConfig{MaxIterations: 1, ComparisonsPerMatch: 1},
		Collect: mass.CollectConfig{SeedsPerTask: 3, MaxConcurrency: 1},
		Select:  mass.SelectConfig{TrainPerTask: 2, ValPerTask: 1},
	})
	require.NoError(t, store.SaveStudy(t.Context(), *study))
	a.massRuntime.pipelines[massKey(systemUserID, study.ID)] = p
	return a
}

func massAction(a *app, method, suffix string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	a.massStudyDetailHandler()(rr, httptest.NewRequest(method, "/api/mass/studies/fixture"+suffix, nil))
	return rr
}

func TestMassDesktopStudy(t *testing.T) {
	t.Parallel()
	f := &massFixture{}
	a := massDesktopFixture(t, f)
	defer a.close()
	for _, phase := range []string{"plan", "search", "collect", "rank", "select", "render", "export", "report"} {
		t.Run(phase, func(t *testing.T) {
			rr := massAction(a, http.MethodPost, "/advance?phase="+phase)
			require.Contains(t, []int{200, 202}, rr.Code, rr.Body.String())
			var d struct {
				Running, LastError, LastPhase string
				Report                        map[string]any
				LastResult                    json.RawMessage
			}
			require.Eventually(t, func() bool {
				fresh := massAction(a, http.MethodGet, "")
				return fresh.Code == 200 && json.Unmarshal(fresh.Body.Bytes(), &d) == nil && d.LastPhase == phase
			}, 5*time.Second, 2*time.Millisecond)
			require.Empty(t, d.LastError)
			require.NotEmpty(t, d.LastResult)
			switch phase {
			case "plan":
				require.Zero(t, f.calls.Load())
				require.Contains(t, string(d.LastResult), `"rankPairs":3`)
				require.NotContains(t, string(d.LastResult), "mass export")
			case "search":
				require.Positive(t, f.calls.Load())
			case "collect":
				require.Equal(t, float64(3), d.Report["collectedRuns"])
			case "rank":
				var pairs []mass.PairResult
				require.NoError(t, json.Unmarshal(d.LastResult, &pairs))
				require.Len(t, pairs, 3)
			case "select":
				var selection mass.Selection
				require.NoError(t, json.Unmarshal(d.LastResult, &selection))
				require.Len(t, selection.Train, 2)
				require.Len(t, selection.Val, 1)
			case "render":
				require.JSONEq(t, `{"train":2,"val":1}`, string(d.LastResult))
			case "export":
				var manifest mass.ExportManifest
				require.NoError(t, json.Unmarshal(massAction(a, http.MethodGet, "/export").Body.Bytes(), &manifest))
				require.Equal(t, 2, manifest.TrainExamples)
				require.Equal(t, 1, manifest.ValExamples)
				for file, count := range map[string]int{"train": 2, "val": 1} {
					rows, err := mass.ReadJSONL(filepath.Join(a.massExportDir(systemUserID, "fixture"), file+".jsonl"))
					require.NoError(t, err)
					require.Len(t, rows, count)
					for _, row := range rows {
						require.NoError(t, mass.ValidateTrainExample(row))
					}
				}
			case "report":
				require.Equal(t, float64(8), d.Report["tokensPerRunAvg"])
			}
		})
	}
	require.Equal(t, 400, massAction(a, http.MethodPost, "/advance?phase=rollout").Code)
}

func TestMassDesktopQuitJoinsActiveStage(t *testing.T) {
	t.Parallel()
	entered, exited := make(chan struct{}), make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	var once sync.Once
	f := &massFixture{pause: func(ctx context.Context) error {
		once.Do(func() {
			close(entered)
			defer close(exited)
			select {
			case <-ctx.Done():
			case <-release:
			}
		})
		return ctx.Err()
	}}
	a := massDesktopFixture(t, f)
	require.Equal(t, 202, massAction(a, http.MethodPost, "/advance?phase=search").Code)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("search never started")
	}
	require.Equal(t, 409, massAction(a, http.MethodPost, "/advance?phase=export").Code)
	for _, path := range []string{"", "/events", "/export"} {
		rr := massAction(a, http.MethodGet, path)
		require.Equal(t, 200, rr.Code)
		if path == "" {
			require.Contains(t, rr.Body.String(), `"running":"search"`)
		}
	}
	closed := make(chan struct{})
	go func() { a.close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not cancel the stage")
	}
	select {
	case <-exited:
	default:
		t.Fatal("shutdown returned before the model call exited")
	}
	require.Equal(t, 503, massAction(a, http.MethodPost, "/advance?phase=search").Code)
}
