package agentd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/persistence"
	"manifold/internal/policy"
	transitdomain "manifold/internal/transit"
)

func (a *app) debugBeliefsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.mgr == nil || a.mgr.Belief == nil {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		basePath := "/api/beliefs"
		path := strings.Trim(strings.TrimPrefix(r.URL.Path, basePath), "/")
		if path == "" {
			writeJSON(w, http.StatusOK, map[string]string{
				"search":     basePath + "/search",
				"belief":     basePath + "/{beliefID}",
				"evidence":   basePath + "/evidence",
				"promotions": basePath + "/promotions",
				"influence":  basePath + "/influence",
				"policies":   basePath + "/policies",
				"candidates": basePath + "/candidates",
				"sources":    basePath + "/sources",
			})
			return
		}

		switch {
		case path == "search":
			a.handleDebugBeliefSearch(w, r)
		case path == "evidence":
			a.handleDebugBeliefEvidence(w, r)
		case path == "promotions":
			a.handleDebugBeliefPromotions(w, r)
		case path == "influence":
			a.handleDebugBeliefInfluence(w, r)
		case path == "policies":
			a.handleDebugBeliefPolicies(w, r)
		case path == "sources":
			a.handleBeliefSources(w, r)
		case path == "candidates":
			a.handleDebugBeliefCandidates(w, r)
		case strings.HasSuffix(path, "/accept"):
			a.handleDebugBeliefCandidateReview(w, r, strings.TrimSuffix(path, "/accept"), true)
		case strings.HasSuffix(path, "/reject"):
			a.handleDebugBeliefCandidateReview(w, r, strings.TrimSuffix(path, "/reject"), false)
		case strings.HasSuffix(path, "/retract"):
			a.handleDebugBeliefRetract(w, r, strings.TrimSuffix(path, "/retract"))
		case strings.HasSuffix(path, "/supersede"):
			a.handleDebugBeliefSupersede(w, r, strings.TrimSuffix(path, "/supersede"))
		default:
			a.handleDebugBeliefDetail(w, r, path)
		}
	}
}

func (a *app) handleDebugBeliefSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	query := belief.SearchQuery{
		TenantID: tenantID,
		ScopeIDs: splitQueryCSV(r, "scope_id"),
		Query:    strings.TrimSpace(r.URL.Query().Get("q")),
		Statuses: parseBeliefStatuses(r),
		Limit:    parseIntQuery(r, "limit"),
	}
	results, err := a.mgr.Belief.SearchBeliefs(r.Context(), query)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, results)
}

func (a *app) handleDebugBeliefDetail(w http.ResponseWriter, r *http.Request, beliefID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	beliefID = strings.Trim(beliefID, "/")
	item, ok, err := a.mgr.Belief.GetBelief(r.Context(), tenantID, beliefID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	evidence, _ := a.mgr.Belief.ListEvidence(r.Context(), belief.EvidenceQuery{TenantID: tenantID, BeliefID: beliefID, Limit: 50})
	promotions, _ := a.mgr.Belief.ListPromotions(r.Context(), belief.PromotionQuery{TenantID: tenantID, BeliefID: beliefID, Limit: 50})
	writeJSON(w, http.StatusOK, map[string]any{
		"belief":     item,
		"evidence":   evidence,
		"promotions": promotions,
		"sources":    a.beliefSources(r.Context(), tenantID, item),
	})
}

func (a *app) handleDebugBeliefEvidence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	items, err := a.mgr.Belief.ListEvidence(r.Context(), belief.EvidenceQuery{
		TenantID:  tenantID,
		BeliefID:  strings.TrimSpace(r.URL.Query().Get("belief_id")),
		EpisodeID: strings.TrimSpace(r.URL.Query().Get("episode_id")),
		SourceID:  strings.TrimSpace(r.URL.Query().Get("source_id")),
		Source:    belief.SourceKind(strings.TrimSpace(r.URL.Query().Get("source_kind"))),
		Polarity:  belief.EvidencePolarity(strings.TrimSpace(r.URL.Query().Get("polarity"))),
		Limit:     parseIntQuery(r, "limit"),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (a *app) handleDebugBeliefPromotions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	items, err := a.mgr.Belief.ListPromotions(r.Context(), belief.PromotionQuery{
		TenantID:  tenantID,
		BeliefID:  strings.TrimSpace(r.URL.Query().Get("belief_id")),
		FromScope: strings.TrimSpace(r.URL.Query().Get("from_scope")),
		ToScope:   strings.TrimSpace(r.URL.Query().Get("to_scope")),
		Limit:     parseIntQuery(r, "limit"),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (a *app) handleDebugBeliefCandidates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	items, err := a.mgr.Belief.ListCandidates(r.Context(), belief.CandidateQuery{
		TenantID:         tenantID,
		EpisodeID:        strings.TrimSpace(r.URL.Query().Get("episode_id")),
		ReviewState:      belief.ReviewState(strings.TrimSpace(r.URL.Query().Get("review_state"))),
		ValidationStatus: belief.CandidateValidationStatus(strings.TrimSpace(r.URL.Query().Get("validation_status"))),
		Limit:            parseIntQuery(r, "limit"),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (a *app) handleDebugBeliefCandidateReview(w http.ResponseWriter, r *http.Request, candidatePath string, accept bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	candidateID := strings.Trim(strings.TrimPrefix(candidatePath, "candidates/"), "/")
	if candidateID == "" || candidateID == candidatePath {
		http.NotFound(w, r)
		return
	}
	record, ok, err := a.mgr.Belief.GetCandidate(r.Context(), tenantID, candidateID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !accept {
		record.ReviewState = belief.ReviewStateOperatorRejected
		record.ValidationStatus = belief.CandidateValidationRejected
		if strings.TrimSpace(record.RejectionReason) == "" {
			record.RejectionReason = "operator rejected"
		}
		updated, err := a.mgr.Belief.RecordCandidate(r.Context(), record)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, updated)
		return
	}
	episode, ok, err := a.mgr.Belief.GetEpisode(r.Context(), tenantID, record.EpisodeID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Errorf("candidate episode not found"))
		return
	}
	// The owner may put it in better words before keeping it.
	var req struct {
		Statement string `json:"statement"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if statement := belief.NormalizeStatement(req.Statement); statement != "" {
		record.Statement = statement
		record.StatementHash = belief.StatementHash(statement)
	}
	applied, err := belief.ApplyCandidate(r.Context(), a.mgr.Belief, episode, belief.Candidate{
		Statement:     record.Statement,
		StatementHash: record.StatementHash,
		Kind:          record.Kind,
		Enforcement:   record.Enforcement,
		SourceQuality: record.SourceQuality,
		ReviewState:   belief.ReviewStateOperatorApproved,
		Confidence:    record.Confidence,
		Polarity:      record.Polarity,
		EvidenceNote:  record.EvidenceNote,
		Metadata:      record.Metadata,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	record.ReviewState = belief.ReviewStateOperatorApproved
	record.ValidationStatus = belief.CandidateValidationAccepted
	record.AcceptedBeliefID = applied.ID
	updated, err := a.mgr.Belief.RecordCandidate(r.Context(), record)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidate": updated, "belief": applied})
}

func (a *app) handleDebugBeliefInfluence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	retriever := a.applyRAGEvidenceBlend(belief.NewGraphEnrichedRetriever(a.mgr.Belief, a.mgr.Graph, 2))
	results, err := retriever.Retrieve(r.Context(), belief.RetrievalRequest{
		TenantID:              tenantID,
		UserID:                tenantID,
		ProjectID:             strings.TrimSpace(r.URL.Query().Get("project_id")),
		ObjectiveID:           strings.TrimSpace(r.URL.Query().Get("objective_id")),
		SessionID:             strings.TrimSpace(r.URL.Query().Get("session_id")),
		Role:                  strings.TrimSpace(r.URL.Query().Get("role")),
		Query:                 strings.TrimSpace(r.URL.Query().Get("q")),
		Limit:                 parseIntQuery(r, "limit"),
		MinConfidence:         a.cfg.BeliefMemory.Retrieval.MinConfidence,
		IncludeContradictions: a.cfg.BeliefMemory.Retrieval.IncludeContradictions,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	prompt := belief.BuildPromptSection(results, belief.PromptOptions{MaxBeliefs: parseIntQuery(r, "max_beliefs"), MaxTokens: parseIntQuery(r, "max_tokens")})
	labelled := make([]map[string]any, 0, len(results))
	for _, item := range results {
		source := "belief"
		if item.Belief.Metadata != nil {
			if v, ok := item.Belief.Metadata["source"].(string); ok && v != "" {
				source = v
			}
		}
		labelled = append(labelled, map[string]any{
			"source": source,
			"result": item,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": labelled, "prompt": prompt})
}

func (a *app) handleDebugBeliefPolicies(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if a.transitService == nil {
		http.NotFound(w, r)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	prefixes := []string{fmt.Sprintf("constraint/org/%d/", tenantID), fmt.Sprintf("policy/org/%d/", tenantID)}
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	if projectID != "" {
		prefixes = append(prefixes, "constraint/project/"+projectID+"/")
		if role != "" {
			prefixes = append(prefixes, "policy/project/"+projectID+"/role/"+role+"/")
		}
	}
	keys := make([]string, 0)
	for _, prefix := range prefixes {
		items, err := a.transitService.ListKeys(r.Context(), tenantID, transitdomain.ListRequest{Prefix: prefix, Limit: 100})
		if err != nil {
			writeTransitError(w, err)
			return
		}
		for _, item := range items {
			keys = append(keys, item.KeyName)
		}
	}
	if len(keys) == 0 {
		writeJSON(w, http.StatusOK, []policy.Record{})
		return
	}
	records, err := a.transitService.GetMemory(r.Context(), tenantID, keys)
	if err != nil {
		writeTransitError(w, err)
		return
	}
	out := make([]policy.Record, 0, len(records))
	for _, record := range records {
		if decoded, ok := policy.DecodeTransitRecord(record); ok {
			out = append(out, decoded)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *app) handleDebugBeliefRetract(w http.ResponseWriter, r *http.Request, beliefID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	actorID := tenantID
	item, err := (belief.LifecycleService{Store: a.mgr.Belief, Graph: a.mgr.Graph}).Retract(r.Context(), tenantID, strings.Trim(beliefID, "/"), req.Reason, &actorID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (a *app) handleDebugBeliefSupersede(w http.ResponseWriter, r *http.Request, beliefID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Statement  string  `json:"statement"`
		Confidence float64 `json:"confidence"`
		Reason     string  `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_, replacement, err := (belief.LifecycleService{Store: a.mgr.Belief, Graph: a.mgr.Graph}).Supersede(r.Context(), tenantID, strings.Trim(beliefID, "/"), belief.Belief{
		Statement:   req.Statement,
		Confidence:  req.Confidence,
		ReviewState: belief.ReviewStateOperatorApproved,
	}, req.Reason)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, replacement)
}

// debugBeliefTenantID names the local owner; a user_id query is ignored.
func (a *app) debugBeliefTenantID(*http.Request) (int64, error) {
	return systemUserID, nil
}

func parseBeliefStatuses(r *http.Request) []belief.BeliefStatus {
	values := splitQueryCSV(r, "status")
	out := make([]belief.BeliefStatus, 0, len(values))
	for _, value := range values {
		out = append(out, belief.BeliefStatus(value))
	}
	return out
}

func splitQueryCSV(r *http.Request, key string) []string {
	values := r.URL.Query()[key]
	if len(values) == 0 {
		values = []string{r.URL.Query().Get(key)}
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	return out
}

// parseIntQuery reads an optional integer query parameter. A missing or
// malformed value reads as zero.
func parseIntQuery(r *http.Request, key string) int {
	value := strings.TrimSpace(r.URL.Query().Get(key))
	if value == "" {
		return 0
	}
	var parsed int
	_, _ = fmt.Sscanf(value, "%d", &parsed)
	return parsed
}

func writeTransitError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, persistence.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, persistence.ErrRevisionConflict):
		writeError(w, http.StatusConflict, err)
	default:
		writeError(w, http.StatusBadRequest, err)
	}
}
