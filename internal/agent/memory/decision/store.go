package decision

import "context"

// Store persists decisions, assumptions, alternatives, evidence, transitions, and candidates.
type Store interface {
	Init(ctx context.Context) error
	UpsertDecision(ctx context.Context, d Decision) (Decision, error)
	GetDecision(ctx context.Context, tenantID int64, id string) (Decision, bool, error)
	SearchDecisions(ctx context.Context, q SearchQuery) ([]SearchResult, error)
	AddAssumption(ctx context.Context, a AssumptionLink) (AssumptionLink, error)
	ListAssumptions(ctx context.Context, q AssumptionQuery) ([]AssumptionLink, error)
	AddAlternative(ctx context.Context, alt Alternative) (Alternative, error)
	ListAlternatives(ctx context.Context, tenantID int64, decisionID string) ([]Alternative, error)
	AddEvidence(ctx context.Context, e DecisionEvidence) (DecisionEvidence, error)
	ListEvidence(ctx context.Context, q EvidenceQuery) ([]DecisionEvidence, error)
	RecordTransition(ctx context.Context, t Transition) (Transition, error)
	ListTransitions(ctx context.Context, q TransitionQuery) ([]Transition, error)
	RecordCandidate(ctx context.Context, c Candidate) (Candidate, error)
	GetCandidate(ctx context.Context, tenantID int64, id string) (Candidate, bool, error)
	ListCandidates(ctx context.Context, q CandidateQuery) ([]Candidate, error)
}
