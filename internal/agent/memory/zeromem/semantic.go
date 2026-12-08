package zeromem

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"manifold/internal/judgment"
)

// JudgmentEvaluator is the small boundary used by Zero-Mem. The concrete
// implementation lives in internal/judgment and owns the SDK transport.
type JudgmentEvaluator interface {
	Evaluate(context.Context, any, map[string]judgment.Question) (judgment.Response, error)
}

// SemanticCandidate is an immutable snapshot sent to a semantic evaluator.
// IDs are index-local and are never accepted from model output as authority.
type SemanticCandidate struct {
	ID                 uint32
	SessionID          string
	Speaker            string
	Text               string
	TS                 int64
	Role               EvidenceRole
	Anchor             uint32
	DeterministicScore float32
}

// SemanticSelection is the evaluator's bounded result.
type SemanticSelection struct {
	Selected         []Selected
	Suppressed       map[uint32]bool
	CandidateCount   int
	QuestionCount    int
	Applied          bool
	FallbackReason   string
	Duration         time.Duration
	Model            string
	RequestID        string
	InputTokens      int
	OutputTokens     int
	QuestionVersion  string
	ThresholdProfile string
	EntityMatches    map[uint32]string
	Attribution      map[uint32]string
	Sufficiency      string
	SnapshotRevision uint64
	SnapshotFresh    bool
	IndexedTurns     int
}

// SemanticSelector reranks and relates a closed deterministic candidate set.
type SemanticSelector interface {
	Select(context.Context, string, QueryProfile, []SemanticCandidate, int) (SemanticSelection, error)
}

// SemanticProfiler optionally enriches deterministic query metadata before
// graph and hierarchy routing. It may only choose among code-defined options.
type SemanticProfiler interface {
	Profile(context.Context, string, QueryProfile) (QueryProfile, SemanticSelection, error)
}

// AnswerVerification is a typed support judgment over an answer and the
// selected source passages. It does not authorize or rewrite the answer.
type AnswerVerification struct {
	Status         string
	Confidence     float64
	HasConfidence  bool
	Model          string
	RequestID      string
	FallbackReason string
}

// AnswerVerifier is an optional reader hook for callers that have the final
// answer available. Retrieval remains useful when this hook is not configured.
type AnswerVerifier interface {
	VerifyAnswer(context.Context, string, string, []string) (AnswerVerification, error)
}

// JevSelector uses independent typed Jev questions over a bounded candidate
// snapshot. It never creates or rewrites evidence; code keeps ownership of
// source IDs, scope, thresholds, and suppression policy.
type JevSelector struct {
	RedactText func(string) string
	evaluator  JudgmentEvaluator
	cfg        SemanticConfig
	sem        chan struct{}
	stateMu    sync.Mutex
	failures   int
	openUntil  time.Time
}

// NewJevSelector constructs a selector. A nil evaluator is treated as an
// unavailable optional feature and will return a deterministic fallback.
func NewJevSelector(evaluator JudgmentEvaluator, cfg SemanticConfig) *JevSelector {
	cfg = normalizeSemanticConfig(cfg)
	return &JevSelector{evaluator: evaluator, cfg: cfg, sem: make(chan struct{}, cfg.MaxConcurrent)}
}

// Profile asks three independent questions about the query in one request.
// Exact dates, identifiers, and access boundaries remain code-owned.
func (s *JevSelector) outgoing(text string) string {
	if s.RedactText != nil {
		text = s.RedactText(text)
	}
	return clipSemanticText(text, s.cfg.MaxTextBytes)
}
func (s *JevSelector) outgoingList(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = s.outgoing(v)
	}
	return out
}

func (s *JevSelector) Profile(ctx context.Context, query string, base QueryProfile) (QueryProfile, SemanticSelection, error) {
	started := time.Now()
	diag := SemanticSelection{QuestionVersion: "zeromem-v2", ThresholdProfile: "phase1-default"}
	if s == nil || s.evaluator == nil {
		diag.FallbackReason = "evaluator_unavailable"
		diag.Duration = time.Since(started)
		return base, diag, nil
	}
	if err := s.acquire(ctx); err != nil {
		diag.FallbackReason = "canceled"
		diag.Duration = time.Since(started)
		return base, diag, err
	}
	defer s.release()
	query = s.outgoing(query)
	diag.QuestionVersion = s.cfg.QuestionVersion
	diag.ThresholdProfile = s.cfg.ThresholdProfile
	questions := map[string]judgment.Question{
		"temporal_perspective": judgment.Choice(
			fmt.Sprintf("For the query %q, which temporal perspective is requested? The deterministic profile is %q.", query, recencyName(base.Temporal.Prefer)),
			map[string]string{
				"current_state":    "the latest currently valid state",
				"earliest_state":   "the first or earliest state",
				"historical_state": "a specific past state named by the query",
				"evolution":        "how the state changed over time",
				"unclear":          "the temporal perspective is unclear",
			},
		),
		"aggregation": judgment.Noul(
			fmt.Sprintf("Does answering query %q require combining multiple distinct conversation occurrences rather than one best turn?", query),
		),
		"answer_shape": judgment.Choice(
			fmt.Sprintf("What answer shape does query %q request? Choose the best shape only when the text supports it; otherwise choose open.", query),
			map[string]string{
				"person":    "a person",
				"date_time": "a date or time",
				"place":     "a place",
				"number":    "a number",
				"list":      "a list of items",
				"boolean":   "yes or no",
				"entity":    "an entity or named thing",
				"open":      "an open-ended answer or unclear shape",
			},
		),
	}
	state := map[string]any{
		"query": query,
		"deterministic_profile": map[string]any{
			"answer_type":       answerTypeName(base.AnswerType),
			"subjects":          s.outgoingList(base.Subjects),
			"keywords":          s.outgoingList(base.Keywords),
			"aggregation":       base.Aggregation,
			"temporal_mentions": s.outgoingList(base.Temporal.Mentions),
		},
	}
	diag.QuestionCount = len(questions)
	response, err := s.evaluator.Evaluate(ctx, state, questions)
	s.recordResult(ctx, err)
	if err != nil {
		diag.FallbackReason = "evaluation_error"
		diag.Duration = time.Since(started)
		return base, diag, err
	}
	diag.Model, diag.RequestID = response.Model, response.RequestID
	diag.InputTokens, diag.OutputTokens = response.Usage.InputTokens, response.Usage.OutputTokens
	profile := base
	judged := 0
	if answer, ok := response.Answers["aggregation"]; ok && answer.Type == judgment.QuestionNoul {
		profile.Aggregation = answer.Noul >= 0.70
		judged++
	}
	if answer, ok := response.Answers["temporal_perspective"]; ok && answer.Type == judgment.QuestionChoice && (!answer.HasConfidence || answer.Confidence >= s.cfg.MinConfidence) {
		switch answer.Choice {
		case "current_state":
			profile.Temporal.Prefer = RecencyLatest
		case "earliest_state":
			profile.Temporal.Prefer = RecencyEarliest
		case "evolution":
			profile.Aggregation = true
		}
		judged++
	}
	if answer, ok := response.Answers["answer_shape"]; ok && answer.Type == judgment.QuestionChoice && (!answer.HasConfidence || answer.Confidence >= s.cfg.MinConfidence) && base.AnswerType == AnswerOpen {
		profile.AnswerType = semanticAnswerType(answer.Choice)
		judged++
	}
	if judged == 0 {
		diag.FallbackReason = "no_valid_judgments"
	} else {
		diag.Applied = true
	}
	diag.Duration = time.Since(started)
	return profile, diag, nil
}

// VerifyAnswer checks whether a completed answer is supported by the supplied
// source passages. It returns an explicit unsupported status on uncertainty;
// it never changes the answer text.
func (s *JevSelector) VerifyAnswer(ctx context.Context, query, answer string, evidence []string) (AnswerVerification, error) {
	if s == nil || s.evaluator == nil {
		return AnswerVerification{FallbackReason: "evaluator_unavailable"}, nil
	}
	if ctx == nil {
		return AnswerVerification{}, fmt.Errorf("zeromem: answer verification requires context")
	}
	if len(evidence) == 0 {
		return AnswerVerification{FallbackReason: "no_evidence"}, nil
	}
	query = s.outgoing(query)
	answer = s.outgoing(answer)
	boundedEvidence := make([]string, 0, len(evidence))
	for _, passage := range evidence {
		boundedEvidence = append(boundedEvidence, s.outgoing(passage))
	}
	if err := s.acquire(ctx); err != nil {
		return AnswerVerification{FallbackReason: "canceled"}, err
	}
	response, err := s.evaluator.Evaluate(ctx, map[string]any{
		"query":    query,
		"answer":   answer,
		"evidence": boundedEvidence,
	}, map[string]judgment.Question{
		"support": judgment.Choice(
			"Does the proposed answer follow from the supplied evidence for the query? Classify only the support relationship.",
			map[string]string{
				"supported":    "the evidence supports the answer without a material contradiction",
				"contradicted": "the evidence materially contradicts the answer",
				"partial":      "the evidence supports only part of the answer",
				"insufficient": "the evidence does not establish the answer",
			},
		),
	})
	s.release()
	s.recordResult(ctx, err)
	if err != nil {
		return AnswerVerification{FallbackReason: "evaluation_error"}, err
	}
	supportAnswer, ok := response.Answers["support"]
	if !ok || supportAnswer.Type != judgment.QuestionChoice {
		return AnswerVerification{Model: response.Model, RequestID: response.RequestID, FallbackReason: "invalid_answer"}, nil
	}
	return AnswerVerification{
		Status:        supportAnswer.Choice,
		Confidence:    supportAnswer.Confidence,
		HasConfidence: supportAnswer.HasConfidence,
		Model:         response.Model,
		RequestID:     response.RequestID,
	}, nil
}

func semanticAnswerType(choice string) AnswerType {
	switch choice {
	case "person":
		return AnswerPerson
	case "date_time":
		return AnswerTime
	case "place":
		return AnswerPlace
	case "number":
		return AnswerNumber
	case "list":
		return AnswerList
	case "boolean":
		return AnswerBoolean
	case "entity":
		return AnswerEntity
	default:
		return AnswerOpen
	}
}

func answerTypeName(answerType AnswerType) string {
	switch answerType {
	case AnswerPerson:
		return "person"
	case AnswerTime:
		return "date_time"
	case AnswerPlace:
		return "place"
	case AnswerNumber:
		return "number"
	case AnswerList:
		return "list"
	case AnswerBoolean:
		return "boolean"
	case AnswerEntity:
		return "entity"
	default:
		return "open"
	}
}

func recencyName(preference RecencyPref) string {
	switch preference {
	case RecencyEarliest:
		return "earliest"
	case RecencyLatest:
		return "latest"
	default:
		return "unspecified"
	}
}

func normalizeSemanticConfig(cfg SemanticConfig) SemanticConfig {
	if cfg.Mode == "" {
		cfg.Mode = "active"
	}
	if cfg.CandidateLimit <= 0 {
		cfg.CandidateLimit = 32
	}
	if cfg.MaxPairs <= 0 {
		cfg.MaxPairs = 8
	}
	if cfg.MaxQuestions <= 0 {
		cfg.MaxQuestions = 64
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 4
	}
	if cfg.MaxTextBytes <= 0 {
		cfg.MaxTextBytes = 2000
	}
	if cfg.MinConfidence <= 0 {
		cfg.MinConfidence = 0.55
	}
	if cfg.CorrectionConfidence <= 0 {
		cfg.CorrectionConfidence = 0.80
	}
	if strings.TrimSpace(cfg.QuestionVersion) == "" {
		cfg.QuestionVersion = "zeromem-v2"
	}
	if strings.TrimSpace(cfg.ThresholdProfile) == "" {
		cfg.ThresholdProfile = "phase1-default"
	}
	return cfg
}

func (s *JevSelector) acquire(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("zeromem: semantic selection requires context")
	}
	if s.sem == nil {
		s.stateMu.Lock()
		defer s.stateMu.Unlock()
		if time.Now().Before(s.openUntil) {
			return fmt.Errorf("zeromem: semantic circuit open")
		}
		return nil
	}
	s.stateMu.Lock()
	open := time.Now().Before(s.openUntil)
	s.stateMu.Unlock()
	if open {
		return fmt.Errorf("zeromem: semantic circuit open")
	}
	select {
	case s.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *JevSelector) recordResult(ctx context.Context, err error) {
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		s.stateMu.Lock()
		defer s.stateMu.Unlock()
		if s.failures < 3 {
			s.failures++
		}
		if s.failures >= 3 {
			s.openUntil = time.Now().Add(5 * time.Second)
		}
		return
	}
	s.stateMu.Lock()
	s.failures = 0
	s.openUntil = time.Time{}
	s.stateMu.Unlock()
}

func (s *JevSelector) release() {
	if s.sem == nil {
		return
	}
	select {
	case <-s.sem:
	default:
	}
}

// Select evaluates candidate usefulness and a bounded set of pairwise
// relationships in one fan-out request.
func (s *JevSelector) Select(ctx context.Context, query string, profile QueryProfile, candidates []SemanticCandidate, topK int) (SemanticSelection, error) {
	started := time.Now()
	out := SemanticSelection{Suppressed: map[uint32]bool{}, CandidateCount: len(candidates)}
	if s == nil || s.evaluator == nil {
		out.FallbackReason = "evaluator_unavailable"
		out.Duration = time.Since(started)
		return out, nil
	}
	if ctx == nil {
		return out, fmt.Errorf("zeromem: semantic selection requires context")
	}
	if len(candidates) == 0 {
		out.FallbackReason = "no_candidates"
		out.Duration = time.Since(started)
		return out, nil
	}
	bounded := append([]SemanticCandidate(nil), candidates...)
	sort.SliceStable(bounded, func(i, j int) bool {
		if bounded[i].DeterministicScore != bounded[j].DeterministicScore {
			return bounded[i].DeterministicScore > bounded[j].DeterministicScore
		}
		return bounded[i].ID < bounded[j].ID
	})
	if len(bounded) > s.cfg.CandidateLimit {
		bounded = bounded[:s.cfg.CandidateLimit]
	}

	// State carries each candidate's text once. Questions refer to candidates
	// by their position in `candidates` rather than repeating the text, which
	// keeps input tokens proportional to the candidate set.
	query = s.outgoing(query)
	profile.Subjects = s.outgoingList(profile.Subjects)
	stateCandidates := make([]map[string]any, 0, len(bounded))
	position := make(map[uint32]int, len(bounded))
	for i, candidate := range bounded {
		position[candidate.ID] = i
		stateCandidates = append(stateCandidates, map[string]any{
			"id":                  fmt.Sprintf("c%d", candidate.ID),
			"session_id":          candidate.SessionID,
			"speaker":             candidate.Speaker,
			"text":                s.outgoing(candidate.Text),
			"timestamp":           candidate.TS,
			"role":                string(candidate.Role),
			"anchor":              fmt.Sprintf("c%d", candidate.Anchor),
			"deterministic_score": candidate.DeterministicScore,
		})
	}
	ref := func(id uint32) string {
		return fmt.Sprintf("`candidates[%d]` (id c%d)", position[id], id)
	}

	var mains []SemanticCandidate
	for _, candidate := range bounded {
		if candidate.Role == RoleMain {
			mains = append(mains, candidate)
		}
	}
	pairs := semanticPairs(mains, s.cfg.MaxPairs)

	// Relation and sufficiency questions judge the bundle as a whole, so their
	// budget is reserved before per-candidate questions consume it. The
	// reservation never exceeds half the budget so relevance still covers the
	// strongest candidates.
	reserve := min(len(pairs)+1, s.cfg.MaxQuestions/2)
	questions := make(map[string]judgment.Question, s.cfg.MaxQuestions)
	for _, candidate := range bounded {
		if len(questions) >= s.cfg.MaxQuestions-reserve {
			break
		}
		questions[fmt.Sprintf("relevance_c%d", candidate.ID)] = judgment.Score(
			fmt.Sprintf("How useful is candidate %s for answering `query`? Consider exact subject, scope, time, attribution, and whether it directly answers or materially supports the request.", ref(candidate.ID)),
			relevanceLevels,
		)
	}
	if len(questions) < s.cfg.MaxQuestions {
		questions["sufficiency"] = judgment.Choice(
			"Is the candidate bundle in `candidates` sufficient to answer `query` under its requested scope and time?",
			map[string]string{
				"sufficient":             "the bundle contains enough attributable evidence",
				"missing_context":        "a needed conversational context or reference is missing",
				"incomplete_aggregation": "the bundle is not enough to support a multi-occurrence answer",
				"unresolved_conflict":    "competing claims remain unresolved",
				"no_answer":              "the bundle does not contain an answer",
			},
		)
	}
	for _, pair := range pairs {
		if len(questions) >= s.cfg.MaxQuestions {
			break
		}
		questions[relationQuestionName(pair)] = judgment.Choice(
			fmt.Sprintf("Compare candidate %s to candidate %s, using their text and timestamps. What is the relationship between these two conversation turns for `query`?", ref(pair[0].ID), ref(pair[1].ID)),
			map[string]string{
				"same_claim":          "They state the same claim or value.",
				"explicit_correction": "The later turn explicitly corrects the earlier turn's same claim.",
				"contradiction":       "They conflict, but neither explicitly corrects the other.",
				"complementary":       "They provide different pieces needed together.",
				"different_scope":     "They concern different attributes, subjects, or scopes.",
				"unrelated":           "They are unrelated to one another.",
				"unclear":             "The relationship cannot be determined from the supplied text.",
			},
		)
	}
	// Remaining budget goes to per-candidate context for candidates that have
	// a relevance question: dependency first because it affects ranking, then
	// entity and attribution, which are diagnostics.
	for _, candidate := range bounded {
		if len(questions) >= s.cfg.MaxQuestions {
			break
		}
		if _, ok := questions[fmt.Sprintf("relevance_c%d", candidate.ID)]; !ok {
			break
		}
		if candidate.Role == RoleMain || candidate.Anchor == candidate.ID {
			continue
		}
		if _, ok := position[candidate.Anchor]; ok {
			questions[fmt.Sprintf("dependency_c%d", candidate.ID)] = judgment.Noul(
				fmt.Sprintf("Does candidate %s provide context that is needed to interpret or qualify its anchor candidate %s for `query`?", ref(candidate.ID), ref(candidate.Anchor)),
			)
		}
	}
	entityOptions := make(map[string]string, len(profile.Subjects)+2)
	for i, subject := range profile.Subjects {
		entityOptions[fmt.Sprintf("subject_%d", i)] = subject
	}
	entityOptions["no_match"] = "none of the supplied query entities"
	entityOptions["unclear"] = "entity identity is unclear"
	attributionOptions := map[string]string{
		"user_assertion":      "the user states or asserts it",
		"assistant_assertion": "the assistant states it",
		"proposal":            "it is a proposal or plan rather than an established fact",
		"quotation":           "it quotes another source or person",
		"tool_result":         "it reports an observed tool or external result",
		"unclear":             "the source category is unclear",
	}
	for _, candidate := range bounded {
		if _, ok := questions[fmt.Sprintf("relevance_c%d", candidate.ID)]; !ok {
			break
		}
		if len(profile.Subjects) > 0 && len(questions) < s.cfg.MaxQuestions {
			questions[fmt.Sprintf("entity_c%d", candidate.ID)] = judgment.Choice(
				fmt.Sprintf("Which entity in `subjects`, if any, does candidate %s refer to?", ref(candidate.ID)),
				entityOptions,
			)
		}
		if len(questions) < s.cfg.MaxQuestions {
			questions[fmt.Sprintf("attribution_c%d", candidate.ID)] = judgment.Choice(
				fmt.Sprintf("What source category does candidate %s represent? This is a source category, not a truth judgment.", ref(candidate.ID)),
				attributionOptions,
			)
		}
	}
	if len(questions) == 0 {
		out.FallbackReason = "question_budget"
		out.Duration = time.Since(started)
		return out, nil
	}
	state := map[string]any{
		"query":       query,
		"answer_type": answerTypeName(profile.AnswerType),
		"subjects":    append([]string(nil), profile.Subjects...),
		"candidates":  stateCandidates,
	}
	out.QuestionCount = len(questions)
	if err := s.acquire(ctx); err != nil {
		out.FallbackReason = "canceled"
		out.Duration = time.Since(started)
		return out, err
	}
	response, err := s.evaluator.Evaluate(ctx, state, questions)
	s.release()
	s.recordResult(ctx, err)
	if err != nil {
		out.FallbackReason = "evaluation_error"
		out.Duration = time.Since(started)
		return out, err
	}
	out.Model = response.Model
	out.RequestID = response.RequestID
	out.InputTokens = response.Usage.InputTokens
	out.OutputTokens = response.Usage.OutputTokens
	out.QuestionVersion = s.cfg.QuestionVersion
	out.ThresholdProfile = s.cfg.ThresholdProfile
	if answer, ok := response.Answers["sufficiency"]; ok && answer.Type == judgment.QuestionChoice {
		out.Sufficiency = answer.Choice
	}

	byID := make(map[uint32]Selected, len(bounded))
	out.EntityMatches = make(map[uint32]string)
	out.Attribution = make(map[uint32]string)
	maxLevel := float64(len(relevanceLevels) - 1)
	judged := 0
	for _, candidate := range bounded {
		if entity, ok := response.Answers["entity_c"+fmt.Sprint(candidate.ID)]; ok && entity.Type == judgment.QuestionChoice && (!entity.HasConfidence || entity.Confidence >= s.cfg.MinConfidence) {
			out.EntityMatches[candidate.ID] = entity.Choice
		}
		if attribution, ok := response.Answers["attribution_c"+fmt.Sprint(candidate.ID)]; ok && attribution.Type == judgment.QuestionChoice && (!attribution.HasConfidence || attribution.Confidence >= s.cfg.MinConfidence) {
			out.Attribution[candidate.ID] = attribution.Choice
		}
		// Every candidate is scored on the same blended scale. One without a
		// relevance judgment contributes no semantic evidence, so it ranks
		// below any judged candidate with an equal or higher deterministic score.
		selected := Selected{
			Turn:   candidate.ID,
			Score:  0.35 * candidate.DeterministicScore,
			Role:   candidate.Role,
			Anchor: candidate.Anchor,
		}
		// Score answers are probability-weighted positions, so low confidence
		// already pulls the value toward the middle levels; they are used as-is.
		if answer, ok := response.Answers["relevance_c"+fmt.Sprint(candidate.ID)]; ok && answer.Type == judgment.QuestionScore {
			semantic := float32(answer.Score / maxLevel)
			if semantic < 0 {
				semantic = 0
			} else if semantic > 1 {
				semantic = 1
			}
			judged++
			selected.Score += 0.65 * semantic
			if answer, ok := response.Answers["dependency_c"+fmt.Sprint(candidate.ID)]; ok && answer.Type == judgment.QuestionNoul && answer.Noul >= 0.70 {
				selected.Score += 0.15 * (1 - selected.Score)
			}
		}
		byID[candidate.ID] = selected
	}
	if judged == 0 {
		out.FallbackReason = "no_valid_judgments"
		out.Duration = time.Since(started)
		return out, nil
	}

	for _, pair := range pairs {
		answer, ok := response.Answers[relationQuestionName(pair)]
		if ok && answer.Type == judgment.QuestionChoice && answer.HasConfidence && answer.Confidence >= s.cfg.CorrectionConfidence && answer.Choice == "explicit_correction" {
			older, newer := pair[0], pair[1]
			if newer.TS < older.TS {
				older, newer = newer, older
			}
			if newer.TS > older.TS && likelySameClaim(older.Text, newer.Text) {
				out.Suppressed[older.ID] = true
			}
		}
	}

	selected := make([]Selected, 0, len(byID))
	for _, candidate := range bounded {
		if !out.Suppressed[candidate.ID] {
			selected = append(selected, byID[candidate.ID])
		}
	}
	sort.SliceStable(selected, func(i, j int) bool {
		if selected[i].Score != selected[j].Score {
			return selected[i].Score > selected[j].Score
		}
		return selected[i].Turn < selected[j].Turn
	})
	if topK > 0 && len(selected) > topK*3 {
		selected = selected[:topK*3]
	}
	out.Selected = selected
	out.Applied = true
	out.Duration = time.Since(started)
	return out, nil
}

// relevanceLevels are the ordered Score levels for candidate usefulness.
var relevanceLevels = []string{
	"unrelated or misleading",
	"same topic but does not help answer",
	"useful supporting context",
	"directly answers with matching scope",
}

// semanticPairs returns up to limit main-candidate pairs in rank order.
func semanticPairs(mains []SemanticCandidate, limit int) [][2]SemanticCandidate {
	var pairs [][2]SemanticCandidate
	for i := 0; i < len(mains) && len(pairs) < limit; i++ {
		for j := i + 1; j < len(mains) && len(pairs) < limit; j++ {
			pairs = append(pairs, [2]SemanticCandidate{mains[i], mains[j]})
		}
	}
	return pairs
}

func relationQuestionName(pair [2]SemanticCandidate) string {
	return fmt.Sprintf("relation_c%d_c%d", pair[0].ID, pair[1].ID)
}

func semanticCandidates(selected []Selected, turns []Turn) []SemanticCandidate {
	out := make([]SemanticCandidate, 0, len(selected))
	for _, item := range selected {
		if int(item.Turn) >= len(turns) {
			continue
		}
		turn := turns[item.Turn]
		out = append(out, SemanticCandidate{
			ID:                 item.Turn,
			SessionID:          turn.SessionID,
			Speaker:            turn.Speaker,
			Text:               turn.Text,
			TS:                 turn.TS,
			Role:               item.Role,
			Anchor:             item.Anchor,
			DeterministicScore: item.Score,
		})
	}
	return out
}

func likelySameClaim(older, newer string) bool {
	olderTokens := semanticTokens(older)
	newerTokens := semanticTokens(newer)
	for token := range olderTokens {
		if newerTokens[token] {
			return true
		}
	}
	return false
}

func semanticTokens(text string) map[string]bool {
	stop := map[string]bool{
		"a": true, "an": true, "and": true, "are": true, "be": true,
		"but": true, "for": true, "from": true, "i": true, "in": true,
		"is": true, "it": true, "my": true, "of": true, "on": true,
		"or": true, "the": true, "to": true, "was": true, "we": true,
		"with": true, "you": true,
	}
	out := map[string]bool{}
	for _, token := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return r < 'a' || r > 'z'
	}) {
		if len(token) >= 3 && !stop[token] {
			out[token] = true
		}
	}
	return out
}

func clipSemanticText(text string, maxBytes int) string {
	if maxBytes > 0 && len(text) > maxBytes {
		return text[:maxBytes]
	}
	return text
}

func modeEnabled(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "active", "shadow":
		return true
	default:
		return false
	}
}
