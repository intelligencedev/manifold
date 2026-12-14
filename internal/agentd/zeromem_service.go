package agentd

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/config"
	"manifold/internal/judgment"
	"manifold/internal/llm/budget"
	"manifold/internal/mass"
	persist "manifold/internal/persistence"
	"manifold/internal/transit"

	"github.com/rs/zerolog/log"
)

const (
	// zeroMemSyncTimeout bounds one background sync pass over a user's chat
	// history.
	zeroMemSyncTimeout = 2 * time.Minute
	// A cold request may briefly wait for the background index to become useful,
	// but it must leave most of the lane budget for query embedding and Jev.
	zeroMemInitialSyncWaitMax = time.Second
	zeroMemQueryReserve       = 5 * time.Second
)

type zeroMemSyncReport struct {
	processedTurns int
	skippedTurns   int
	firstSkipErr   error
}

type zeroMemHistory interface {
	GetSession(context.Context, *int64, string) (persist.ChatSession, error)
	ListSessionsByKind(ctx context.Context, owner *int64, kind string) ([]persist.ChatSession, error)
	ListMessages(ctx context.Context, owner *int64, id string, limit int) ([]persist.ChatMessage, error)
}

// zeroMemService serves the zero-token evidence lane. It maintains one
// zeromem.Index per user, fed from persisted Chat and embeddable Transit
// records (the sources of record). Sync runs in the background so the
// retrieval path stays within the runtime lane timeout; queries answer over
// whatever is indexed so far.
type zeroMemService struct {
	currentPolicy    func() *string
	retrievalPolicy  string
	shadowSlot       chan struct{}
	chat             zeroMemHistory
	transit          transit.Store
	embedder         zeromem.Embedder
	semanticCfg      zeromem.SemanticConfig
	semanticProvider string
	selector         zeromem.SemanticSelector
	relevance        zeromem.JudgmentEvaluator
	// authEnabled controls history scoping. With auth off, chat rows are
	// persisted with a NULL user id, so store queries must not filter by the
	// engine's synthetic user id (see chatUserIDPtr for the same convention).
	authEnabled bool

	mu          sync.Mutex
	lifetime    context.Context
	cancel      context.CancelFunc
	closed      bool
	workers     sync.WaitGroup
	indexes     map[int64]*zeromem.Index
	syncDone    map[int64]chan struct{}
	syncErr     map[int64]bool
	syncSkipped map[int64]int
	transitVers map[int64]map[string]string
	snapshots   *zeroMemSnapshotStore
}

type liveDecisionEvaluator struct {
	defaults    func() config.DecisionsConfig
	judgments   *judgment.Service
	cfg         config.ZeroMemConfig
	fallback    zeromem.JudgmentEvaluator
	fallbackErr error
}

func (e liveDecisionEvaluator) Evaluate(ctx context.Context, state any, questions map[string]judgment.Question) (judgment.Response, error) {
	d := e.defaults()
	if d.Endpoint == "" && e.fallbackErr != nil {
		return judgment.Response{}, e.fallbackErr
	}
	if d.Endpoint == "" && e.fallback != nil {
		return e.fallback.Evaluate(ctx, state, questions)
	}
	if d.Endpoint == "" {
		local := mass.DefaultDecisionConfig()
		d.Endpoint = local.Endpoint
		d.Model = local.Model
	}
	protocol := decisionProtocol(d.Endpoint)
	if _, err := decisionURL(d.Endpoint, protocol); err != nil {
		return judgment.Response{}, err
	}
	return e.judgments.Evaluate(ctx, judgment.Destination{Endpoint: d.Endpoint, Protocol: protocol, Model: d.Model, Timeout: time.Duration(e.cfg.TimeoutMs) * time.Millisecond, Retries: e.cfg.MaxRetries}, state, questions)
}

func (a *app) newZeroMemService(chat persist.ChatStore, embedCfg config.EmbeddingConfig, authEnabled bool, semanticCfg config.ZeroMemConfig) *zeroMemService {
	if chat == nil {
		return nil
	}
	selectorCfg := zeromem.SemanticConfig{
		Mode:                 semanticCfg.Mode,
		CandidateLimit:       semanticCfg.CandidateLimit,
		MaxPairs:             semanticCfg.MaxPairs,
		MaxQuestions:         semanticCfg.MaxQuestions,
		MaxConcurrent:        semanticCfg.MaxConcurrent,
		MaxTextBytes:         semanticCfg.MaxTextBytes,
		MinConfidence:        semanticCfg.MinConfidence,
		CorrectionConfidence: semanticCfg.CorrectionConfidence,
		QuestionVersion:      semanticCfg.QuestionVersion,
		ThresholdProfile:     semanticCfg.ThresholdProfile,
	}

	var selector zeromem.SemanticSelector
	if strings.EqualFold(strings.TrimSpace(selectorCfg.Mode), "active") || strings.EqualFold(strings.TrimSpace(selectorCfg.Mode), "shadow") {
		var jevClient zeromem.JudgmentEvaluator
		var err error
		if semanticCfg.Provider != "decisions" {
			jevClient, err = judgment.New(judgment.Config{
				Provider:   semanticCfg.Provider,
				APIKey:     semanticCfg.APIKey,
				BaseURL:    semanticCfg.BaseURL,
				Model:      semanticCfg.Model,
				Timeout:    time.Duration(semanticCfg.TimeoutMs) * time.Millisecond,
				MaxRetries: semanticCfg.MaxRetries,
			})
		}
		if semanticCfg.Provider == "decisions" || semanticCfg.InheritDecisions {
			var fallback zeromem.JudgmentEvaluator
			if err == nil {
				fallback = jevClient
			}
			jevClient = liveDecisionEvaluator{defaults: a.decisionDefaults, judgments: &a.memoryJudgments, cfg: semanticCfg, fallback: fallback, fallbackErr: err}
			err = nil
		}
		if err != nil {
			log.Warn().
				Err(err).
				Str("provider", strings.TrimSpace(semanticCfg.Provider)).
				Str("model", strings.TrimSpace(semanticCfg.Model)).
				Msg("zeromem_semantic_selector_disabled")
		} else {
			legacy := zeromem.NewJevSelector(jevClient, selectorCfg)
			legacy.RedactText = memory.RedactMemoryText
			selector = legacy
		}
	}
	return &zeroMemService{
		currentPolicy:    a.zeroMemPolicy.Load,
		retrievalPolicy:  semanticCfg.RetrievalPolicy,
		shadowSlot:       make(chan struct{}, 1),
		chat:             chat,
		embedder:         newZeroMemEmbedder(embedCfg),
		semanticCfg:      selectorCfg,
		semanticProvider: strings.TrimSpace(semanticCfg.Provider),
		selector:         selector,
		relevance:        liveDecisionEvaluator{defaults: a.decisionDefaults, judgments: &a.memoryJudgments, cfg: semanticCfg},
		authEnabled:      authEnabled,
		indexes:          map[int64]*zeromem.Index{},
		syncDone:         map[int64]chan struct{}{},
		syncErr:          map[int64]bool{},
		syncSkipped:      map[int64]int{},
		transitVers:      map[int64]map[string]string{},
	}
}

func (s *zeroMemService) policy() string {
	if s.currentPolicy != nil {
		if policy := s.currentPolicy(); policy != nil {
			return *policy
		}
	}
	return s.retrievalPolicy
}

func (s *zeroMemService) setTransitStore(store transit.Store) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.transit = store
	s.mu.Unlock()
}

func (s *zeroMemService) setSnapshotDir(dir string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.snapshots = newZeroMemSnapshotStore(dir)
	s.mu.Unlock()
}

// RetrieveZeroMemEvidence implements memory.ZeroMemRetriever. It kicks off a
// background history sync for the user and answers from the current index.
// When the index is still empty (first use after startup), it waits for the
// sync bounded by the lane context so small histories work on the very first
// prompt instead of returning nothing.
func (s *zeroMemService) RetrieveZeroMemEvidence(ctx context.Context, req memory.ZeroMemRequest) (memory.ZeroMemContext, error) {
	if s == nil {
		return memory.ZeroMemContext{}, nil
	}
	if req.ProjectID != "" {
		records, handled, err := s.directProjectEvidence(ctx, req)
		if err != nil {
			return memory.ZeroMemContext{}, err
		}
		if handled {
			res := zeromem.QueryResult{Route: zeromem.RouteLocal}
			res.SemanticProfile.FallbackReason = "disabled"
			res.Evidence = projectEvidence(records)
			candidates := len(res.Evidence)
			if candidates > 0 && res.Evidence[0].Role == "proposal" {
				res.Evidence, err = s.admitEvidence(ctx, req, res.Evidence, s.policy())
				if err != nil {
					return memory.ZeroMemContext{}, fmt.Errorf("zero-mem relevance decision unavailable")
				}
			}
			if len(res.Evidence) == 0 {
				return memory.ZeroMemContext{}, nil
			}
			text, passages := renderZeroMemSection(res, req.MaxTokens, false)
			return memory.ZeroMemContext{Text: text, Items: len(passages), Diagnostics: memory.ZeroMemDiagnostics{Passages: passages, CandidateCount: candidates}}, nil
		}
	}
	ix := s.indexFor(req.UserID)
	done := s.syncAsync(req.UserID)
	indexSyncStatus := "ready"
	if ix.Stats().Turns == 0 {
		wait := zeroMemInitialSyncWait(ctx)
		if wait <= 0 {
			indexSyncStatus = "in_progress"
		} else {
			timer := time.NewTimer(wait)
			select {
			case <-done:
				stopAndDrainTimer(timer)
			case <-timer.C:
				indexSyncStatus = "in_progress"
			case <-ctx.Done():
				stopAndDrainTimer(timer)
				indexSyncStatus = "in_progress"
			}
		}
	}

	policy := s.policy()
	query := memory.RedactMemoryText(req.Query)
	if req.PriorUserTurn != "" {
		prior, _ := budget.TruncateMiddle(memory.RedactMemoryText(req.PriorUserTurn), 600, nil)
		query = prior + "\n" + query
	}
	res, err := ix.QueryWith(ctx, query, zeromem.QueryOptions{Deterministic: policy != "", Exclude: zeroMemTurnExcluder(req), Validate: func(ctx context.Context, turns []zeromem.Turn) (map[string]bool, error) {
		return s.liveTurns(ctx, req, turns)
	}})
	if err != nil {
		log.Warn().
			Err(err).
			Int64("user_id", req.UserID).
			Str("session_id", req.SessionID).
			Str("mode", s.semanticCfg.Mode).
			Str("provider", s.semanticProvider).
			Msg("zeromem_query_failed")
		return memory.ZeroMemContext{}, err
	}
	s.mu.Lock()
	res.IndexSkippedTurns = s.syncSkipped[req.UserID]
	if s.syncErr[req.UserID] {
		indexSyncStatus = "error"
	} else if res.IndexSkippedTurns > 0 {
		indexSyncStatus = "partial"
	}
	s.mu.Unlock()
	res.IndexSyncStatus = indexSyncStatus
	candidates := len(res.Evidence)
	res.Evidence, err = s.admitEvidence(ctx, req, res.Evidence, policy)
	if err != nil {
		log.Warn().Int("candidates", candidates).Msg("zeromem_relevance_failed")
		return memory.ZeroMemContext{}, fmt.Errorf("zero-mem relevance decision unavailable")
	}
	if store, ok := s.chat.(interface {
		ProjectMemoryVersions(context.Context, *int64, string, string, time.Time) ([]persist.ChatMessage, error)
	}); ok && req.ProjectID != "" {
		var owner *int64
		if s.authEnabled {
			owner = &req.UserID
		}
		facts, err := store.ProjectMemoryVersions(ctx, owner, req.ProjectID, req.Query, time.Now())
		if err != nil {
			return memory.ZeroMemContext{}, err
		}
		res.Evidence = append(projectEvidence(facts), res.Evidence...)
	}
	log.Debug().Str("retrieval_policy", policy).Int("candidates", candidates).Int("returned", len(res.Evidence)).Msg("zeromem_evidence_selected")
	logZeroMemQuery(req.UserID, req.SessionID, s.semanticCfg.Mode, s.semanticProvider, res)
	diag := zeroMemDiagnostics(res)
	text, items := "", 0
	if len(res.Evidence) > 0 {
		text, diag.Passages = renderZeroMemSection(res, req.MaxTokens, req.LinkVerifiedTools)
		items = len(diag.Passages)
	}
	return memory.ZeroMemContext{
		Text:        text,
		Items:       items,
		Diagnostics: diag,
	}, nil
}

func zeroMemInitialSyncWait(ctx context.Context) time.Duration {
	wait := zeroMemInitialSyncWaitMax
	if ctx == nil {
		return wait
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return wait
	}
	available := time.Until(deadline) - zeroMemQueryReserve
	if available <= 0 {
		return 0
	}
	if available < wait {
		return available
	}
	return wait
}

func stopAndDrainTimer(timer *time.Timer) {
	if timer == nil || timer.Stop() {
		return
	}
	select {
	case <-timer.C:
	default:
	}
}
