package mass

import (
	"context"
	"testing"

	"manifold/internal/llm"
)

// fakeExecutor returns a workspace whose report equals the spec's first
// instruction, so evaluators can rank workflows by content.
type fakeExecutor struct {
	quality map[string]int // instruction substring -> quality rank
	tokens  int
}

func (f *fakeExecutor) Name() string { return "fake" }

func (f *fakeExecutor) Execute(_ context.Context, req ExecuteRequest) (RunResult, error) {
	report := req.Spec.Roles[0].Instruction
	conv := Conversation{
		Agent: "orchestrator",
		Messages: []llm.Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: RenderWorkflowText(req.Spec, req.Task.Prompt)},
			{Role: "assistant", Content: report},
		},
		Tokens: f.tokens,
	}
	return RunResult{
		Workspace:  Workspace{Report: report},
		Trajectory: Trajectory{ID: "traj-" + req.Spec.Roles[0].Instruction, Conversations: []Conversation{conv}},
		Tokens:     f.tokens,
	}, nil
}

// qualityEvaluator prefers the workspace whose report matches the higher
// quality rank in the map.
type qualityEvaluator struct {
	quality map[string]int
}

func (q *qualityEvaluator) Name() string { return "quality" }

func (q *qualityEvaluator) Compare(_ context.Context, _ Task, a, b Workspace) (Preference, error) {
	qa, qb := q.quality[a.Report], q.quality[b.Report]
	switch {
	case qa > qb:
		return Preference{Winner: WinnerA, Confidence: 0.9}, nil
	case qb > qa:
		return Preference{Winner: WinnerB, Confidence: 0.9}, nil
	}
	return Preference{Winner: WinnerTie}, nil
}

// scriptedOptimizer proposes workflows from a fixed queue.
type scriptedOptimizer struct {
	queue []WorkflowSpec
}

func (o *scriptedOptimizer) Revise(_ context.Context, req OptimizerRequest) (WorkflowSpec, []Diagnostic, error) {
	if len(o.queue) == 0 {
		return req.Spec, nil, nil
	}
	spec := o.queue[0]
	o.queue = o.queue[1:]
	spec.Version = req.Spec.Version + 1
	return spec, nil, nil
}

func workflowWithInstruction(instruction string) WorkflowSpec {
	spec := fixtureWorkflow()
	spec.Roles[0].Instruction = instruction
	return spec
}

func TestRunSearchConvergesToBestWorkflow(t *testing.T) {
	quality := map[string]int{"weak": 1, "better": 2, "best": 3}
	study := &Study{
		ID:   "s1",
		Task: Task{ID: "t1", Prompt: "toy task"},
		Search: SearchConfig{
			MaxIterations:       3,
			ComparisonsPerMatch: 1,
			FixedReferenceMode:  false,
		},
	}
	deps := SearchDeps{
		Executor:  &fakeExecutor{quality: quality, tokens: 10},
		Evaluator: &qualityEvaluator{quality: quality},
		Optimizer: &scriptedOptimizer{queue: []WorkflowSpec{
			workflowWithInstruction("better"),
			workflowWithInstruction("best"),
			workflowWithInstruction("best"),
		}},
		Store: NewMemoryStore(),
	}
	outcome, err := RunSearch(context.Background(), study, workflowWithInstruction("weak"), deps)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Iterations != 3 {
		t.Errorf("iterations = %d", outcome.Iterations)
	}
	if outcome.Champion == nil || outcome.Champion.Roles[0].Instruction != "best" {
		t.Errorf("champion instruction = %+v", outcome.Champion)
	}
	if outcome.Reason != "max_iterations" {
		t.Errorf("reason = %q", outcome.Reason)
	}
	// Budget accounting tracked tokens for the initial run plus iterations.
	if study.Budget.SpentTokens < 40 {
		t.Errorf("spent tokens = %d", study.Budget.SpentTokens)
	}
	// Resumability: the store captured the final state.
	loaded, err := deps.Store.LoadStudy(context.Background(), "s1")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Iteration != 3 || loaded.Champion.Roles[0].Instruction != "best" {
		t.Errorf("persisted study = %+v", loaded)
	}
}

func TestRunSearchBudgetGate(t *testing.T) {
	study := &Study{
		ID:   "s2",
		Task: Task{ID: "t1", Prompt: "toy"},
		Search: SearchConfig{
			MaxIterations:       5,
			ComparisonsPerMatch: 1,
			FixedReferenceMode:  false,
		},
		Budget: Budget{MaxRunTokens: 10},
	}
	deps := SearchDeps{
		Executor:  &fakeExecutor{quality: map[string]int{"weak": 1}, tokens: 10},
		Evaluator: &qualityEvaluator{quality: map[string]int{"weak": 1}},
		Optimizer: &scriptedOptimizer{},
	}
	outcome, err := RunSearch(context.Background(), study, workflowWithInstruction("weak"), deps)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Reason != "budget" {
		t.Errorf("reason = %q, want budget", outcome.Reason)
	}
	if outcome.Iterations != 0 {
		t.Errorf("iterations = %d, want 0 (budget closed before iteration 1)", outcome.Iterations)
	}
}

func TestArbitrateTieKeepsChampion(t *testing.T) {
	study := &Study{
		Task:   Task{ID: "t", Prompt: "p"},
		Search: SearchConfig{ComparisonsPerMatch: 1, FixedReferenceMode: false},
	}
	quality := map[string]int{"same": 1}
	run := RunRecord{ID: "cand", Workspace: Workspace{Report: "same"}}
	champ := RunRecord{ID: "champ", Workspace: Workspace{Report: "same"}}
	study.ChampionRun = &champ
	decision, _, err := arbitrate(context.Background(), study, SearchDeps{
		Evaluator: &qualityEvaluator{quality: quality},
	}, &run, nil)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Winner != WinnerB {
		t.Errorf("tie decision = %v, want champion to keep (B)", decision.Winner)
	}
}

func TestFixedReferenceModeArbitration(t *testing.T) {
	quality := map[string]int{"ref": 0, "champ": 0, "cand": 1}
	reference := Workspace{Report: "ref"}
	study := &Study{
		Task:   Task{ID: "t", Prompt: "p"},
		Search: SearchConfig{ComparisonsPerMatch: 1, FixedReferenceMode: true},
	}
	champ := RunRecord{ID: "champ", Workspace: Workspace{Report: "champ"}}
	study.ChampionRun = &champ
	cand := RunRecord{ID: "cand", Workspace: Workspace{Report: "cand"}}
	decision, prefs, err := arbitrate(context.Background(), study, SearchDeps{
		Evaluator: &qualityEvaluator{quality: quality},
	}, &cand, &reference)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Winner != WinnerA {
		t.Errorf("decision = %v, want candidate (A) to win", decision.Winner)
	}
	if len(prefs) != 2 {
		t.Errorf("recorded preferences = %d, want 2 (candidate and champion vs reference)", len(prefs))
	}
}

func TestDetectRegression(t *testing.T) {
	strong := []Preference{{Winner: WinnerA, Confidence: 0.95}}
	if !DetectRegression(3, nil) {
		t.Error("thin margin after a streak should flag regression")
	}
	if DetectRegression(1, strong) {
		t.Error("short streak should not flag regression")
	}
	if DetectRegression(3, strong) {
		t.Error("confident win after a streak should not flag regression")
	}
}

func TestMatchWinner(t *testing.T) {
	prefs := []Preference{{Winner: WinnerA}, {Winner: WinnerA}, {Winner: WinnerB}}
	if got := MatchWinner(prefs); got != WinnerA {
		t.Errorf("MatchWinner = %v", got)
	}
	if got := MatchWinner([]Preference{{Winner: WinnerTie}}); got != WinnerTie {
		t.Errorf("MatchWinner tie = %v", got)
	}
}
