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
	evaluator JudgmentEvaluator
	cfg       SemanticConfig
	sem       chan struct{}
	stateMu   sync.Mutex
	failures  int
	openUntil time.Time
}

// NewJevSelector constructs a selector. A nil evaluator is treated as an
// unavailable optional feature and will return a deterministic fallback.
func NewJevSelector(evaluator JudgmentEvaluator, cfg SemanticConfig) *JevSelector {
	cfg = normalizeSemanticConfig(cfg)
	return &JevSelector{evaluator: evaluator, cfg: cfg, sem: make(chan struct{}, cfg.MaxConcurrent)}
}

// Profile asks three independent questions about the query in one request.
// Exact dates, identifiers, and access boundaries remain code-owned.
func (s *JevSelector) Profile(ctx context.Context, query string, base QueryProfile) (QueryProfile, SemanticSelection, error) {
	started := time.Now()
	diag := SemanticSelection{QuestionVersion: "zeromem-v1", ThresholdProfile: "phase1-default"}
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
			"subjects":          append([]string(nil), base.Subjects...),
			"keywords":          append([]string(nil), base.Keywords...),
			"aggregation":       base.Aggregation,
			"temporal_mentions": append([]string(nil), base.Temporal.Mentions...),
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
	boundedEvidence := make([]string, 0, len(evidence))
	for _, passage := range evidence {
		boundedEvidence = append(boundedEvidence, clipSemanticText(passage, s.cfg.MaxTextBytes))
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
		cfg.QuestionVersion = "zeromem-v1"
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

	stateCandidates := make([]map[string]any, 0, len(bounded))
	questions := make(map[string]judgment.Question, len(bounded)+s.cfg.MaxPairs)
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
	byCandidateID := make(map[uint32]SemanticCandidate, len(bounded))
	for _, candidate := range bounded {
		byCandidateID[candidate.ID] = candidate
	}
	for _, candidate := range bounded {
		id := fmt.Sprintf("c%d", candidate.ID)
		candidateText := candidate.Text
		if len(candidateText) > s.cfg.MaxTextBytes {
			candidateText = candidateText[:s.cfg.MaxTextBytes]
		}
		stateCandidates = append(stateCandidates, map[string]any{
			"id":                  id,
			"session_id":          candidate.SessionID,
			"speaker":             candidate.Speaker,
			"text":                candidateText,
			"timestamp":           candidate.TS,
			"role":                string(candidate.Role),
			"anchor":              candidate.Anchor,
			"deterministic_score": candidate.DeterministicScore,
		})
		if len(questions) >= s.cfg.MaxQuestions {
			break
		}
		questions["relevance_"+id] = judgment.Score(
			fmt.Sprintf("Evaluate candidate %s, whose supplied text is %q, for the query. How useful is this conversation turn for answering the query, considering exact subject, scope, time, attribution, and whether it directly answers or materially supports the request?", id, candidateText),
			[]string{
				"unrelated or misleading",
				"same topic but does not help answer",
				"useful supporting context",
				"directly answers with matching scope",
			},
		)
		if len(profile.Subjects) > 0 && len(questions) < s.cfg.MaxQuestions {
			questions["entity_"+id] = judgment.Choice(
				fmt.Sprintf("Which supplied query entity, if any, is referred to by candidate %s with text %q?", id, candidateText),
				entityOptions,
			)
		}
		if len(questions) < s.cfg.MaxQuestions {
			questions["attribution_"+id] = judgment.Choice(
				fmt.Sprintf("What source category does candidate %s with text %q represent? This is a source category, not a truth judgment.", id, candidateText),
				attributionOptions,
			)
		}
		if candidate.Role != RoleMain && candidate.Anchor != candidate.ID && len(questions) < s.cfg.MaxQuestions {
			if anchor, ok := byCandidateID[candidate.Anchor]; ok {
				questions["dependency_"+id] = judgment.Noul(
					fmt.Sprintf("Does candidate %s with text %q provide context that is needed to interpret or qualify its anchor candidate c%d with text %q for the query?", id, candidateText, anchor.ID, clipSemanticText(anchor.Text, s.cfg.MaxTextBytes)),
				)
			}
		}
	}

	var mains []SemanticCandidate
	for _, candidate := range bounded {
		if candidate.Role == RoleMain {
			mains = append(mains, candidate)
		}
	}
	pairs := 0
	for i := 0; i < len(mains) && pairs < s.cfg.MaxPairs; i++ {
		for j := i + 1; j < len(mains) && pairs < s.cfg.MaxPairs; j++ {
			if len(questions) >= s.cfg.MaxQuestions {
				break
			}
			left, right := mains[i], mains[j]
			name := fmt.Sprintf("relation_c%d_c%d", left.ID, right.ID)
			questions[name] = judgment.Choice(
				fmt.Sprintf("Compare candidate %s with text %q to candidate %s with text %q. What is the relationship between these two supplied conversation turns for the user's query?", "c"+fmt.Sprint(left.ID), clipSemanticText(left.Text, s.cfg.MaxTextBytes), "c"+fmt.Sprint(right.ID), clipSemanticText(right.Text, s.cfg.MaxTextBytes)),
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
			pairs++
		}
	}
	if len(questions) < s.cfg.MaxQuestions {
		questions["sufficiency"] = judgment.Choice(
			"Is the supplied candidate bundle sufficient to answer the query under its requested scope and time?",
			map[string]string{
				"sufficient":             "the bundle contains enough attributable evidence",
				"missing_context":        "a needed conversational context or reference is missing",
				"incomplete_aggregation": "the bundle is not enough to support a multi-occurrence answer",
				"unresolved_conflict":    "competing claims remain unresolved",
				"no_answer":              "the bundle does not contain an answer",
			},
		)
	}
	if len(questions) == 0 {
		out.FallbackReason = "question_budget"
		out.Duration = time.Since(started)
		return out, nil
	}
	state := map[string]any{
		"query": query,
		"profile": map[string]any{
			"answer_type": answerTypeName(profile.AnswerType),
			"subjects":    append([]string(nil), profile.Subjects...),
			"candidates":  stateCandidates,
		},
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
	judged := 0
	for _, candidate := range bounded {
		byID[candidate.ID] = Selected{Turn: candidate.ID, Score: candidate.DeterministicScore, Role: candidate.Role, Anchor: candidate.Anchor}
		if entity, ok := response.Answers["entity_c"+fmt.Sprint(candidate.ID)]; ok && entity.Type == judgment.QuestionChoice && (!entity.HasConfidence || entity.Confidence >= s.cfg.MinConfidence) {
			out.EntityMatches[candidate.ID] = entity.Choice
		}
		if attribution, ok := response.Answers["attribution_c"+fmt.Sprint(candidate.ID)]; ok && attribution.Type == judgment.QuestionChoice && (!attribution.HasConfidence || attribution.Confidence >= s.cfg.MinConfidence) {
			out.Attribution[candidate.ID] = attribution.Choice
		}
		answer, ok := response.Answers["relevance_c"+fmt.Sprint(candidate.ID)]
		if !ok || answer.Type != judgment.QuestionScore {
			continue
		}
		semantic := float32(answer.Score / 3)
		if semantic < 0 {
			semantic = 0
		} else if semantic > 1 {
			semantic = 1
		}
		if answer.HasConfidence && answer.Confidence < s.cfg.MinConfidence {
			continue
		}
		judged++
		byID[candidate.ID] = Selected{
			Turn:   candidate.ID,
			Score:  0.35*candidate.DeterministicScore + 0.65*semantic,
			Role:   candidate.Role,
			Anchor: candidate.Anchor,
		}
		if answer, ok := response.Answers["dependency_c"+fmt.Sprint(candidate.ID)]; ok && answer.Type == judgment.QuestionNoul && answer.Noul >= 0.70 {
			selected := byID[candidate.ID]
			selected.Score += 0.15 * (1 - selected.Score)
			byID[candidate.ID] = selected
		}
	}
	if judged == 0 {
		out.FallbackReason = "no_valid_judgments"
		out.Duration = time.Since(started)
		return out, nil
	}

	pairs = 0
	for i := 0; i < len(mains) && pairs < s.cfg.MaxPairs; i++ {
		for j := i + 1; j < len(mains) && pairs < s.cfg.MaxPairs; j++ {
			left, right := mains[i], mains[j]
			answer, ok := response.Answers[fmt.Sprintf("relation_c%d_c%d", left.ID, right.ID)]
			if ok && answer.Type == judgment.QuestionChoice && answer.HasConfidence && answer.Confidence >= s.cfg.CorrectionConfidence && answer.Choice == "explicit_correction" {
				older := left
				newer := right
				if right.TS < left.TS {
					older, newer = right, left
				}
				if newer.TS > older.TS && likelySameClaim(older.Text, newer.Text) {
					out.Suppressed[older.ID] = true
				}
			}
			pairs++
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
