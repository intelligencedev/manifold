package mass

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrBudgetExhausted stops a study when a hard budget gate closes.
var ErrBudgetExhausted = errors.New("mass: study budget exhausted")

// SearchDeps bundles the inner loop's collaborators. All of them sit behind
// seams so the loop runs identically on scripted providers and production.
type SearchDeps struct {
	Decision  DecisionCall
	Executor  Executor
	Evaluator Evaluator
	Optimizer Optimizer
	// Reference is the fixed workspace used in fixed-reference mode (the
	// open-source reference implementation's behavior). When nil and
	// fixed-reference mode is on, the first champion workspace is reused.
	Reference *Workspace
	// External is the withheld judge, consulted only on champion changes for
	// audit telemetry. It never influences the loop's decisions.
	External Evaluator
	Store    Store
	Audit    AuditSink
}

// SearchOutcome reports why the loop stopped and its final state.
type SearchOutcome struct {
	Iterations  int
	Champion    *WorkflowSpec
	ChampionRun *RunRecord
	Reason      string // "converged" | "budget" | "max_iterations"
	Regression  bool
}

// RunSearch drives the RHI inner loop to its iteration or budget limit. It is
// resumable: all progress lives on the Study, and each iteration is persisted
// when deps.Store is set.
func RunSearch(ctx context.Context, study *Study, initial WorkflowSpec, deps SearchDeps) (SearchOutcome, error) {
	if deps.Executor == nil || deps.Evaluator == nil || deps.Optimizer == nil {
		return SearchOutcome{}, errors.New("mass: search needs executor, evaluator, and optimizer")
	}
	if study.Search.MaxIterations <= 0 {
		study.Search.MaxIterations = 15
	}
	if study.Search.ComparisonsPerMatch <= 0 {
		study.Search.ComparisonsPerMatch = 3
	}
	if study.Champion == nil {
		champion := initial
		study.Champion = &champion
	}
	if study.ChampionRun == nil {
		run, err := executeWithBudget(ctx, study, deps.Executor, ExecuteRequest{
			Task: study.Task, Spec: *study.Champion, Seed: study.Collect.SeedBase,
		})
		if err != nil {
			return SearchOutcome{}, err
		}
		record := newRunRecord(study, *study.Champion, run, study.Collect.SeedBase)
		study.ChampionRun = &record
		if err := persistStudy(ctx, deps.Store, study); err != nil {
			return SearchOutcome{}, err
		}
	}

	reference := deps.Reference
	if reference == nil && study.Search.FixedReferenceMode && study.ChampionRun != nil {
		ws := study.ChampionRun.Workspace
		reference = &ws
	}

	championStreak := 0
	outcome := SearchOutcome{Champion: study.Champion, ChampionRun: study.ChampionRun}
	for study.Iteration < study.Search.MaxIterations {
		if err := ctx.Err(); err != nil {
			return outcome, err
		}
		sampling := StepSampling(study.Search, study.Iteration)
		candidate, _, err := deps.Optimizer.Revise(ctx, OptimizerRequest{
			Task:     study.Task,
			Spec:     *study.Champion,
			Feedback: study.Feedback,
			Sampling: sampling,
		})
		if err != nil {
			return outcome, err
		}
		seed := study.Collect.SeedBase + int64(study.Iteration) + 1
		run, err := executeWithBudget(ctx, study, deps.Executor, ExecuteRequest{
			Task: study.Task, Spec: candidate, Seed: seed,
		})
		if errors.Is(err, ErrBudgetExhausted) {
			outcome.Reason = "budget"
			return outcome, nil
		}
		if err != nil {
			return outcome, err
		}
		candidateRecord := newRunRecord(study, candidate, run, seed)

		decision, comparisons, err := arbitrate(ctx, study, deps, &candidateRecord, reference)
		if err != nil {
			return outcome, err
		}
		hash, _ := WorkflowHash(candidate)
		fb := Feedback{
			Iteration:       study.Iteration,
			CandidateHash:   hash,
			Winner:          decision.Winner,
			Rationale:       decision.Rationale,
			FailedContracts: run.ContractFailures,
			Comparisons:     comparisons,
		}
		study.Feedback = append(study.Feedback, fb)

		if decision.Winner == WinnerA { // candidate is A in every arbitration comparison
			previousStreak := championStreak
			study.Champion = &candidate
			study.ChampionRun = &candidateRecord
			if previousStreak >= 2 && meanConfidence(comparisons, WinnerA) < 0.6 {
				study.RegressionFlag = true
			}
			championStreak = 1
			if deps.Audit != nil {
				deps.Audit.RecordJudgment(JudgmentRecord{
					StudyID: study.ID, Kind: "champion_change",
					Preference: decision, Judge: "self",
				})
			}
			if deps.External != nil {
				ext, extErr := deps.External.Compare(ctx, study.Task, candidateRecord.Workspace, study.ChampionRun.Workspace)
				if extErr == nil && deps.Audit != nil {
					deps.Audit.RecordJudgment(JudgmentRecord{
						StudyID: study.ID, Kind: "external_audit",
						Preference: ext, Judge: "external",
					})
				}
			}
		} else {
			championStreak = 0
		}

		study.Iteration++
		study.UpdatedAt = time.Now().UTC()
		if err := persistStudy(ctx, deps.Store, study); err != nil {
			return outcome, err
		}

		outcome.Iterations = study.Iteration
		outcome.Champion = study.Champion
		outcome.ChampionRun = study.ChampionRun
		outcome.Regression = study.RegressionFlag
	}
	outcome.Reason = "max_iterations"
	return outcome, nil
}

// arbitrate decides whether the candidate dethrones the champion. The
// candidate is always workspace "A" in the recorded preferences.
func arbitrate(ctx context.Context, study *Study, deps SearchDeps, candidate *RunRecord, reference *Workspace) (Preference, []Preference, error) {
	comparisons := study.Search.ComparisonsPerMatch
	var prefs []Preference

	if study.Search.FixedReferenceMode && reference != nil {
		candPrefs, err := majority(comparisonContext(ctx, candidate.ID, "", "candidate_reference"), deps.Evaluator, study.Task, candidate.Workspace, *reference, comparisons)
		if err != nil {
			return Preference{}, nil, err
		}
		champPrefs, err := majority(comparisonContext(ctx, study.ChampionRun.ID, "", "champion_reference"), deps.Evaluator, study.Task, study.ChampionRun.Workspace, *reference, comparisons)
		if err != nil {
			return Preference{}, nil, err
		}
		prefs = append(prefs, candPrefs...)
		prefs = append(prefs, champPrefs...)
		candidateScore := comparisonScore(candPrefs)
		championScore := comparisonScore(champPrefs)
		switch {
		case candidateScore > championScore:
			return Preference{Winner: WinnerA, Rationale: "fixed-reference: candidate beat the reference more decisively"}, prefs, nil
		case candidateScore < championScore:
			return Preference{Winner: WinnerB, Rationale: "fixed-reference: champion held the reference better"}, prefs, nil
		}
		// Equal standing against the reference: arbitrate directly.
	}

	direct, err := majority(comparisonContext(ctx, candidate.ID, study.ChampionRun.ID, "candidate_champion"), deps.Evaluator, study.Task, candidate.Workspace, study.ChampionRun.Workspace, comparisons)
	if err != nil {
		return Preference{}, nil, err
	}
	prefs = append(prefs, direct...)
	winner := MatchWinner(direct)
	if winner == WinnerTie {
		// Incumbent protection: ties keep the champion.
		return Preference{Winner: WinnerB, Rationale: "tie; incumbent protection keeps the champion"}, prefs, nil
	}
	return Preference{Winner: winner, Rationale: "direct majority comparison"}, prefs, nil
}

// majority runs n comparisons and returns the raw preferences. The candidate
// is always workspace A.
func majority(ctx context.Context, ev Evaluator, task Task, a, b Workspace, n int) ([]Preference, error) {
	var prefs []Preference
	for i := 0; i < n; i++ {
		pref, err := ev.Compare(ctx, task, a, b)
		if err != nil {
			return prefs, err
		}
		prefs = append(prefs, pref)
	}
	return prefs, nil
}

// comparisonScore folds preferences into a fixed-reference score: +1 per A
// win, -1 per B win, 0 for ties.
func comparisonScore(prefs []Preference) int {
	score := 0
	for _, pref := range prefs {
		switch pref.Winner {
		case WinnerA:
			score++
		case WinnerB:
			score--
		}
	}
	return score
}

// MatchWinner folds comparison preferences into the overall winner reported to
// the optimizer. With fixed-reference scoring the direct majority is advisory.
func MatchWinner(prefs []Preference) Winner {
	a, b := 0, 0
	for _, pref := range prefs {
		switch pref.Winner {
		case WinnerA:
			a++
		case WinnerB:
			b++
		}
	}
	switch {
	case a > b:
		return WinnerA
	case b > a:
		return WinnerB
	default:
		return WinnerTie
	}
}

func meanConfidence(prefs []Preference, winner Winner) float64 {
	total, n := 0.0, 0
	for _, pref := range prefs {
		if pref.Winner == winner {
			total += pref.Confidence
			n++
		}
	}
	if n == 0 {
		return 1
	}
	return total / float64(n)
}

func executeWithBudget(ctx context.Context, study *Study, executor Executor, req ExecuteRequest) (RunResult, error) {
	if err := checkBudget(study.Budget); err != nil {
		return RunResult{}, err
	}
	run, err := executor.Execute(ctx, req)
	study.Budget.SpentTokens += run.Tokens
	if err != nil {
		return run, err
	}
	return run, nil
}

func checkBudget(budget Budget) error {
	if budget.MaxRunTokens > 0 && budget.SpentTokens >= budget.MaxRunTokens {
		return fmt.Errorf("%w: run token budget %d exhausted", ErrBudgetExhausted, budget.MaxRunTokens)
	}
	if budget.MaxStudyTokens > 0 && budget.SpentTokens >= budget.MaxStudyTokens {
		return fmt.Errorf("%w: study token budget %d exhausted", ErrBudgetExhausted, budget.MaxStudyTokens)
	}
	return nil
}

func newRunRecord(study *Study, spec WorkflowSpec, run RunResult, seed int64) RunRecord {
	hash, _ := WorkflowHash(spec)
	return RunRecord{
		ID:           run.Trajectory.ID,
		StudyID:      study.ID,
		WorkflowHash: hash,
		Seed:         seed,
		Workspace:    run.Workspace,
		Trajectory:   run.Trajectory,
		Tokens:       run.Tokens,
		CreatedAt:    time.Now().UTC(),
	}
}

func persistStudy(ctx context.Context, store Store, study *Study) error {
	if store == nil {
		return nil
	}
	return store.SaveStudy(ctx, *study)
}
