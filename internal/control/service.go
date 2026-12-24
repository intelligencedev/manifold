package control

import (
	"context"
	"slices"
	"strings"

	"manifold/internal/observability"
)

// StatusReader supplies operational health information.
type StatusReader interface {
	Status(ctx context.Context) (Status, error)
}

// AgentReader supplies safe projections of configured agents.
type AgentReader interface {
	ListAgents(ctx context.Context) ([]AgentSummary, error)
	GetAgent(ctx context.Context, name string) (AgentDetail, error)
}

// ProjectReader supplies safe projections of configured projects.
type ProjectReader interface {
	ListProjects(ctx context.Context) ([]ProjectSummary, error)
}

// PricingManager reads and commits pricing rules through the desktop settings journal.
type PricingManager interface {
	GetPricing(ctx context.Context) (uint64, []observability.PriceRule, error)
	UpdatePricing(ctx context.Context, expectedRevision uint64, rules []observability.PriceRule) (uint64, []observability.PriceRule, error)
}

// Service exposes transport-independent Manifold control operations.
type Service struct {
	status   StatusReader
	agents   AgentReader
	projects ProjectReader
	pricing  PricingManager
	ext      ExtendedDependencies
}

// Dependencies injects the narrow domain adapters backing Service.
type Dependencies struct {
	Status   StatusReader
	Agents   AgentReader
	Projects ProjectReader
	Pricing  PricingManager
	Extended ExtendedDependencies
}

// NewService constructs a control service from narrow domain adapters.
func NewService(deps Dependencies) *Service {
	return &Service{
		status:   deps.Status,
		agents:   deps.Agents,
		projects: deps.Projects,
		pricing:  deps.Pricing,
		ext:      deps.Extended,
	}
}

// Status returns application health and active database generation metadata.
func (s *Service) Status(ctx context.Context) (Status, error) {
	if s == nil || s.status == nil {
		return Status{}, NewError(CodeServiceUnavailable, "status service unavailable", nil)
	}
	return s.status.Status(ctx)
}

// ListAgents returns agents visible under the caller's optional allowlist.
// When allowedNames is non-empty, only matching agents are returned.
func (s *Service) ListAgents(ctx context.Context, allowedNames []string) ([]AgentSummary, error) {
	if s == nil || s.agents == nil {
		return nil, NewError(CodeServiceUnavailable, "agent service unavailable", nil)
	}
	all, err := s.agents.ListAgents(ctx)
	if err != nil {
		return nil, AsError(err)
	}
	if len(allowedNames) == 0 {
		if all == nil {
			return []AgentSummary{}, nil
		}
		return all, nil
	}
	allowed := normalizeSet(allowedNames)
	out := make([]AgentSummary, 0, len(all))
	for _, a := range all {
		if _, ok := allowed[strings.ToLower(a.Name)]; ok {
			out = append(out, a)
		}
	}
	return out, nil
}

// GetAgent returns one agent if permitted by allowedNames.
func (s *Service) GetAgent(ctx context.Context, name string, allowedNames []string) (AgentDetail, error) {
	if s == nil || s.agents == nil {
		return AgentDetail{}, NewError(CodeServiceUnavailable, "agent service unavailable", nil)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return AgentDetail{}, NewError(CodeInvalidRequest, "agent name is required", nil)
	}
	if len(allowedNames) > 0 {
		allowed := normalizeSet(allowedNames)
		if _, ok := allowed[strings.ToLower(name)]; !ok {
			return AgentDetail{}, NewError(CodePermissionDenied, "agent not authorized for this token", nil)
		}
	}
	detail, err := s.agents.GetAgent(ctx, name)
	if err != nil {
		return AgentDetail{}, AsError(err)
	}
	return detail, nil
}

// ListProjects returns safe project projections filtered by allowedIDs.
func (s *Service) ListProjects(ctx context.Context, allowedIDs []string) ([]ProjectSummary, error) {
	if s == nil || s.projects == nil {
		return nil, NewError(CodeServiceUnavailable, "project service unavailable", nil)
	}
	all, err := s.projects.ListProjects(ctx)
	if err != nil {
		return nil, AsError(err)
	}
	if len(allowedIDs) == 0 {
		if all == nil {
			return []ProjectSummary{}, nil
		}
		return all, nil
	}
	allowed := normalizeSet(allowedIDs)
	out := make([]ProjectSummary, 0, len(all))
	for _, p := range all {
		if _, ok := allowed[strings.ToLower(p.ID)]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// GetPricing returns the current revisioned pricing configuration.
func (s *Service) GetPricing(ctx context.Context) (PricingState, error) {
	if s == nil || s.pricing == nil {
		return PricingState{}, NewError(CodeServiceUnavailable, "pricing service unavailable", nil)
	}
	rev, rules, err := s.pricing.GetPricing(ctx)
	if err != nil {
		return PricingState{}, AsError(err)
	}
	if rules == nil {
		rules = []observability.PriceRule{}
	}
	copied := slices.Clone(rules)
	return PricingState{
		Domain:          "pricing",
		Revision:        rev,
		Active:          copied,
		Saved:           slices.Clone(copied),
		RestartRequired: false,
		RestartFields:   []string{},
		CommitStatus:    CommitStatusCommitted,
	}, nil
}

// ValidatePricing compiles candidate pricing rules with zero side effects.
func (s *Service) ValidatePricing(_ context.Context, input PricingValidationInput) PricingValidationResult {
	if input.Rules == nil {
		return PricingValidationResult{Valid: false, Error: "rules must be an array"}
	}
	if _, err := observability.CompilePrices(input.Rules); err != nil {
		return PricingValidationResult{Valid: false, RuleCount: len(input.Rules), Error: err.Error()}
	}
	return PricingValidationResult{Valid: true, RuleCount: len(input.Rules)}
}

// UpdatePricing validates and commits pricing rules through the desktop settings journal.
func (s *Service) UpdatePricing(ctx context.Context, input PricingUpdateInput) (PricingState, error) {
	if s == nil || s.pricing == nil {
		return PricingState{}, NewError(CodeServiceUnavailable, "pricing service unavailable", nil)
	}
	if input.Rules == nil {
		return PricingState{}, NewError(CodeInvalidRequest, "rules array is required", nil)
	}
	if _, err := observability.CompilePrices(input.Rules); err != nil {
		return PricingState{}, NewError(CodeValidationFailed, "invalid pricing rules: "+err.Error(), err)
	}
	rev, saved, err := s.pricing.UpdatePricing(ctx, input.ExpectedRevision, input.Rules)
	if err != nil {
		return PricingState{}, AsError(err)
	}
	if saved == nil {
		saved = []observability.PriceRule{}
	}
	copied := slices.Clone(saved)
	return PricingState{
		Domain:          "pricing",
		Revision:        rev,
		Active:          copied,
		Saved:           slices.Clone(copied),
		RestartRequired: false,
		RestartFields:   []string{},
		CommitStatus:    CommitStatusCommitted,
	}, nil
}

func normalizeSet(values []string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, v := range values {
		if trimmed := strings.ToLower(strings.TrimSpace(v)); trimmed != "" {
			set[trimmed] = struct{}{}
		}
	}
	return set
}
