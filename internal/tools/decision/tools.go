package decisiontools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"manifold/internal/agent/memory/archaeology"
	"manifold/internal/agent/memory/artifact"
	"manifold/internal/agent/memory/belief"
	decisionmem "manifold/internal/agent/memory/decision"
)

const systemUserID int64 = 0

type searchTool struct {
	store decisionmem.Store
}

type reconstructTool struct {
	service *archaeology.Service
}

type recordTool struct {
	service *decisionmem.Service
}

type reviewTool struct {
	service *decisionmem.Service
}

// NewSearchTool returns a tool for retrieving recorded decisions.
func NewSearchTool(store decisionmem.Store) *searchTool {
	return &searchTool{store: store}
}

// NewReconstructTool returns a tool for reconstructing why decisions exist.
func NewReconstructTool(decisions *decisionmem.Service, beliefs belief.Store, artifacts artifact.Store) *reconstructTool {
	return &reconstructTool{service: &archaeology.Service{
		Decisions: decisions,
		Beliefs:   beliefs,
		Artifacts: artifacts,
	}}
}

// NewRecordTool returns a tool for recording explicit operator decisions.
func NewRecordTool(service *decisionmem.Service) *recordTool {
	return &recordTool{service: service}
}

// NewReviewTool returns a tool for reviewing candidates and lifecycle state.
func NewReviewTool(service *decisionmem.Service) *reviewTool {
	return &reviewTool{service: service}
}

func (t *searchTool) Name() string      { return "decision_search" }
func (t *reconstructTool) Name() string { return "decision_reconstruct" }
func (t *recordTool) Name() string      { return "decision_record" }
func (t *reviewTool) Name() string      { return "decision_review" }

func (t *searchTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Search recorded architecture, implementation, and product decisions.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":    map[string]any{"type": "string", "description": "Free-text search query matching decision titles, statements, or rationale."},
				"scopeIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional list of project or workspace scope IDs to filter by."},
				"statuses": map[string]any{"type": "array", "description": "Filter by lifecycle status.", "items": map[string]any{
					"type": "string",
					"enum": []any{"proposed", "active", "stale", "superseded", "revoked"},
				}},
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "description": "Maximum number of decisions to return (1-50)."},
			},
		},
	}
}

func (t *reconstructTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Reconstruct the evidence, assumptions, alternatives, and lifecycle history behind matching decisions.",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"query"},
			"properties": map[string]any{
				"query":        map[string]any{"type": "string", "description": "Topic or question used to locate relevant decisions."},
				"scopeIds":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional list of scope IDs to restrict the search."},
				"includeStale": map[string]any{"type": "boolean", "description": "Include stale or superseded decisions in the reconstruction."},
				"maxDecisions": map[string]any{"type": "integer", "minimum": 1, "maximum": 10, "description": "Maximum number of decisions to reconstruct (1-10)."},
				"asOf":         map[string]any{"type": "string", "format": "date-time", "description": "Optional RFC3339 timestamp to reconstruct state as of that moment."},
			},
		},
	}
}

func (t *recordTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Record an explicit decision with optional evidence, assumptions, and rejected alternatives.",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"scopeId", "statement"},
			"properties": map[string]any{
				"scopeId":     map[string]any{"type": "string", "description": "Project or domain scope ID owning this decision."},
				"episodeId":   map[string]any{"type": "string", "description": "Optional run or conversation episode ID associated with this decision."},
				"title":       map[string]any{"type": "string", "description": "Short human-readable summary title."},
				"statement":   map[string]any{"type": "string", "description": "Clear, declarative statement of what was decided."},
				"rationale":   map[string]any{"type": "string", "description": "Reasoning explaining why this decision was chosen."},
				"status":      decisionStatusSchema(),
				"reviewState": reviewStateSchema(),
				"confidence":  map[string]any{"type": "number", "minimum": 0, "maximum": 1, "description": "Confidence score from 0.0 to 1.0."},
				"evidence":    evidenceArraySchema(),
				"assumptions": assumptionArraySchema(),
				"alternatives": map[string]any{"type": "array", "description": "Rejected alternatives considered.", "items": map[string]any{
					"type":     "object",
					"required": []string{"statement"},
					"properties": map[string]any{
						"statement":       map[string]any{"type": "string", "description": "Alternative option that was considered."},
						"rejectionReason": map[string]any{"type": "string", "description": "Why this alternative was not chosen."},
					},
				}},
				"metadata": map[string]any{"type": "object", "description": "Optional free-form key/value metadata."},
			},
		},
	}
}

func (t *reviewTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Review decision candidates or update recorded decision lifecycle state.",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"action"},
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"description": "Lifecycle or review operation to perform.",
					"enum":        []any{"accept_candidate", "reject_candidate", "reaffirm", "revoke", "mark_stale", "needs_review", "supersede"},
				},
				"candidateId":  map[string]any{"type": "string", "description": "Candidate ID for accept_candidate or reject_candidate."},
				"decisionId":   map[string]any{"type": "string", "description": "Existing decision ID for lifecycle transitions."},
				"reason":       map[string]any{"type": "string", "description": "Explanation recorded with the review or transition."},
				"triggerId":    map[string]any{"type": "string", "description": "Optional ID of the event or finding that triggered this review."},
				"supersededBy": map[string]any{"type": "string", "description": "ID of the replacing decision when action is supersede."},
				"replacement":  decisionReplacementSchema(),
			},
		},
	}
}

func decisionStatusSchema() map[string]any {
	return map[string]any{"type": "string", "enum": []any{"proposed", "active", "stale", "superseded", "revoked"}}
}

func reviewStateSchema() map[string]any {
	return map[string]any{"type": "string", "enum": []any{"auto_active", "needs_review", "operator_approved", "operator_rejected"}}
}

func evidenceArraySchema() map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{
		"type":     "object",
		"required": []string{"sourceKind", "sourceId"},
		"properties": map[string]any{
			"sourceKind": map[string]any{"type": "string"},
			"sourceId":   map[string]any{"type": "string"},
			"polarity":   map[string]any{"type": "string", "enum": []any{"for", "against"}},
			"weight":     map[string]any{"type": "number"},
			"note":       map[string]any{"type": "string"},
		},
	}}
}

func assumptionArraySchema() map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{
		"type":     "object",
		"required": []string{"beliefId"},
		"properties": map[string]any{
			"beliefId":                  map[string]any{"type": "string"},
			"criticality":               map[string]any{"type": "string", "enum": []any{"load_bearing", "supporting", "contextual"}},
			"beliefStatementAtLink":     map[string]any{"type": "string"},
			"beliefConfidenceAtLink":    map[string]any{"type": "number"},
			"note":                      map[string]any{"type": "string"},
			"belief_statement_at_link":  map[string]any{"type": "string"},
			"belief_confidence_at_link": map[string]any{"type": "number"},
		},
	}}
}

func decisionReplacementSchema() map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []string{"scopeId", "statement"},
		"properties": map[string]any{
			"scopeId":     map[string]any{"type": "string"},
			"episodeId":   map[string]any{"type": "string"},
			"title":       map[string]any{"type": "string"},
			"statement":   map[string]any{"type": "string"},
			"rationale":   map[string]any{"type": "string"},
			"status":      decisionStatusSchema(),
			"reviewState": reviewStateSchema(),
			"confidence":  map[string]any{"type": "number", "minimum": 0, "maximum": 1},
			"evidence":    evidenceArraySchema(),
			"assumptions": assumptionArraySchema(),
			"alternatives": map[string]any{"type": "array", "items": map[string]any{
				"type":     "object",
				"required": []string{"statement"},
				"properties": map[string]any{
					"statement":       map[string]any{"type": "string"},
					"rejectionReason": map[string]any{"type": "string"},
				},
			}},
			"metadata": map[string]any{"type": "object"},
		},
	}
}

func (t *searchTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	if t == nil || t.store == nil {
		return nil, decisionmem.ErrStoreRequired
	}
	var args struct {
		Query    string                       `json:"query"`
		ScopeIDs []string                     `json:"scopeIds"`
		Statuses []decisionmem.DecisionStatus `json:"statuses"`
		Limit    int                          `json:"limit"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	return t.store.SearchDecisions(ctx, decisionmem.SearchQuery{
		TenantID: currentTenantID(ctx),
		Query:    args.Query,
		ScopeIDs: args.ScopeIDs,
		Statuses: args.Statuses,
		Limit:    args.Limit,
	})
}

func (t *reconstructTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	if t == nil || t.service == nil {
		return nil, decisionmem.ErrStoreRequired
	}
	var args struct {
		Query        string   `json:"query"`
		ScopeIDs     []string `json:"scopeIds"`
		IncludeStale bool     `json:"includeStale"`
		MaxDecisions int      `json:"maxDecisions"`
		AsOf         string   `json:"asOf"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	var asOf *time.Time
	if strings.TrimSpace(args.AsOf) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(args.AsOf))
		if err != nil {
			return nil, err
		}
		asOf = &parsed
	}
	return t.service.Reconstruct(ctx, currentTenantID(ctx), args.Query, archaeology.ReconstructOptions{
		ScopeIDs:     args.ScopeIDs,
		AsOf:         asOf,
		IncludeStale: args.IncludeStale,
		MaxDecisions: args.MaxDecisions,
	})
}

func (t *recordTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	if t == nil || t.service == nil || t.service.Store == nil {
		return nil, decisionmem.ErrStoreRequired
	}
	var args recordArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	tenantID := currentTenantID(ctx)
	var actor *int64 // an agent tool, never a signed-in person
	recorded, err := t.service.CreateDecision(ctx, decisionmem.Decision{
		TenantID:    tenantID,
		ScopeID:     strings.TrimSpace(args.ScopeID),
		EpisodeID:   strings.TrimSpace(args.EpisodeID),
		Title:       strings.TrimSpace(args.Title),
		Statement:   strings.TrimSpace(args.Statement),
		Rationale:   strings.TrimSpace(args.Rationale),
		DecidedBy:   decidedBy(actor),
		Status:      decisionmem.NormalizeDecisionStatus(args.Status),
		ReviewState: decisionmem.NormalizeReviewState(args.ReviewState),
		Confidence:  args.Confidence,
		Metadata:    args.Metadata,
	})
	if err != nil {
		return nil, err
	}
	evidence, assumptions, alternatives, err := t.attachContext(ctx, tenantID, recorded.ID, args)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"decision":     recorded,
		"evidence":     evidence,
		"assumptions":  assumptions,
		"alternatives": alternatives,
	}, nil
}

func (t *recordTool) attachContext(ctx context.Context, tenantID int64, decisionID string, args recordArgs) ([]decisionmem.DecisionEvidence, []decisionmem.AssumptionLink, []decisionmem.Alternative, error) {
	evidence := make([]decisionmem.DecisionEvidence, 0, len(args.Evidence))
	for _, ev := range args.Evidence {
		if strings.TrimSpace(ev.SourceKind) == "" || strings.TrimSpace(ev.SourceID) == "" {
			continue
		}
		if ev.Weight == 0 {
			ev.Weight = 1
		}
		created, err := t.service.Store.AddEvidence(ctx, decisionmem.DecisionEvidence{
			TenantID:   tenantID,
			DecisionID: decisionID,
			SourceKind: strings.TrimSpace(ev.SourceKind),
			SourceID:   strings.TrimSpace(ev.SourceID),
			Polarity:   decisionmem.NormalizeEvidencePolarity(ev.Polarity),
			Weight:     ev.Weight,
			Note:       strings.TrimSpace(ev.Note),
		})
		if err != nil {
			return nil, nil, nil, err
		}
		evidence = append(evidence, created)
	}
	assumptions := make([]decisionmem.AssumptionLink, 0, len(args.Assumptions))
	for _, assumption := range args.Assumptions {
		if strings.TrimSpace(assumption.BeliefID) == "" {
			continue
		}
		statement := firstNonEmpty(assumption.BeliefStatementAtLink, assumption.BeliefStatementAtLinkSnake)
		confidence := assumption.BeliefConfidenceAtLink
		if confidence == 0 {
			confidence = assumption.BeliefConfidenceAtLinkSnake
		}
		created, err := t.service.Store.AddAssumption(ctx, decisionmem.AssumptionLink{
			TenantID:               tenantID,
			DecisionID:             decisionID,
			BeliefID:               strings.TrimSpace(assumption.BeliefID),
			Criticality:            decisionmem.NormalizeAssumptionCriticality(assumption.Criticality),
			BeliefStatementAtLink:  strings.TrimSpace(statement),
			BeliefConfidenceAtLink: confidence,
			Note:                   strings.TrimSpace(assumption.Note),
		})
		if err != nil {
			return nil, nil, nil, err
		}
		assumptions = append(assumptions, created)
	}
	alternatives := make([]decisionmem.Alternative, 0, len(args.Alternatives))
	for _, alt := range args.Alternatives {
		if strings.TrimSpace(alt.Statement) == "" {
			continue
		}
		created, err := t.service.Store.AddAlternative(ctx, decisionmem.Alternative{
			TenantID:        tenantID,
			DecisionID:      decisionID,
			Statement:       strings.TrimSpace(alt.Statement),
			RejectionReason: strings.TrimSpace(alt.RejectionReason),
		})
		if err != nil {
			return nil, nil, nil, err
		}
		alternatives = append(alternatives, created)
	}
	return evidence, assumptions, alternatives, nil
}

func (t *reviewTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	if t == nil || t.service == nil || t.service.Store == nil {
		return nil, decisionmem.ErrStoreRequired
	}
	var args struct {
		Action       string      `json:"action"`
		CandidateID  string      `json:"candidateId"`
		DecisionID   string      `json:"decisionId"`
		Reason       string      `json:"reason"`
		TriggerID    string      `json:"triggerId"`
		SupersededBy string      `json:"supersededBy"`
		Replacement  *recordArgs `json:"replacement"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	tenantID := currentTenantID(ctx)
	var actor *int64 // an agent tool, never a signed-in person
	switch strings.TrimSpace(args.Action) {
	case "accept_candidate":
		return t.service.AcceptCandidate(ctx, tenantID, args.CandidateID, actor)
	case "reject_candidate":
		return t.rejectCandidate(ctx, tenantID, args.CandidateID, args.Reason)
	case "reaffirm":
		return t.service.ReaffirmDecision(ctx, tenantID, args.DecisionID, args.Reason, actor)
	case "revoke":
		return t.service.RevokeDecision(ctx, tenantID, args.DecisionID, args.Reason, actor)
	case "mark_stale":
		return t.service.TransitionDecision(ctx, tenantID, args.DecisionID, decisionmem.DecisionStatusStale, decisionmem.TransitionRequest{
			Reason:       args.Reason,
			TriggerKind:  decisionmem.TriggerOperator,
			TriggerID:    args.TriggerID,
			ActorUserID:  actor,
			SupersededBy: args.SupersededBy,
		})
	case "needs_review":
		return t.service.MarkNeedsReview(ctx, tenantID, args.DecisionID, args.Reason, args.TriggerID)
	case "supersede":
		return t.supersede(ctx, supersedeRequest{
			TenantID:     tenantID,
			Actor:        actor,
			DecisionID:   args.DecisionID,
			SupersededBy: args.SupersededBy,
			Reason:       args.Reason,
			Replacement:  args.Replacement,
		})
	default:
		return nil, errors.New("unsupported decision review action")
	}
}

type supersedeRequest struct {
	TenantID     int64
	Actor        *int64
	DecisionID   string
	SupersededBy string
	Reason       string
	Replacement  *recordArgs
}

func (t *reviewTool) supersede(ctx context.Context, req supersedeRequest) (any, error) {
	replacementID := strings.TrimSpace(req.SupersededBy)
	hasReplacement := req.Replacement != nil
	hasReplacementID := replacementID != ""
	switch {
	case !hasReplacement && !hasReplacementID:
		return nil, errors.New("supersede requires replacement or supersededBy")
	case hasReplacement && hasReplacementID:
		return nil, errors.New("supersede requires exactly one of replacement or supersededBy")
	case hasReplacement:
		return t.supersedeWithReplacement(ctx, req.TenantID, req.Actor, req.DecisionID, req.Reason, *req.Replacement)
	default:
		return t.supersedeWithExistingDecision(ctx, req.TenantID, req.Actor, req.DecisionID, replacementID, req.Reason)
	}
}

func (t *reviewTool) supersedeWithReplacement(ctx context.Context, tenantID int64, actor *int64, decisionID, reason string, replacement recordArgs) (any, error) {
	if strings.TrimSpace(replacement.ScopeID) == "" {
		return nil, errors.New("replacement scopeId is required")
	}
	if strings.TrimSpace(replacement.Statement) == "" {
		return nil, errors.New("replacement statement is required")
	}
	reviewState := replacement.ReviewState
	if reviewState == "" {
		reviewState = decisionmem.ReviewStateOperatorApproved
	}
	old, created, err := t.service.Supersede(ctx, tenantID, decisionID, decisionmem.Decision{
		ScopeID:     strings.TrimSpace(replacement.ScopeID),
		EpisodeID:   strings.TrimSpace(replacement.EpisodeID),
		Title:       strings.TrimSpace(replacement.Title),
		Statement:   strings.TrimSpace(replacement.Statement),
		Rationale:   strings.TrimSpace(replacement.Rationale),
		DecidedBy:   decidedBy(actor),
		Status:      decisionmem.NormalizeDecisionStatus(replacement.Status),
		ReviewState: decisionmem.NormalizeReviewState(reviewState),
		Confidence:  replacement.Confidence,
		Metadata:    replacement.Metadata,
	}, reason, actor)
	if err != nil {
		return nil, err
	}
	evidence, assumptions, alternatives, err := (&recordTool{service: t.service}).attachContext(ctx, tenantID, created.ID, replacement)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"decision":     old,
		"replacement":  created,
		"evidence":     evidence,
		"assumptions":  assumptions,
		"alternatives": alternatives,
	}, nil
}

func (t *reviewTool) supersedeWithExistingDecision(ctx context.Context, tenantID int64, actor *int64, decisionID, replacementID, reason string) (any, error) {
	replacement, ok, err := t.service.Store.GetDecision(ctx, tenantID, replacementID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("replacement decision not found")
	}
	replacementStatus := decisionmem.NormalizeDecisionStatus(replacement.Status)
	if replacementStatus != decisionmem.DecisionStatusActive && replacementStatus != decisionmem.DecisionStatusProposed {
		return nil, errors.New("replacement decision must be active or proposed")
	}
	old, err := t.service.TransitionDecision(ctx, tenantID, decisionID, decisionmem.DecisionStatusSuperseded, decisionmem.TransitionRequest{
		Reason:       reason,
		TriggerKind:  decisionmem.TriggerSupersession,
		TriggerID:    replacementID,
		ActorUserID:  actor,
		SupersededBy: replacementID,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"decision":    old,
		"replacement": replacement,
	}, nil
}

func (t *reviewTool) rejectCandidate(ctx context.Context, tenantID int64, candidateID, reason string) (decisionmem.Candidate, error) {
	candidate, ok, err := t.service.Store.GetCandidate(ctx, tenantID, strings.TrimSpace(candidateID))
	if err != nil || !ok {
		if err != nil {
			return decisionmem.Candidate{}, err
		}
		return decisionmem.Candidate{}, errors.New("candidate not found")
	}
	candidate.ValidationStatus = decisionmem.CandidateValidationRejected
	candidate.ReviewState = decisionmem.ReviewStateOperatorRejected
	candidate.RejectionReason = strings.TrimSpace(reason)
	return t.service.Store.RecordCandidate(ctx, candidate)
}

type recordArgs struct {
	ScopeID      string                     `json:"scopeId"`
	EpisodeID    string                     `json:"episodeId"`
	Title        string                     `json:"title"`
	Statement    string                     `json:"statement"`
	Rationale    string                     `json:"rationale"`
	Status       decisionmem.DecisionStatus `json:"status"`
	ReviewState  decisionmem.ReviewState    `json:"reviewState"`
	Confidence   float64                    `json:"confidence"`
	Evidence     []recordEvidenceArg        `json:"evidence"`
	Assumptions  []recordAssumptionArg      `json:"assumptions"`
	Alternatives []recordAlternativeArg     `json:"alternatives"`
	Metadata     map[string]any             `json:"metadata"`
}

type recordEvidenceArg struct {
	SourceKind string                       `json:"sourceKind"`
	SourceID   string                       `json:"sourceId"`
	Polarity   decisionmem.EvidencePolarity `json:"polarity"`
	Weight     float64                      `json:"weight"`
	Note       string                       `json:"note"`
}

type recordAssumptionArg struct {
	BeliefID                    string                            `json:"beliefId"`
	Criticality                 decisionmem.AssumptionCriticality `json:"criticality"`
	BeliefStatementAtLink       string                            `json:"beliefStatementAtLink"`
	BeliefConfidenceAtLink      float64                           `json:"beliefConfidenceAtLink"`
	BeliefStatementAtLinkSnake  string                            `json:"belief_statement_at_link"`
	BeliefConfidenceAtLinkSnake float64                           `json:"belief_confidence_at_link"`
	Note                        string                            `json:"note"`
}

type recordAlternativeArg struct {
	Statement       string `json:"statement"`
	RejectionReason string `json:"rejectionReason"`
}

// currentTenantID names the single local owner of decision records.
func currentTenantID(context.Context) int64 {
	return systemUserID
}

func decidedBy(actor *int64) string {
	if actor == nil {
		return "tool:decision_record"
	}
	return "human:" + jsonNumber(*actor)
}

func jsonNumber(value int64) string {
	b, _ := json.Marshal(value)
	return string(b)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
