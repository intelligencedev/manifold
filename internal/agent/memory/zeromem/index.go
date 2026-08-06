package zeromem

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// Evidence is one provenance-bearing member of the final evidence set R(q).
type Evidence struct {
	TurnID      string
	SessionID   string
	SessionTurn int64
	Speaker     string
	Text        string
	TS          int64
	Score       float32
	Role        EvidenceRole
}

// QueryResult is the outcome of one zero-token retrieval.
type QueryResult struct {
	Route    Route
	Profile  QueryProfile
	Evidence []Evidence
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
// rebuilt deterministically from them. All operations are token-free; no LLM
// is invoked anywhere.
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
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("zeromem: empty turn text")
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if id != "" && ix.seenTurnIDs[id] {
		return nil
	}

	idx := uint32(len(ix.turns))
	vecs, err := ix.embedder.Embed(ctx, []string{text})
	if err != nil {
		return fmt.Errorf("zeromem: embed turn: %w", err)
	}
	vec := vecs[0]

	entities := ix.ner.Extract(text)
	fresh := ix.graph.AddTurn(idx, entities)
	if len(fresh) > 0 {
		displays := make([]string, len(fresh))
		for i, eid := range fresh {
			displays[i] = ix.graph.Entities[eid].Display
		}
		entityVecs, err := ix.embedder.Embed(ctx, displays)
		if err != nil {
			return fmt.Errorf("zeromem: embed entities: %w", err)
		}
		ix.entityVecs = append(ix.entityVecs, entityVecs...)
	}

	ix.sessionSeq[sessionID]++
	turn := Turn{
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

// Query runs the full zero-token pipeline: profile, route, dual-view
// retrieval, fusion, evidence closure, and deterministic calibration.
func (ix *Index) Query(ctx context.Context, query string, topK int) (QueryResult, error) {
	profile := ix.Profile(query)
	route := RouteQuery(&profile)

	ix.mu.RLock()
	defer ix.mu.RUnlock()

	cfg := ix.cfg
	if topK > 0 {
		cfg.TopK = topK
	}
	result := QueryResult{Route: route, Profile: profile}
	if len(ix.turns) == 0 {
		return result, nil
	}

	// One batch: query vector plus per-subject vectors for eq 8 alignment.
	inputs := append([]string{query}, profile.Subjects...)
	vecs, err := ix.embedder.Embed(ctx, inputs)
	if err != nil {
		return result, fmt.Errorf("zeromem: embed query: %w", err)
	}
	queryVec := vecs[0]
	subjectVecs := make(map[string][]float32, len(profile.Subjects))
	for i, s := range profile.Subjects {
		subjectVecs[s] = vecs[i+1]
	}

	gw, hw := ViewWeights(route, cfg.Rho)
	graphScores := graphRetrieve(&graphViewInput{
		graph:       ix.graph,
		turns:       ix.turns,
		turnVecs:    ix.turnVecs,
		entityVecs:  ix.entityVecs,
		queryVec:    queryVec,
		subjectVecs: subjectVecs,
		profile:     &profile,
	}, &cfg)
	hierScores := hierRetrieve(&hierViewInput{
		hier:         ix.hier,
		graph:        ix.graph,
		turns:        ix.turns,
		turnVecs:     ix.turnVecs,
		queryVec:     queryVec,
		bm25:         ix.bm25,
		profile:      &profile,
		sessionOrder: ix.sessionOrder,
	}, &cfg)

	main := fuse(graphScores, hierScores, gw, hw, cfg.TopK)
	closed := closeEvidence(main, ix.graph, ix.turns, &cfg)
	finalSet := calibrateEvidence(closed, ix.turns, &profile, ix.sessionOrder, &cfg)

	result.Evidence = make([]Evidence, 0, len(finalSet))
	for _, s := range finalSet {
		t := &ix.turns[s.Turn]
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
	return result, nil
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
