package magma

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"manifold/internal/llm"
	"manifold/internal/persistence/databases"
	"manifold/internal/rag/embedder"

	"go.opentelemetry.io/otel/attribute"
)

type Service struct {
	store  *Store
	vector databases.VectorStore
	emb    embedder.Embedder
	queue  chan string
	cfg    ServiceConfig

	startOnce  sync.Once
	lifeOnce   sync.Once
	closeOnce  sync.Once
	workerWG   sync.WaitGroup
	cancel     context.CancelFunc
	lifeCancel context.CancelFunc

	processedTotal atomic.Uint64
	failedTotal    atomic.Uint64
	droppedTotal   atomic.Uint64
	errMu          sync.RWMutex
	lastErr        error
}

func NewService(graph databases.GraphDB, vector databases.VectorStore, emb embedder.Embedder) *Service {
	return NewServiceWithConfig(graph, vector, emb, ServiceConfig{})
}

func NewServiceWithConfig(graph databases.GraphDB, vector databases.VectorStore, emb embedder.Embedder, cfg ServiceConfig) *Service {
	if emb == nil {
		emb = embedder.NewDeterministic(64, true, 0)
	}
	cfg = normalizeServiceConfig(cfg)
	return &Service{
		store:  NewStore(graph),
		vector: vector,
		emb:    emb,
		queue:  make(chan string, cfg.QueueSize),
		cfg:    cfg,
	}
}

// ConfigureLLM updates the consolidation/intent LLM binding and optional prompt
// overrides after construction (e.g. once specialists are loaded).
func (s *Service) ConfigureLLM(provider llm.Provider, model string, prompts PromptConfig) {
	if s == nil {
		return
	}
	s.cfg.LLM = provider
	if strings.TrimSpace(model) != "" {
		s.cfg.Model = strings.TrimSpace(model)
	}
	if strings.TrimSpace(prompts.ConsolidationExtraction) != "" {
		s.cfg.Prompts.ConsolidationExtraction = strings.TrimSpace(prompts.ConsolidationExtraction)
	}
	if strings.TrimSpace(prompts.IntentClassification) != "" {
		s.cfg.Prompts.IntentClassification = strings.TrimSpace(prompts.IntentClassification)
	}
}

func (s *Service) StartConsolidationWorkers(ctx context.Context, workers int) {
	if s == nil {
		return
	}
	if workers < 0 {
		return
	}
	if workers <= 0 {
		workers = 1
	}
	s.startOnce.Do(func() {
		workerCtx, cancel := context.WithCancel(ctx)
		s.cancel = cancel
		for range workers {
			s.workerWG.Add(1)
			go s.runConsolidationWorker(workerCtx)
		}
	})
}

func (s *Service) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		if s.lifeCancel != nil {
			s.lifeCancel()
		}
		s.workerWG.Wait()
	})
}

func (s *Service) StartLifecycleWorker(ctx context.Context, interval time.Duration) {
	if s == nil || interval <= 0 {
		return
	}
	s.lifeOnce.Do(func() {
		workerCtx, cancel := context.WithCancel(ctx)
		s.lifeCancel = cancel
		s.workerWG.Add(1)
		go s.runLifecycleWorker(workerCtx, interval)
	})
}

func (s *Service) Ingest(ctx context.Context, in IngestRequest) (resp EventIngestResponse, err error) {
	ctx, span := startSpan(ctx, "magma.ingest",
		attribute.String("magma.tenant", in.Tenant),
		attribute.String("magma.session", in.SessionID),
		attribute.Int("magma.graphs", len(in.Graphs)),
	)
	defer endSpan(span, &err)
	if s == nil || s.store == nil {
		return EventIngestResponse{}, errors.New("magma service is not configured")
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return EventIngestResponse{}, errors.New("magma ingest text is empty")
	}
	createdAt := in.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	embedding, err := s.embed(ctx, text)
	if err != nil {
		return EventIngestResponse{}, err
	}
	event := EventNode{
		ID:           eventID(in.Tenant, in.ID),
		Tenant:       in.Tenant,
		Session:      in.SessionID,
		Text:         text,
		Embedding:    embedding,
		Metadata:     cloneAnyMap(in.Metadata),
		Graphs:       append([]GraphType(nil), in.Graphs...),
		SemanticTopK: in.SemanticTopK,
		CreatedAt:    createdAt,
	}
	if err := s.store.StoreEvent(ctx, event); err != nil {
		return EventIngestResponse{}, err
	}
	if s.vector != nil {
		metadata := map[string]string{"tenant": in.Tenant, "session": in.SessionID, "kind": "magma_event"}
		if err := s.vector.Upsert(ctx, event.ID, embedding, metadata); err != nil {
			return EventIngestResponse{}, err
		}
	}
	status := "queued"
	if !s.enqueue(event.ID) {
		status = "queue_full"
	}
	span.SetAttributes(attribute.String("magma.event_id", event.ID), attribute.String("magma.ingest.status", status))
	return EventIngestResponse{EventID: event.ID, Status: status}, nil
}

func (s *Service) Consolidate(ctx context.Context, eventID string) (err error) {
	ctx, span := startSpan(ctx, "magma.consolidate", attribute.String("magma.event_id", eventID))
	defer endSpan(span, &err)
	start := time.Now()
	tenant := ""
	defer func() {
		status := "success"
		success := 1.0
		if err != nil {
			status = "error"
			success = 0
		}
		s.observeHistogram("magma_ingestion_consolidation_ms", float64(time.Since(start)/time.Millisecond), map[string]string{"tenant": tenant, "status": status})
		s.observeHistogram("magma_consolidation_success_rate", success, map[string]string{"tenant": tenant, "status": status})
	}()
	if s == nil || s.store == nil {
		return errors.New("magma service is not configured")
	}
	event, ok := s.store.GetEvent(ctx, eventID)
	if !ok {
		return errors.New("magma event not found")
	}
	tenant = event.Tenant
	span.SetAttributes(attribute.String("magma.tenant", tenant), attribute.String("magma.session", event.Session))
	if len(event.Embedding) == 0 {
		embedding, err := s.embed(ctx, event.Text)
		if err != nil {
			return err
		}
		event.Embedding = embedding
	}
	var extracted llmExtraction
	extractedOK := false
	if s.llmExtractionEnabled(event) {
		extracted, extractedOK = s.extractWithLLM(ctx, event)
	}
	attrs := NormalizeTemporal(event.Text, event.CreatedAt)
	if extractedOK && extracted.TemporalAttrs != (TemporalAttrs{}) {
		attrs = extracted.TemporalAttrs
	}
	var entities []EntityMention
	if s.graphEnabledForEvent(event, GraphEntity) {
		entities = ResolveEntitiesForTenant(event.Text, event.Tenant)
		if extractedOK && len(extracted.Entities) > 0 {
			entities = extracted.Entities
		}
		s.observeHistogram("magma_entity_resolution_accuracy", entityResolutionAccuracy(entities), map[string]string{"tenant": event.Tenant})
	}
	edges := make([]Edge, 0, len(entities)+4)
	if s.graphEnabledForEvent(event, GraphSemantic) {
		edges = append(edges, s.semanticEdges(ctx, event)...)
	}
	if s.graphEnabledForEvent(event, GraphTemporal) {
		edges = append(edges, s.temporalEdges(ctx, event, attrs)...)
	}
	if s.graphEnabledForEvent(event, GraphCausal) {
		causalEdges := ExtractCausalEdges(event)
		if extractedOK && len(extracted.CausalEdges) > 0 {
			causalEdges = extracted.CausalEdges
		}
		edges = append(edges, causalEdges...)
	}
	span.SetAttributes(
		attribute.Int("magma.entities", len(entities)),
		attribute.Int("magma.edges", len(edges)),
		attribute.Bool("magma.llm_extracted", extractedOK),
	)
	return s.store.BatchUpsert(ctx, BatchUpsertRequest{
		Event:           event,
		TemporalAttrs:   attrs,
		Entities:        entities,
		Edges:           edges,
		SkipEntityLinks: !s.entityCoReferenceEnabled(event),
	})
}

func (s *Service) DrainConsolidation(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = len(s.queue)
	}
	processed := 0
	for processed < limit {
		select {
		case eventID := <-s.queue:
			batch := s.collectConsolidationBatch(eventID, min(s.cfg.BatchSize, limit-processed))
			n, err := s.consolidateQueuedBatch(ctx, batch)
			processed += n
			if err != nil {
				return processed, err
			}
		default:
			return processed, nil
		}
	}
	return processed, nil
}

func (s *Service) runConsolidationWorker(ctx context.Context) {
	defer s.workerWG.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case eventID := <-s.queue:
			_, _ = s.consolidateQueuedBatch(ctx, s.collectConsolidationBatch(eventID, s.cfg.BatchSize))
		}
	}
}

func (s *Service) runLifecycleWorker(ctx context.Context, interval time.Duration) {
	defer s.workerWG.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.Prune(ctx, LifecyclePolicy{}); err != nil {
				s.setLastError(err)
			}
		}
	}
}

func (s *Service) Stats() ServiceStats {
	if s == nil {
		return ServiceStats{}
	}
	s.errMu.RLock()
	var lastErr string
	if s.lastErr != nil {
		lastErr = s.lastErr.Error()
	}
	s.errMu.RUnlock()
	return ServiceStats{
		QueueDepth:     len(s.queue),
		ProcessedTotal: s.processedTotal.Load(),
		FailedTotal:    s.failedTotal.Load(),
		DroppedTotal:   s.droppedTotal.Load(),
		LastError:      lastErr,
	}
}

func (s *Service) Query(ctx context.Context, query string, opt QueryOptions) (ctxOut StructuredContext, err error) {
	ctx, span := startSpan(ctx, "magma.query",
		attribute.String("magma.tenant", opt.Tenant),
		attribute.Int("magma.query.max_hops", opt.MaxHops),
		attribute.Int("magma.query.max_nodes", opt.MaxNodes),
	)
	defer endSpan(span, &err)
	engine := QueryEngine{Service: s}
	ctxOut, err = engine.Query(ctx, query, opt)
	span.SetAttributes(
		attribute.String("magma.intent", ctxOut.Intent.String()),
		attribute.Int("magma.results", len(ctxOut.RawEvents)),
		attribute.Int("magma.anchor_count", ctxOut.AnchorCount),
	)
	return ctxOut, err
}

func (s *Service) Event(ctx context.Context, id string) (EventNode, bool) {
	if s == nil || s.store == nil {
		return EventNode{}, false
	}
	return s.store.GetEvent(ctx, id)
}

func (s *Service) Events(ctx context.Context) ([]EventNode, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	return s.store.ListEvents(ctx)
}

func (s *Service) Edges(ctx context.Context) ([]Edge, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	return s.store.ListEdges(ctx)
}

func (s *Service) MaintenanceEnabled() bool {
	if s == nil || s.store == nil {
		return false
	}
	return s.store.MaintenanceEnabled()
}

func (s *Service) embed(ctx context.Context, text string) ([]float32, error) {
	if s.emb == nil {
		return nil, nil
	}
	vectors, err := s.emb.EmbedBatch(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	if len(vectors) == 0 {
		return nil, nil
	}
	return vectors[0], nil
}

func (s *Service) enqueue(eventID string) bool {
	select {
	case s.queue <- eventID:
		return true
	default:
		s.droppedTotal.Add(1)
		return false
	}
}

func (s *Service) collectConsolidationBatch(firstEventID string, limit int) []string {
	if limit <= 0 {
		limit = 1
	}
	batch := make([]string, 0, limit)
	batch = append(batch, firstEventID)
	for len(batch) < limit {
		select {
		case eventID := <-s.queue:
			batch = append(batch, eventID)
		default:
			return batch
		}
	}
	return batch
}

func (s *Service) consolidateQueuedBatch(ctx context.Context, eventIDs []string) (int, error) {
	processed := 0
	var firstErr error
	for _, eventID := range eventIDs {
		if err := s.consolidateQueued(ctx, eventID); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		processed++
	}
	if firstErr != nil {
		s.setLastError(firstErr)
	}
	return processed, firstErr
}

func (s *Service) consolidateQueued(ctx context.Context, eventID string) error {
	if err := s.Consolidate(ctx, eventID); err != nil {
		s.failedTotal.Add(1)
		s.setLastError(err)
		return err
	}
	s.processedTotal.Add(1)
	s.setLastError(nil)
	return nil
}

func (s *Service) setLastError(err error) {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	s.lastErr = err
}

func (s *Service) observeHistogram(name string, value float64, labels map[string]string) {
	if s == nil || s.cfg.Observer == nil {
		return
	}
	s.cfg.Observer.ObserveHistogram(name, value, labels)
}

func (s *Service) graphEnabled(graphType GraphType) bool {
	if s == nil {
		return false
	}
	switch graphType {
	case GraphSemantic:
		return s.cfg.Graphs.Semantic
	case GraphTemporal:
		return s.cfg.Graphs.Temporal
	case GraphCausal:
		return s.cfg.Graphs.Causal
	case GraphEntity:
		return s.cfg.Graphs.Entity
	default:
		return false
	}
}

func (s *Service) graphEnabledForEvent(event EventNode, graphType GraphType) bool {
	if len(event.Graphs) == 0 {
		return s.graphEnabled(graphType)
	}
	for _, configured := range event.Graphs {
		if configured == graphType {
			return true
		}
	}
	return false
}

func (s *Service) llmExtractionEnabled(event EventNode) bool {
	if s == nil || s.cfg.LLM == nil {
		return false
	}
	return s.graphEnabledForEvent(event, GraphTemporal) || s.graphEnabledForEvent(event, GraphEntity) || s.graphEnabledForEvent(event, GraphCausal)
}

func (s *Service) entityCoReferenceEnabled(event EventNode) bool {
	return s != nil && s.cfg.Graphs.CoReference && s.graphEnabledForEvent(event, GraphEntity)
}

func (s *Service) skipEdgeForRetrieval(edge Edge) bool {
	state := edgeReviewState(edge)
	if state == "retracted" || (state == "needs_review" && stringProp(edge.Props, "review_reason") == "ungrounded_causal") {
		return true
	}
	if s == nil || !s.cfg.Lifecycle.RequireReviewApproval {
		return false
	}
	return state != "" && state != "approved"
}

func normalizeServiceConfig(cfg ServiceConfig) ServiceConfig {
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 1024
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 10
	}
	if cfg.SemanticTopK <= 0 {
		cfg.SemanticTopK = 20
	}
	if cfg.SimilarityThreshold <= 0 {
		cfg.SimilarityThreshold = 0.7
	}
	if !cfg.Graphs.Semantic && !cfg.Graphs.Temporal && !cfg.Graphs.Causal && !cfg.Graphs.Entity {
		cfg.Graphs = GraphConfig{Semantic: true, Temporal: true, Causal: true, Entity: true, CoReference: true}
	}
	return cfg
}
