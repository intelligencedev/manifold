package mass

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/llm"
)

func TestCollectFanOut(t *testing.T) {
	study := &Study{
		ID:       "c1",
		Task:     Task{ID: "t", Prompt: "p"},
		Champion: ptr(fixtureWorkflow()),
		Collect:  CollectConfig{SeedsPerTask: 6, MaxConcurrency: 2, SeedBase: 7},
	}
	executor := &fakeExecutor{quality: map[string]int{"Compute the summary statistics.": 1}, tokens: 5}
	runs, err := Collect(context.Background(), study, executor)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 6 {
		t.Fatalf("runs = %d, want 6", len(runs))
	}
	seen := map[int64]bool{}
	for _, run := range runs {
		seen[run.Seed] = true
	}
	if len(seen) != 6 {
		t.Errorf("seeds not distinct: %v", seen)
	}
	if study.Budget.SpentTokens != 30 {
		t.Errorf("spent tokens = %d, want 30", study.Budget.SpentTokens)
	}
}

func ptr[T any](v T) *T { return &v }

// rankedQuality runs with a report suffix control their quality.
type rankedQuality struct {
	quality map[string]int
}

func (r *rankedQuality) Name() string { return "ranked-quality" }

func (r *rankedQuality) Compare(_ context.Context, _ Task, a, b Workspace) (Preference, error) {
	qa, qb := r.quality[a.Report], r.quality[b.Report]
	switch {
	case qa > qb:
		return Preference{Winner: WinnerA}, nil
	case qb > qa:
		return Preference{Winner: WinnerB}, nil
	}
	return Preference{Winner: WinnerTie}, nil
}

func makeRuns(reports []string) []RunRecord {
	runs := make([]RunRecord, 0, len(reports))
	for i, report := range reports {
		runs = append(runs, RunRecord{
			ID:        string(rune('a'+i)) + "-run",
			Workspace: Workspace{Report: report},
		})
	}
	return runs
}

func TestBradleyTerrySolver(t *testing.T) {
	// a beats b, b beats c, a beats c: a should rank first, c last.
	runs := makeRuns([]string{"a", "b", "c"})
	quality := map[string]int{"a": 3, "b": 2, "c": 1}
	pairs, err := RankRoundRobin(context.Background(), &rankedQuality{quality: quality}, Task{ID: "t"}, runs)
	if err != nil {
		t.Fatal(err)
	}
	if len(pairs) != 3 {
		t.Fatalf("pairs = %d, want 3 (round robin over 3 runs)", len(pairs))
	}
	scores := BradleyTerry([]string{"a-run", "b-run", "c-run"}, pairs)
	order := ScoreOrder(scores)
	if order[0] != "a-run" || order[2] != "c-run" {
		t.Errorf("order = %v", order)
	}
	total := 0.0
	for _, s := range scores {
		total += s
	}
	if total < 0.99 || total > 1.01 {
		t.Errorf("scores should sum to 1, got %v", total)
	}
}

func TestRankCollectStampsRanks(t *testing.T) {
	runs := makeRuns([]string{"weak", "strong", "medium"})
	quality := map[string]int{"weak": 1, "medium": 2, "strong": 3}
	_, err := RankCollect(context.Background(), &rankedQuality{quality: quality}, Task{ID: "t"}, runs)
	if err != nil {
		t.Fatal(err)
	}
	if runs[0].Rank != 1 || runs[0].Workspace.Report != "strong" {
		t.Errorf("rank 1 = %+v", runs[0])
	}
	if runs[2].Workspace.Report != "weak" {
		t.Errorf("rank 3 = %+v", runs[2])
	}
}

func TestSelectTopSplitsTrainVal(t *testing.T) {
	var runs []RunRecord
	for i := 1; i <= 18; i++ {
		runs = append(runs, RunRecord{ID: string(rune('a' + i - 1)), Rank: i})
	}
	sel := SelectTop(runs, 15, 1)
	if len(sel.Train) != 15 || len(sel.Val) != 1 {
		t.Fatalf("train=%d val=%d, want 15/1", len(sel.Train), len(sel.Val))
	}
	if sel.Val[0].Rank != 1 {
		t.Errorf("val should hold the top-ranked run, got rank %d", sel.Val[0].Rank)
	}
	if sel.Train[0].Rank != 2 {
		t.Errorf("train should start at rank 2, got %d", sel.Train[0].Rank)
	}
}

func TestStripRunWorkflowRemovesAppendixFromInitialPrompt(t *testing.T) {
	spec := fixtureWorkflow()
	initial := RenderWorkflowText(spec, "solve the task")
	run := RunRecord{
		ID: "r1",
		Trajectory: Trajectory{
			Conversations: []Conversation{{
				Agent: "orchestrator",
				Messages: []llm.Message{
					{Role: "system", Content: "sys"},
					{Role: "user", Content: initial},
					{Role: "assistant", Content: "working on it"},
					{Role: "user", Content: "keep going"},
					{Role: "assistant", Content: "done"},
				},
			}},
		},
	}
	stripped := StripRunWorkflow(run)
	msgs := stripped.Trajectory.Conversations[0].Messages
	if strings.Contains(msgs[1].Content, WorkflowBeginMarker) {
		t.Error("workflow appendix leaked into the training prompt")
	}
	if !strings.Contains(msgs[1].Content, "solve the task") {
		t.Error("task prompt must survive stripping")
	}
	if msgs[3].Content != "keep going" {
		t.Error("later user messages must be untouched")
	}
	// Original must not be mutated.
	if !strings.Contains(run.Trajectory.Conversations[0].Messages[1].Content, WorkflowBeginMarker) {
		t.Error("StripRunWorkflow mutated the source trajectory")
	}
}

func TestRenderExamplesAssistantOnlyMask(t *testing.T) {
	study := Study{ID: "s", Task: Task{ID: "t"}, Generation: 1}
	run := RunRecord{
		ID: "r1",
		Trajectory: Trajectory{
			Conversations: []Conversation{{
				Agent: "orchestrator",
				Messages: []llm.Message{
					{Role: "system", Content: "sys"},
					{Role: "user", Content: "task"},
					{Role: "assistant", Content: "answer"},
					{Role: "tool", ToolID: "x", Content: "result"},
				},
			}},
		},
	}
	examples := RenderExamples(study, run, "train")
	if len(examples) != 1 {
		t.Fatalf("examples = %d", len(examples))
	}
	ex := examples[0]
	if ex.LossMask[0] || ex.LossMask[1] || ex.LossMask[3] {
		t.Errorf("loss mask = %v, want only assistant masked in", ex.LossMask)
	}
	if !ex.LossMask[2] {
		t.Error("assistant message must carry loss")
	}
	if err := ValidateTrainExample(ex); err != nil {
		t.Errorf("ValidateTrainExample: %v", err)
	}
}

func TestValidateTrainExampleCatchesLeakage(t *testing.T) {
	ex := TrainExample{
		Messages: []TrainMessage{
			{Role: "user", Content: "task " + WorkflowBeginMarker + " roles"},
			{Role: "assistant", Content: "answer"},
		},
		LossMask: []bool{false, true},
		Weight:   1,
	}
	if err := ValidateTrainExample(ex); err == nil {
		t.Error("workflow leakage must be rejected")
	}
}

func TestWriteExportRoundTrip(t *testing.T) {
	dir := t.TempDir()
	spec := fixtureWorkflow()
	study := Study{
		ID:         "s",
		Task:       Task{ID: "t1", Prompt: "p"},
		Generation: 1,
		Champion:   ptr(spec),
	}
	run := RunRecord{
		ID:   "r1",
		Rank: 1,
		Trajectory: Trajectory{
			Conversations: []Conversation{
				{
					Agent: "orchestrator",
					Messages: []llm.Message{
						{Role: "user", Content: RenderWorkflowText(spec, "p")},
						{Role: "assistant", Content: "answer"},
					},
				},
				{
					Agent: "analyst",
					Messages: []llm.Message{
						{Role: "user", Content: "do analysis"},
						{Role: "assistant", Content: "analysis done"},
					},
				},
			},
		},
	}
	sel := Selection{Val: []RunRecord{run}}
	train, val := RenderSelection(study, sel)
	manifest, err := WriteExport(dir, study, train, val)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.SchemaVersion != ExportSchemaVersion {
		t.Errorf("schema = %q", manifest.SchemaVersion)
	}
	if manifest.ValExamples != 2 {
		t.Errorf("val examples = %d, want 2 (one per conversation)", manifest.ValExamples)
	}
	if manifest.WorkflowHash == "" {
		t.Error("manifest missing workflow hash lineage")
	}
	for _, name := range []string{"train.jsonl", "val.jsonl", "manifest.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("missing export file %s: %v", name, err)
		}
	}
	examples, err := ReadJSONL(filepath.Join(dir, "val.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(examples) != 2 {
		t.Fatalf("read back %d examples", len(examples))
	}
	for _, ex := range examples {
		if err := ValidateTrainExample(ex); err != nil {
			t.Errorf("exported example invalid: %v", err)
		}
		if ex.Lineage.StudyID != "s" || ex.Lineage.Generation != 1 {
			t.Errorf("lineage = %+v", ex.Lineage)
		}
	}
}

func TestBalanceRoleWeights(t *testing.T) {
	examples := []TrainExample{
		{Role: "orchestrator", Weight: 1},
		{Role: "orchestrator", Weight: 1},
		{Role: "analyst", Weight: 1},
	}
	BalanceRoleWeights(examples)
	orchTotal := examples[0].Weight + examples[1].Weight
	subTotal := examples[2].Weight
	if orchTotal != subTotal {
		t.Errorf("role totals unbalanced: orchestrator=%v subagent=%v", orchTotal, subTotal)
	}
}
