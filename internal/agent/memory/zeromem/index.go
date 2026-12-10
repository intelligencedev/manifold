package zeromem

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Evidence is one provenance-bearing member of the final evidence set R(q).
type Evidence struct {
	ProjectVersion, SelectionReason string `json:"-"`
	TurnID                          string
	SessionID                       string
	SessionTurn                     int64
	Speaker                         string
	Text                            string
	TS                              int64
	Score                           float32
	Role                            EvidenceRole
}

// QueryResult is the outcome of one zero-token retrieval.
type QueryResult struct {
	Route             Route
	Profile           QueryProfile
	Evidence          []Evidence
	Semantic          SemanticSelection
	SemanticProfile   SemanticSelection
	SnapshotRevision  uint64
	SnapshotFresh     bool
	IndexedTurns      int
	CandidateTurnIDs  []string
	IndexSyncStatus   string
	IndexSkippedTurns int
	// ExcludedTurns counts turns dropped by QueryOptions.Exclude.
	ExcludedTurns int
}

// QueryOptions tunes one retrieval.
type QueryOptions struct {
	Validate func(context.Context, []Turn) (map[string]bool, error)
	// Deterministic disables semantic profiling and selection for this query.
	Deterministic bool
	// TopK overrides the configured evidence budget when positive.
	TopK int
	// Exclude reports turns the caller already has, such as turns quoted
	// verbatim in the live prompt. Excluded turns never enter the evidence
	// set, so the budget goes to evidence the caller does not already hold.
	// It is called under the index read lock and must not call back into
	// the index.
	Exclude func(*Turn) bool
}

// Stats summarizes index state.
type Stats struct {
	Turns    int
	Sessions int
	Entities int
	Windows  int
	Episodes int
	Embedder string
}

// Index is the in-memory Zero-Mem substrate over one tenant's interaction
// traces. Raw turns are the source of record; the entity-context graph,
// temporal hierarchy, and lexical/dense indexes are derived views that are
// rebuilt deterministically from them. Deterministic retrieval remains the
// baseline; an optional Jev selector can judge a bounded snapshot afterward.
type Index struct {
	mu       sync.RWMutex
	cfg      Config
	embedder Embedder
	ner      EntityExtractor

	turns        []Turn
	turnVecs     [][]float32
	entityVecs   [][]float32
	graph        *EntityGraph
	hier         *Hierarchy
	bm25         *BM25
	sessionOrder []string
	seenTurnIDs  map[string]bool
	sessionSeq   map[string]int64
	revision     uint64
	selector     SemanticSelector
	profiler     SemanticProfiler
	verifier     AnswerVerifier
}

// NewIndex builds an empty index. A nil embedder falls back to the hash
// embedder; a nil extractor falls back to the heuristic NER.
func NewIndex(cfg Config, embedder Embedder, ner EntityExtractor) *Index {
	if embedder == nil {
		embedder = NewHashEmbedder()
	}
	if ner == nil {
		ner = HeuristicNER{}
	}
	if cfg.TopK <= 0 {
		cfg = DefaultConfig()
	}
	return &Index{
		cfg:         cfg,
		embedder:    embedder,
		ner:         ner,
		graph:       NewEntityGraph(),
		hier:        &Hierarchy{},
		bm25:        NewBM25(),
		seenTurnIDs: map[string]bool{},
		sessionSeq:  map[string]int64{},
	}
}

// IngestTurn indexes one interaction turn. Turns must arrive in chronological
// order per session; duplicate turn ids are skipped.
func (ix *Index) IngestTurn(ctx context.Context, id, sessionID, speaker, text string, ts int64) error {
	return ix.IngestProjectTurn(ctx, id, sessionID, "", speaker, text, ts)
}
func (ix *Index) IngestProjectTurn(ctx context.Context, id, sessionID, projectID, speaker, text string, ts int64) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("zeromem: empty turn text")
	}
	ix.mu.RLock()
	if id != "" && ix.seenTurnIDs[id] {
		ix.mu.RUnlock()
		return nil
	}
	ix.mu.RUnlock()

	vec, err := embedTurnText(ctx, ix.embedder, text)
	if err != nil {
		return fmt.Errorf("zeromem: embed turn: %w", err)
	}

	entities := ix.ner.Extract(text)
	entityVectors := make(map[string][]float32, len(entities))
	if len(entities) > 0 {
		unique := make([]Entity, 0, len(entities))
		for _, entity := range entities {
			if _, ok := entityVectors[entity.Canon]; ok {
				continue
			}
			entityVectors[entity.Canon] = nil
			unique = append(unique, entity)
		}
		displays := make([]string, len(unique))
		for i, entity := range unique {
			displays[i] = entity.Display
		}
		vectors, err := ix.embedder.Embed(ctx, displays)
		if err != nil {
			return fmt.Errorf("zeromem: embed entities: %w", err)
		}
		if len(vectors) != len(unique) {
			return fmt.Errorf("zeromem: embedding returned %d entity vectors for %d entities", len(vectors), len(unique))
		}
		for i, entity := range unique {
			if len(vectors[i]) == 0 || len(vectors[i]) != len(vec) {
				return fmt.Errorf("zeromem: entity embedding dimension %d does not match turn dimension %d", len(vectors[i]), len(vec))
			}
			entityVectors[entity.Canon] = vectors[i]
		}
	}

	ix.mu.Lock()
	defer ix.mu.Unlock()
	if id != "" && ix.seenTurnIDs[id] {
		return nil
	}
	idx := uint32(len(ix.turns))
	fresh := ix.graph.AddTurn(idx, entities)
	for _, eid := range fresh {
		entity := ix.graph.Entities[eid]
		ix.entityVecs = append(ix.entityVecs, entityVectors[entity.Canon])
	}
	ix.sessionSeq[sessionID]++
	turn := Turn{ProjectID: projectID,
		ID:          id,
		SessionID:   sessionID,
		SessionTurn: ix.sessionSeq[sessionID],
		Speaker:     speaker,
		Text:        text,
		TS:          ts,
	}
	ix.hier.PushTurn(idx, sessionID, ts, vec, &ix.cfg)
	ix.bm25.AddDoc(tokenize(text))
	if !containsString(ix.sessionOrder, sessionID) {
		ix.sessionOrder = append(ix.sessionOrder, sessionID)
	}
	ix.turnVecs = append(ix.turnVecs, vec)
	ix.turns = append(ix.turns, turn)
	ix.revision++
	if id != "" {
		ix.seenTurnIDs[id] = true
	}
	return nil
}

// Profile exposes deterministic query profiling for callers that calibrate
// reader answers.
func (ix *Index) Profile(query string) QueryProfile {
	return BuildProfile(query, ix.ner)
}

// SetSemanticSelector enables the optional Jev-assisted selection stage for
// future queries. The selector is shared across the index's immutable query
// snapshots and must not retain tenant-specific state.
func (ix *Index) SetSemanticSelector(selector SemanticSelector) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.selector = selector
}

// SetSemanticProfiler enables optional typed query profiling for future
// queries. It is independent from candidate selection so either stage can be
// rolled out or measured separately.
func (ix *Index) SetSemanticProfiler(profiler SemanticProfiler) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.profiler = profiler
}

// SetAnswerVerifier installs the optional post-reader support hook.
func (ix *Index) SetAnswerVerifier(verifier AnswerVerifier) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.verifier = verifier
}

// VerifyAnswer delegates a completed answer check to the configured semantic
// verifier. Callers should treat unavailable or low-confidence results as
// advisory and keep the original evidence available.
func (ix *Index) VerifyAnswer(ctx context.Context, query, answer string, evidence []string) (AnswerVerification, error) {
	ix.mu.RLock()
	verifier := ix.verifier
	ix.mu.RUnlock()
	if verifier == nil {
		return AnswerVerification{FallbackReason: "evaluator_unavailable"}, nil
	}
	return verifier.VerifyAnswer(ctx, query, answer, evidence)
}

// Query runs the full zero-token pipeline: profile, route, dual-view
// retrieval, fusion, evidence closure, and deterministic calibration.
func (ix *Index) Query(ctx context.Context, query string, topK int) (QueryResult, error) {
	return ix.QueryWith(ctx, query, QueryOptions{TopK: topK})
}

// QueryWith runs Query with per-call options.
func (ix *Index) QueryWith(ctx context.Context, query string, opts QueryOptions) (QueryResult, error) {
	topK := opts.TopK
	profile := ix.Profile(query)
	ix.mu.RLock()
	baseCfg := ix.cfg
	if opts.Deterministic {
		baseCfg.Semantic.Mode = "off"
	}
	profiler := ix.profiler
	hasTurns := len(ix.turns) > 0
	ix.mu.RUnlock()
	profileDiag := SemanticSelection{FallbackReason: "disabled", QuestionVersion: baseCfg.Semantic.QuestionVersion, ThresholdProfile: baseCfg.Semantic.ThresholdProfile}
	if hasTurns && profiler != nil && modeEnabled(baseCfg.Semantic.Mode) {
		profiled, diag, profileErr := profiler.Profile(ctx, query, profile)
		profileDiag = diag
		if profileErr == nil && diag.Applied && strings.EqualFold(strings.TrimSpace(baseCfg.Semantic.Mode), "active") {
			profile = profiled
		} else if profileErr != nil {
			profileDiag.FallbackReason = "evaluation_error"
		}
	} else if hasTurns && modeEnabled(baseCfg.Semantic.Mode) {
		profileDiag.FallbackReason = "evaluator_unavailable"
	}
	route := RouteQuery(&profile)

	// One batch: query vector plus per-subject vectors for eq 8 alignment.
	// Embedding is a network call on the configured embedder and needs no
	// index state, so it runs before the read lock: holding the lock across it
	// would stall ingestion and rebuilds, and every reader queued behind them.
	var vecs [][]float32
	if hasTurns {
		inputs := append([]string{query}, profile.Subjects...)
		embedded, err := ix.embedder.Embed(ctx, inputs)
		if err != nil {
			return QueryResult{Route: route, Profile: profile, SemanticProfile: profileDiag}, fmt.Errorf("zeromem: embed query: %w", err)
		}
		if len(embedded) != len(inputs) {
			return QueryResult{Route: route, Profile: profile, SemanticProfile: profileDiag}, fmt.Errorf("zeromem: embedding returned %d vectors for %d inputs", len(embedded), len(inputs))
		}
		vecs = embedded
	}

	ix.mu.RLock()

	// Turn IDs chosen below are positions in ix.turns. A concurrent Restore or
	// removal replaces that slice (IngestTurn only appends), so the query keeps
	// this view and resolves every position against it, even after the lock is
	// released for semantic selection.
	turns := ix.turns
	sessionOrder := ix.sessionOrder
	cfg := ix.cfg
	if opts.Deterministic {
		cfg.Semantic.Mode = "off"
	}
	snapshotRevision := ix.revision
	if topK > 0 {
		cfg.TopK = topK
	}
	result := QueryResult{Route: route, Profile: profile, SemanticProfile: profileDiag, SnapshotRevision: snapshotRevision, SnapshotFresh: true, IndexedTurns: len(turns)}
	if len(turns) == 0 || vecs == nil {
		result.Semantic = SemanticSelection{
			FallbackReason:   "empty_index",
			QuestionVersion:  cfg.Semantic.QuestionVersion,
			ThresholdProfile: cfg.Semantic.ThresholdProfile,
			SnapshotRevision: snapshotRevision,
			SnapshotFresh:    true,
		}
		ix.mu.RUnlock()
		return result, nil
	}

	queryVec := vecs[0]
	subjectVecs := make(map[string][]float32, len(profile.Subjects))
	for i, s := range profile.Subjects {
		subjectVecs[s] = vecs[i+1]
	}

	gw, hw := ViewWeights(route, cfg.Rho)
	graphScores := graphRetrieve(&graphViewInput{
		graph:       ix.graph,
		turns:       turns,
		turnVecs:    ix.turnVecs,
		entityVecs:  ix.entityVecs,
		queryVec:    queryVec,
		subjectVecs: subjectVecs,
		profile:     &profile,
	}, &cfg)
	hierScores := hierRetrieve(&hierViewInput{
		hier:         ix.hier,
		graph:        ix.graph,
		turns:        turns,
		turnVecs:     ix.turnVecs,
		queryVec:     queryVec,
		bm25:         ix.bm25,
		profile:      &profile,
		sessionOrder: sessionOrder,
	}, &cfg)
	excluded := map[uint32]bool{}
	if opts.Exclude != nil {
		dropExcluded(graphScores, turns, opts.Exclude, excluded)
		dropExcluded(hierScores, turns, opts.Exclude, excluded)
	}

	keep := cfg.CandidateK
	if keep < cfg.TopK {
		keep = cfg.TopK
	}
	main := fuse(graphScores, hierScores, gw, hw, keep)
	closureMain := main
	if len(closureMain) > cfg.TopK {
		closureMain = closureMain[:cfg.TopK]
	}
	closed := closeEvidence(closureMain, ix.graph, turns, &cfg)
	// Keep the wider fused pool available for semantic reranking while limiting
	// deterministic closure expansion to the original TopK mains. This preserves
	// supporting context in the baseline path and avoids turning every nearby
	// candidate into a main item.
	for _, candidate := range main[len(closureMain):] {
		closed = append(closed, Selected{Turn: candidate.Turn, Score: candidate.Score, Role: RoleMain, Anchor: candidate.Turn})
	}
	if opts.Exclude != nil {
		// Closure can pull in bridges and neighbors the caller already holds.
		closed = slices.DeleteFunc(closed, func(s Selected) bool {
			if opts.Exclude(&turns[s.Turn]) {
				excluded[s.Turn] = true
				return true
			}
			return false
		})
	}
	result.ExcludedTurns = len(excluded)
	selector := ix.selector
	ix.mu.RUnlock()
	if opts.Validate != nil && len(closed) > 0 {
		var sources []Turn
		for _, item := range closed {
			sources = append(sources, turns[item.Turn])
		}
		valid, err := opts.Validate(ctx, sources)
		if err != nil {
			return QueryResult{}, err
		}
		closed = slices.DeleteFunc(closed, func(item Selected) bool { return !valid[turns[item.Turn].ID] })
	}
	candidates := semanticCandidates(closed, turns)
	result.CandidateTurnIDs = make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		result.CandidateTurnIDs = append(result.CandidateTurnIDs, turns[candidate.ID].ID)
	}
	selected := SemanticSelection{FallbackReason: "disabled", CandidateCount: len(candidates), QuestionVersion: cfg.Semantic.QuestionVersion, ThresholdProfile: cfg.Semantic.ThresholdProfile}
	semanticSet := closed
	if modeEnabled(cfg.Semantic.Mode) && selector == nil {
		selected.FallbackReason = "evaluator_unavailable"
	}
	if selector != nil && modeEnabled(cfg.Semantic.Mode) {
		selection, selectErr := selector.Select(ctx, query, profile, candidates, cfg.TopK)
		selected = selection
		if selectErr == nil && selection.Applied && strings.EqualFold(strings.TrimSpace(cfg.Semantic.Mode), "active") {
			approved := map[uint32]bool{}
			for _, item := range closed {
				approved[item.Turn] = true
			}
			semanticSet = slices.DeleteFunc(inRangeSelections(selection.Selected, len(turns)), func(item Selected) bool { return !approved[item.Turn] })
		} else if selectErr != nil {
			selected.FallbackReason = "evaluation_error"
		}
	}

	ix.mu.RLock()
	result.SnapshotFresh = ix.revision == snapshotRevision
	result.IndexedTurns = len(ix.turns)
	ix.mu.RUnlock()
	result.SnapshotRevision = snapshotRevision
	selected.SnapshotRevision = snapshotRevision
	selected.SnapshotFresh = result.SnapshotFresh
	finalSet := calibrateEvidence(semanticSet, turns, &profile, sessionOrder, &cfg)

	result.Evidence = make([]Evidence, 0, len(finalSet))
	for _, s := range finalSet {
		t := &turns[s.Turn]
		result.Evidence = append(result.Evidence, Evidence{
			TurnID:      t.ID,
			SessionID:   t.SessionID,
			SessionTurn: t.SessionTurn,
			Speaker:     t.Speaker,
			Text:        t.Text,
			TS:          t.TS,
			Score:       s.Score,
			Role:        s.Role,
		})
	}
	result.Semantic = selected
	return result, nil
}

// dropExcluded removes excluded turns from one view's scores before fusion,
// recording each dropped turn in seen.
func dropExcluded(scores map[uint32]float32, turns []Turn, exclude func(*Turn) bool, seen map[uint32]bool) {
	for d := range scores {
		if exclude(&turns[d]) {
			delete(scores, d)
			seen[d] = true
		}
	}
}

// inRangeSelections drops selections that do not name a turn in the query's
// view. Selectors are pluggable, so their output is not trusted as an index.
func inRangeSelections(selected []Selected, turnCount int) []Selected {
	out := make([]Selected, 0, len(selected))
	for _, s := range selected {
		if int(s.Turn) < turnCount {
			out = append(out, s)
		}
	}
	return out
}

// CalibrateAnswer applies post-reader answer calibration (eq 16) against the
// supplied evidence texts.
func (ix *Index) CalibrateAnswer(query, answer string, evidenceTexts []string) CalibratedAnswer {
	profile := ix.Profile(query)
	return CalibrateAnswer(answer, &profile, evidenceTexts)
}

// Stats reports index size.
func (ix *Index) Stats() Stats {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return Stats{
		Turns:    len(ix.turns),
		Sessions: len(ix.sessionOrder),
		Entities: ix.graph.Len(),
		Windows:  len(ix.hier.Windows),
		Episodes: len(ix.hier.Episodes),
		Embedder: ix.embedder.ID(),
	}
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
