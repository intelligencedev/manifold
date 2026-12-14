package mass

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFileStudyPreservesDamagedBundle(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"{", "{}", `{"study":{"id":"somewhere-else"}}`} {
		t.Run(raw, func(t *testing.T) {
			store := NewFileStore(t.TempDir())
			ctx := t.Context()
			study := Study{ID: "local"}
			require.NoError(t, store.CreateStudy(ctx, study))
			require.ErrorIs(t, store.CreateStudy(ctx, study), os.ErrExist)
			file := store.path(study.ID)
			require.NoError(t, os.WriteFile(file, []byte(raw), 0600))
			require.Error(t, store.SaveStudy(ctx, study))
			require.Error(t, store.SaveCheckpoint(ctx, study, nil))
			require.Error(t, store.SaveJudgment(ctx, JudgmentRecord{StudyID: study.ID}))
			_, err := store.ListStudies(ctx)
			require.Error(t, err)
			got, err := os.ReadFile(file)
			require.NoError(t, err)
			require.Equal(t, raw, string(got))
		})
	}
}

func TestFileStudyPaths(t *testing.T) {
	t.Parallel()
	store := NewFileStore(t.TempDir())
	for _, id := range []string{"", ".", "..", "../other", `x\y`, "x:y", "a/b"} {
		require.Error(t, store.SaveStudy(t.Context(), Study{ID: id}), id)
	}
	if runtime.GOOS == "windows" {
		return
	}
	require.NoError(t, store.SaveStudy(t.Context(), Study{ID: "other"}))
	info, err := os.Stat(store.path("other"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	require.NoError(t, os.Symlink(store.path("other"), store.path("link")))
	require.Error(t, store.SaveStudy(t.Context(), Study{ID: "link"}))
}

type checkpointExecutor struct{ fakeExecutor }

func (f checkpointExecutor) Execute(ctx context.Context, req ExecuteRequest) (RunResult, error) {
	r, err := f.fakeExecutor.Execute(ctx, req)
	r.Trajectory.ID = trajectoryID(req)
	return r, err
}

func TestStudyCheckpoint(t *testing.T) {
	t.Parallel()
	store := NewFileStore(t.TempDir())
	study := Study{ID: "local", Champion: ptr(fixtureWorkflow())}
	p := NewPipeline(&study, SearchDeps{Store: store, Executor: &checkpointExecutor{fakeExecutor{tokens: 3}}, Evaluator: &qualityEvaluator{}, Optimizer: &scriptedOptimizer{}}, PipelineConfig{Collect: CollectConfig{SeedsPerTask: 3}})
	ctx := t.Context()
	require.NoError(t, store.SaveStudy(ctx, study))
	_, err := p.CollectStage(ctx)
	require.NoError(t, err)
	_, err = p.RankStage(ctx)
	require.NoError(t, err)
	got, err := store.ListRuns(ctx, study.ID)
	require.NoError(t, err)
	require.Len(t, got, 3)
	for i, r := range got {
		require.Positive(t, r.Rank)
		require.Equal(t, p.Runs[i].Rank, r.Rank)
	}
	saved, err := store.LoadStudy(ctx, study.ID)
	require.NoError(t, err)
	require.Equal(t, study.Budget, saved.Budget)
	require.NoError(t, os.WriteFile(store.path(study.ID), []byte("{"), 0600))
	_, err = p.CollectStage(ctx)
	require.Error(t, err)
	_, err = p.RankStage(ctx)
	require.Error(t, err)
	_, err = p.ExportStage(t.TempDir())
	require.Error(t, err)
	_, err = p.SearchStage(ctx, *study.Champion)
	require.Error(t, err)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = p.CollectStage(canceled)
	require.ErrorIs(t, err, context.Canceled)
}

func TestStudyExport(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	study := Study{ID: "local", Champion: ptr(fixtureWorkflow()), Collect: CollectConfig{SeedsPerTask: 2}}
	runs, err := Collect(t.Context(), &study, &fakeExecutor{})
	require.NoError(t, err)
	train, val := RenderSelection(study, Selection{Train: runs[:1], Val: runs[1:]})
	manifest, err := WriteExport(dir, study, train, val)
	require.NoError(t, err)
	require.Equal(t, tokenCount(train[0]), manifest.TrainTokens)
	_, err = WriteExport(dir, study, nil, []TrainExample{{}})
	require.Error(t, err)
	got, err := ReadJSONL(filepath.Join(dir, "train.jsonl"))
	require.NoError(t, err)
	require.Len(t, got, 1)
	if runtime.GOOS != "windows" {
		for _, name := range []string{"train.jsonl", "val.jsonl", "manifest.json"} {
			info, err := os.Stat(filepath.Join(dir, name))
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0600), info.Mode().Perm())
		}
	}
}
