package mass

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// PipelineConfig holds the settings for one study.
type PipelineConfig struct {
	Decision DecisionConfig `json:"decision"`
	Search   SearchConfig   `json:"search"`
	Collect  CollectConfig  `json:"collect"`
	Select   SelectConfig   `json:"select"`
	Budget   Budget         `json:"budget"`
	// RequireExternalAudit blocks promotion when the external audit gate fails.
	RequireExternalAudit bool `json:"requireExternalAudit"`
	// HumanReviewOnRegression routes champion regressions to human review.
	HumanReviewOnRegression bool `json:"humanReviewOnRegression"`
}

// DefaultPipelineConfig mirrors the plan's reference config.
func DefaultPipelineConfig() PipelineConfig {
	return PipelineConfig{
		Decision: DefaultDecisionConfig(),
		Search: SearchConfig{
			MaxIterations:       15,
			ComparisonsPerMatch: 3,
			StepDecay:           0.9,
			InitialTemperature:  1.0,
			FixedReferenceMode:  true,
			HopPolicy:           "nudge",
			MaxOptimizerRetries: 2,
		},
		Collect:                 CollectConfig{SeedsPerTask: 18, MaxConcurrency: 4},
		Select:                  SelectConfig{TrainPerTask: 15, ValPerTask: 1},
		RequireExternalAudit:    true,
		HumanReviewOnRegression: true,
	}
}

// Pipeline tracks the intermediate artifacts for one study.
type Pipeline struct {
	Study     *Study
	Deps      SearchDeps
	Config    PipelineConfig
	Runs      []RunRecord
	Pairs     []PairResult
	Selection Selection
	Train     []TrainExample
	Val       []TrainExample
	Manifest  ExportManifest
}

// NewPipeline wires a study to its collaborators.
func NewPipeline(study *Study, deps SearchDeps, cfg PipelineConfig) *Pipeline {
	if cfg.Decision.Mode == "" {
		cfg.Decision = DefaultDecisionConfig()
	}
	study.Decision = cfg.Decision
	study.Search = cfg.Search
	study.Collect = cfg.Collect
	study.Select = cfg.Select
	study.Budget = cfg.Budget
	return &Pipeline{Study: study, Deps: deps, Config: cfg}
}

// Plan runs a dry-run cost estimate. No model calls are made; this is the hard
// prerequisite before any real study (plan §10 risk 3).
func (p *Pipeline) Plan() (map[string]any, error) {
	if p.Study.Champion == nil {
		return nil, fmt.Errorf("mass: plan needs an initial workflow")
	}
	searchRuns := p.Config.Search.MaxIterations + 1 // initial champion + candidates
	comparisons := p.Config.Search.ComparisonsPerMatch
	if p.Config.Search.FixedReferenceMode {
		comparisons *= 2 // candidate vs reference + champion vs reference
	}
	collectRuns := p.Config.Collect.SeedsPerTask
	rankPairs := collectRuns * (collectRuns - 1) / 2
	est := map[string]any{
		"decisionMode":             p.Config.Decision.Mode,
		"decisionMaxCallsPerStage": p.Config.Decision.MaxComparisons,
		"studyId":                  p.Study.ID,
		"taskId":                   p.Study.Task.ID,
		"searchRuns":               searchRuns,
		"searchComparisons":        searchRuns * comparisons,
		"collectRuns":              collectRuns,
		"rankPairs":                rankPairs,
		"selectedTrain":            p.Config.Select.TrainPerTask,
		"selectedVal":              p.Config.Select.ValPerTask,
		"note":                     "Estimate only. Choose Export after collecting runs to see actual usage.",
	}
	return est, nil
}

// SearchStage runs the inner loop and persists the outcome.
func (p *Pipeline) SearchStage(ctx context.Context, initial WorkflowSpec) (SearchOutcome, error) {
	if err := p.Config.Decision.Validate(); err != nil {
		return SearchOutcome{}, err
	}
	deps := p.Deps
	deps.Evaluator = p.stageEvaluator("search")
	return RunSearch(ctx, p.Study, initial, deps)
}

// CollectStage runs the champion sweep.
func (p *Pipeline) CollectStage(ctx context.Context) ([]RunRecord, error) {
	runs, err := Collect(ctx, p.Study, p.Deps.Executor)
	if err != nil {
		return runs, err
	}
	return runs, p.checkpoint(ctx, runs, nil)
}

// A new collection or ranking invalidates earlier splits and rendered files.
func (p *Pipeline) checkpoint(ctx context.Context, runs []RunRecord, pairs []PairResult) error {
	if store := p.Deps.Store; store != nil {
		if err := store.SaveCheckpoint(ctx, *p.Study, runs); err != nil {
			return err
		}
	}
	p.Runs, p.Pairs = runs, pairs
	p.Selection = Selection{}
	p.Train, p.Val = nil, nil
	p.Manifest = ExportManifest{}
	return nil

}

// RankStage judges and orders the collected runs.
func (p *Pipeline) RankStage(ctx context.Context) ([]PairResult, error) {
	if len(p.Runs) == 0 {
		return nil, fmt.Errorf("mass: rank needs collected runs; run the collect stage first")
	}
	if err := p.Config.Decision.Validate(); err != nil {
		return nil, err
	}
	runs := slices.Clone(p.Runs)
	pairs, err := RankCollect(ctx, p.stageEvaluator("rank"), p.Study.Task, runs)
	if err != nil {
		return pairs, err
	}
	return pairs, p.checkpoint(ctx, runs, pairs)
}

// SelectStage picks the SFT splits.
func (p *Pipeline) SelectStage() Selection {
	p.Selection = SelectTop(p.Runs, p.Config.Select.TrainPerTask, p.Config.Select.ValPerTask)
	return p.Selection
}

// RenderStage renders assistant-masked training examples.
func (p *Pipeline) RenderStage() (train, val []TrainExample) {
	p.Train, p.Val = RenderSelection(*p.Study, p.Selection)
	return p.Train, p.Val
}

// ExportStage writes the JSONL bundle and manifest.
func (p *Pipeline) ExportStage(dir string) (ExportManifest, error) {
	if p.Train == nil && p.Val == nil {
		p.RenderStage()
	}
	manifest, err := WriteExport(dir, *p.Study, p.Train, p.Val)
	if err != nil {
		return manifest, err
	}
	if p.Deps.Store != nil {
		if err := p.Deps.Store.SaveJudgment(context.Background(), JudgmentRecord{
			ID:      "export-" + manifest.StudyID,
			StudyID: manifest.StudyID,
			Kind:    "export",
			Judge:   "system",
			Preference: Preference{Rationale: fmt.Sprintf("exported %d train / %d val examples",
				manifest.TrainExamples, manifest.ValExamples)},
			CreatedAt: time.Now().UTC(),
		}); err != nil {
			return manifest, fmt.Errorf("mass: files exported but history could not be saved: %w", err)
		}
	}
	p.Manifest = manifest
	return manifest, nil
}

// Report builds the observability summary reproducing the paper's Fig. 4/7/8
// views: iteration win rates, tokens per trajectory, and judge agreement.
func (p *Pipeline) Report() map[string]any {
	self := []Preference{}
	var externalJudgments []JudgmentRecord
	if p.Deps.Store != nil {
		all, _ := p.Deps.Store.ListJudgments(context.Background(), p.Study.ID)
		for _, rec := range all {
			switch rec.Judge {
			case "external":
				externalJudgments = append(externalJudgments, rec)
			}
		}
	}
	for _, fb := range p.Study.Feedback {
		self = append(self, Preference{Winner: fb.Winner})
	}
	extPrefs := make([]Preference, 0, len(externalJudgments))
	for _, rec := range externalJudgments {
		extPrefs = append(extPrefs, rec.Preference)
	}
	championWins := 0
	for _, fb := range p.Study.Feedback {
		if fb.Winner == WinnerA {
			championWins++
		}
	}
	tokensPerRun := 0
	if len(p.Runs) > 0 {
		total := 0
		for _, run := range p.Runs {
			total += run.Tokens
		}
		tokensPerRun = total / len(p.Runs)
	}
	return map[string]any{
		"studyId":           p.Study.ID,
		"iterations":        p.Study.Iteration,
		"championWins":      championWins,
		"collectedRuns":     len(p.Runs),
		"tokensPerRunAvg":   tokensPerRun,
		"judgeAgreement":    AgreementRate(self, extPrefs),
		"regressionFlag":    p.Study.RegressionFlag,
		"budgetSpentTokens": p.Study.Budget.SpentTokens,
	}
}
