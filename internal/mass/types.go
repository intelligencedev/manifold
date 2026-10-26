// Package mass implements MASS (arXiv:2610.12176), "Recursive Self-Improvement
// through Multi-Agent Self-Supervision", on top of Manifold's existing seams.
//
// One shared model plays three roles — executor, workflow optimizer, and
// pairwise evaluator. The inner loop (RHI) searches multi-agent workflows
// (roles, instructions, contracts, hops) by executing a candidate, comparing
// its workspace against the champion's, and revising from feedback history.
// The outer loop collects champion rollouts, ranks them with self-judgment
// (Bradley-Terry), selects the top trajectories, strips the workflow text, and
// exports assistant-masked conversations for out-of-band LoRA SFT. The merged
// checkpoint re-enters as the next generation's provider binding.
//
// This package is pure Go and depends only on internal/llm and internal/warpp
// (diagnostics) plus internal/judgment behind a narrow interface. It drives the
// agent runtime through the AgentRunner seam so the whole loop is testable with
// scripted providers.
package mass

import (
	"time"

	"manifold/internal/llm"
)

// ContractKind is the artifact shape a contract check expects.
type ContractKind string

const (
	// ContractBool is a boolean assertion the subagent must state explicitly,
	// e.g. `no_future_leakage: true`.
	ContractBool ContractKind = "bool"
	// ContractJSON is a structured artifact the subagent must return.
	ContractJSON ContractKind = "json"
	// ContractFile is a file the subagent must write into the workspace.
	ContractFile ContractKind = "file"
)

// ContractCheck is one machine-checkable promise a role must keep. Contracts
// are the paper's evidence channel between agents; in Manifold they are
// enforced at submission time rather than merely requested in prose.
type ContractCheck struct {
	Name        string       `json:"name"`
	Kind        ContractKind `json:"kind"`
	Description string       `json:"description,omitempty"`
	// Required checks block the run when unmet (hard-fail); optional checks are
	// recorded as violations for feedback only.
	Required bool `json:"required"`
}

// Role is one subagent in the team workflow.
type Role struct {
	Name           string          `json:"name"`
	Responsibility string          `json:"responsibility,omitempty"`
	Instruction    string          `json:"instruction"`
	Contracts      []ContractCheck `json:"contracts,omitempty"`
}

// Hop is one step of the call schedule. Hops may revisit earlier roles, which
// is why workflows are not compiled to WARPP DAGs.
type Hop struct {
	From string `json:"from"` // "orchestrator" or a role name
	To   string `json:"to"`   // role name, or "orchestrator" to end
	Note string `json:"note,omitempty"`
}

// WorkflowSpec is the typed primary representation of a MASS workflow. It
// renders to the workflow-as-prompt appendix the orchestrator receives.
type WorkflowSpec struct {
	ID      string `json:"id,omitempty"`
	Version int    `json:"version,omitempty"`
	Roles   []Role `json:"roles"`
	Hops    []Hop  `json:"hops,omitempty"`
	Notes   string `json:"notes,omitempty"`
}

// CheckResult is the outcome of one contract check for one role submission.
type CheckResult struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
}

// Workspace is a run's output: a report plus artifacts and the contract checks
// the team declared at submission time.
type Workspace struct {
	Dir        string                 `json:"dir,omitempty"`
	Report     string                 `json:"report,omitempty"`
	ReportPath string                 `json:"reportPath,omitempty"`
	Artifacts  []string               `json:"artifacts,omitempty"`
	Checks     map[string]CheckResult `json:"checks,omitempty"`
}

// Conversation is one agent's transcript for a single run: the orchestrator or
// one subagent. Model outputs are training targets; prompts and tool results
// are context only.
type Conversation struct {
	Agent    string        `json:"agent"` // "orchestrator" or a role name
	Messages []llm.Message `json:"messages"`
	Tokens   int           `json:"tokens,omitempty"`
}

// Trajectory links every conversation produced by one seed execution.
type Trajectory struct {
	ID            string         `json:"id"`
	Conversations []Conversation `json:"conversations"`
	Tokens        int            `json:"tokens,omitempty"`
	ToolCalls     int            `json:"toolCalls,omitempty"`
}

// Task is one non-verifiable research task of the study suite.
type Task struct {
	ID     string `json:"id"`
	Prompt string `json:"prompt"`
}

// Winner names the preferred workspace of a pairwise comparison.
type Winner string

const (
	WinnerA   Winner = "A"
	WinnerB   Winner = "B"
	WinnerTie Winner = "tie"
)

// Preference is one pairwise judgment over two workspaces.
type Preference struct {
	Winner          Winner   `json:"winner"`
	Confidence      float64  `json:"confidence,omitempty"`
	Rationale       string   `json:"rationale,omitempty"`
	FailedContracts []string `json:"failedContracts,omitempty"`
}

// Feedback is one inner-loop outcome fed back to the optimizer.
type Feedback struct {
	Iteration       int          `json:"iteration"`
	CandidateHash   string       `json:"candidateHash"`
	Winner          Winner       `json:"winner"`
	Rationale       string       `json:"rationale,omitempty"`
	FailedContracts []string     `json:"failedContracts,omitempty"`
	Comparisons     []Preference `json:"comparisons,omitempty"`
}

// ModelBinding names one provider/model pair for a loop role. Specialist, when
// set, names a configured Manifold specialist that backs the role: the host
// resolves it to a live provider and model, so a study can reuse an existing
// specialist configuration instead of carrying credentials of its own.
type ModelBinding struct {
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model"`
	Specialist string `json:"specialist,omitempty"`
}

// ModelRoles binds a model to each loop role. The homogeneous loop uses one
// binding for executor, optimizer, and evaluator; the external judge is a
// separate, withheld model (Observation 3 ablations just swap bindings).
type ModelRoles struct {
	Executor      ModelBinding `json:"executor"`
	Optimizer     ModelBinding `json:"optimizer"`
	Evaluator     ModelBinding `json:"evaluator"`
	ExternalJudge ModelBinding `json:"externalJudge,omitempty"`
}

// Budget is a hard gate on study spend.
type Budget struct {
	MaxRunTokens    int     `json:"maxRunTokens,omitempty"`
	MaxStudyCostUSD float64 `json:"maxStudyCostUsd,omitempty"`
	SpentTokens     int     `json:"spentTokens"`
	SpentCostUSD    float64 `json:"spentCostUsd"`
	MaxStudyTokens  int     `json:"maxStudyTokens,omitempty"`
}

// SearchConfig controls the inner loop (RHI).
type SearchConfig struct {
	MaxIterations       int     `json:"maxIterations"`
	ComparisonsPerMatch int     `json:"comparisonsPerMatch"` // majority arbitration vs champion
	StepDecay           float64 `json:"stepDecay"`           // optimizer sampling decay per iteration
	InitialTemperature  float64 `json:"initialTemperature"`
	// FixedReferenceMode selects the open-source reference behavior (compare
	// each workspace against a fixed reference, then arbitrate). false selects
	// the paper's Algorithm 1 direct comparison against the retained best.
	FixedReferenceMode bool `json:"fixedReferenceMode"`
	// HopPolicy is "nudge" (record hop violations as feedback) or "hard_fail".
	HopPolicy string `json:"hopPolicy"`
	// MaxOptimizerRetries bounds strict-schema re-prompting per revision.
	MaxOptimizerRetries int `json:"maxOptimizerRetries"`
}

// CollectConfig controls the outer-loop rollout sweep.
type CollectConfig struct {
	SeedsPerTask   int   `json:"seedsPerTask"`
	MaxConcurrency int   `json:"maxConcurrency"`
	SeedBase       int64 `json:"seedBase"`
}

// SelectConfig controls trajectory selection for SFT.
type SelectConfig struct {
	TrainPerTask int `json:"trainPerTask"`
	ValPerTask   int `json:"valPerTask"`
}

// RunRecord is one persisted seed execution of a workflow.
type RunRecord struct {
	ID           string     `json:"id"`
	StudyID      string     `json:"studyId"`
	WorkflowHash string     `json:"workflowHash"`
	Seed         int64      `json:"seed"`
	Workspace    Workspace  `json:"workspace"`
	Trajectory   Trajectory `json:"trajectory"`
	Tokens       int        `json:"tokens"`
	// Score is the Bradley-Terry strength after ranking; 0 until ranked.
	Score     float64   `json:"score"`
	Rank      int       `json:"rank"`
	CreatedAt time.Time `json:"createdAt"`
}

// JudgmentRecord is one persisted pairwise judgment, kept for audit.
type JudgmentRecord struct {
	Decision   *DecisionObservation `json:"decision,omitempty"`
	ID         string               `json:"id"`
	StudyID    string               `json:"studyId"`
	Kind       string               `json:"kind"` // "pairwise" | "fixed_reference" | "external_audit"
	LeftRunID  string               `json:"leftRunId,omitempty"`
	RightRunID string               `json:"rightRunId,omitempty"`
	Preference Preference           `json:"preference"`
	Judge      string               `json:"judge"` // "self" | "external"
	CreatedAt  time.Time            `json:"createdAt"`
}

// Study is one persisted MASS study: a task, a generation, the loop state, and
// the lineage needed to audit every trajectory it exports.
type Study struct {
	Decision   DecisionConfig `json:"decision"`
	ID         string         `json:"id"`
	Task       Task           `json:"task"`
	Generation int            `json:"generation"`
	Models     ModelRoles     `json:"models"`
	Search     SearchConfig   `json:"search"`
	Collect    CollectConfig  `json:"collect"`
	Select     SelectConfig   `json:"select"`
	Budget     Budget         `json:"budget"`

	Champion    *WorkflowSpec `json:"champion,omitempty"`
	ChampionRun *RunRecord    `json:"championRun,omitempty"`
	Feedback    []Feedback    `json:"feedback,omitempty"`
	Iteration   int           `json:"iteration"`
	Seeds       []int64       `json:"seeds,omitempty"`

	// RegressionFlag is set when the champion's score drops sharply after a
	// strong iteration (paper Fig. 8); human review consumes trajectories only
	// after it is cleared.
	RegressionFlag bool      `json:"regressionFlag"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// Sampling carries optimizer decoding parameters. Step decay lowers these over
// iterations — the "learning-rate scheduler" the paper calls for in text-space
// search. Providers that accept extra params can map these through
// llm.NormalizeExtraParams.
type Sampling struct {
	Temperature float64 `json:"temperature"`
	TopP        float64 `json:"topP,omitempty"`
}

// StepSampling computes the sampling schedule for an iteration under step
// decay: temperature = initial * decay^iteration, floored at 0.1.
func StepSampling(cfg SearchConfig, iteration int) Sampling {
	temp := cfg.InitialTemperature
	if temp <= 0 {
		temp = 1.0
	}
	decay := cfg.StepDecay
	if decay <= 0 || decay > 1 {
		decay = 1.0
	}
	for i := 0; i < iteration; i++ {
		temp *= decay
	}
	if temp < 0.1 {
		temp = 0.1
	}
	return Sampling{Temperature: temp, TopP: 1.0}
}
