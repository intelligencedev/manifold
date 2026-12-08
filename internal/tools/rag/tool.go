package ragtool

import (
	"context"
	"encoding/json"
	"fmt"
	"manifold/internal/graphscope"
	"strings"
	"time"

	"manifold/internal/agent/memory/magma"
	"manifold/internal/persistence/databases"
	"manifold/internal/rag/ingest"
	"manifold/internal/rag/retrieve"
	ragservice "manifold/internal/rag/service"
)

// Ingest tool
type ingestTool struct{ s *ragservice.Service }

// NewIngestTool constructs the rag_ingest tool backed by the RAG service.
func NewIngestTool(mgr databases.Manager, opts ...ragservice.Option) *ingestTool {
	s := ragservice.New(mgr, opts...)
	return &ingestTool{s: s}
}

// MAGMA lifecycle tool
type magmaLifecycleTool struct{ s *ragservice.Service }

// NewMagmaLifecycleTool constructs the magma_lifecycle tool backed by the RAG
// service's MAGMA backend.
func NewMagmaLifecycleTool(mgr databases.Manager, opts ...ragservice.Option) *magmaLifecycleTool {
	s := ragservice.New(mgr, opts...)
	return &magmaLifecycleTool{s: s}
}

func (t *magmaLifecycleTool) Name() string { return "magma_lifecycle" }

func (t *magmaLifecycleTool) JSONSchema() map[string]any {
	selector := map[string]any{
		"type":     "object",
		"required": []string{"source", "graph_type", "rel", "target"},
		"properties": map[string]any{
			"source":     map[string]any{"type": "string"},
			"graph_type": map[string]any{"type": "string", "enum": []any{"semantic", "temporal", "causal", "entity"}},
			"rel":        map[string]any{"type": "string"},
			"target":     map[string]any{"type": "string"},
		},
	}
	return map[string]any{
		"name":        t.Name(),
		"description": "Run MAGMA lifecycle maintenance and manually review, approve, or retract MAGMA graph edges.",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"action"},
			"properties": map[string]any{
				"action": map[string]any{"type": "string", "enum": []any{"prune", "review_edges", "approve_edge", "retract_edge"}},
				"policy": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"event_ttl_hours":          map[string]any{"type": "integer"},
						"max_edges_per_source_rel": map[string]any{"type": "integer"},
						"min_semantic_weight":      map[string]any{"type": "number"},
						"low_confidence_threshold": map[string]any{"type": "number"},
						"require_review_approval":  map[string]any{"type": "boolean"},
					},
				},
				"selector": selector,
				"reviewer": map[string]any{"type": "string"},
				"reason":   map[string]any{"type": "string"},
			},
		},
	}
}

func (t *magmaLifecycleTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Action string `json:"action"`
		Policy struct {
			EventTTLHours          int     `json:"event_ttl_hours"`
			MaxEdgesPerSourceRel   int     `json:"max_edges_per_source_rel"`
			MinSemanticWeight      float64 `json:"min_semantic_weight"`
			LowConfidenceThreshold float64 `json:"low_confidence_threshold"`
			RequireReviewApproval  bool    `json:"require_review_approval"`
		} `json:"policy"`
		Selector struct {
			Source    string `json:"source"`
			GraphType string `json:"graph_type"`
			Rel       string `json:"rel"`
			Target    string `json:"target"`
		} `json:"selector"`
		Reviewer string `json:"reviewer"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	ms := t.s.MagmaService()
	if ms == nil {
		return map[string]any{"ok": false, "error": "magma service is not configured"}, nil
	}
	switch args.Action {
	case "prune":
		stats, err := ms.Prune(ctx, magma.LifecyclePolicy{
			EventTTL:               time.Duration(args.Policy.EventTTLHours) * time.Hour,
			MaxEdgesPerSourceRel:   args.Policy.MaxEdgesPerSourceRel,
			MinSemanticWeight:      args.Policy.MinSemanticWeight,
			LowConfidenceThreshold: args.Policy.LowConfidenceThreshold,
			RequireReviewApproval:  args.Policy.RequireReviewApproval,
		})
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil
		}
		return map[string]any{"ok": true, "stats": stats}, nil
	case "review_edges":
		edges, err := ms.ReviewEdges(ctx)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil
		}
		return map[string]any{"ok": true, "edges": edges}, nil
	case "approve_edge":
		if err := ms.ApproveEdge(ctx, lifecycleSelector(args.Selector), args.Reviewer); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil
		}
		return map[string]any{"ok": true}, nil
	case "retract_edge":
		if err := ms.RetractEdge(ctx, lifecycleSelector(args.Selector), args.Reason); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil
		}
		return map[string]any{"ok": true}, nil
	default:
		return map[string]any{"ok": false, "error": "unknown action"}, nil
	}
}

func lifecycleSelector(in struct {
	Source    string `json:"source"`
	GraphType string `json:"graph_type"`
	Rel       string `json:"rel"`
	Target    string `json:"target"`
}) magma.EdgeSelector {
	return magma.EdgeSelector{
		Source:    in.Source,
		GraphType: magma.GraphType(in.GraphType),
		Rel:       in.Rel,
		Target:    in.Target,
	}
}

func (t *ingestTool) Name() string { return "rag_ingest" }

func (t *ingestTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Ingest a document into RAG (chunk -> search/vector/graph).",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"id", "text"},
			"properties": map[string]any{
				"id":       map[string]any{"type": "string", "description": "Unified document ID (doc:<ns>:<slug|hash>)"},
				"title":    map[string]any{"type": "string"},
				"url":      map[string]any{"type": "string"},
				"source":   map[string]any{"type": "string"},
				"text":     map[string]any{"type": "string", "description": "Full document text to ingest"},
				"metadata": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
				"language": map[string]any{"type": "string"},
				"tenant":   map[string]any{"type": "string"},
				"acl":      map[string]any{"type": "object"},
				"options": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"chunking": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"strategy":   map[string]any{"type": "string"},
								"max_tokens": map[string]any{"type": "integer"},
								"overlap":    map[string]any{"type": "integer"},
							},
						},
						"embedding": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"enabled":    map[string]any{"type": "boolean"},
								"model":      map[string]any{"type": "string"},
								"dimensions": map[string]any{"type": "integer"},
							},
						},
						"graph": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"enabled":          map[string]any{"type": "boolean"},
								"extract_entities": map[string]any{"type": "boolean"},
								"external_refs":    map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
							},
						},
						"magma": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"enabled":             map[string]any{"type": "boolean"},
								"session_id":          map[string]any{"type": "string"},
								"graphs":              map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []any{"semantic", "temporal", "causal", "entity"}}},
								"consolidation_model": map[string]any{"type": "string"},
								"top_semantic_k":      map[string]any{"type": "integer"},
							},
						},
						"reingest_policy": map[string]any{"type": "string", "enum": []any{"skip_if_unchanged", "overwrite", "new_version"}},
						"version":         map[string]any{"type": "integer"},
						"idempotency_key": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
}

func (t *ingestTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	// Define a mirror of ingest.IngestRequest that is JSON-friendly
	var args struct {
		ID       string         `json:"id"`
		Title    string         `json:"title"`
		URL      string         `json:"url"`
		Source   string         `json:"source"`
		Text     string         `json:"text"`
		Metadata map[string]any `json:"metadata"`
		Language string         `json:"language"`
		Tenant   string         `json:"tenant"`
		ACL      map[string]any `json:"acl"`
		Options  struct {
			Chunking struct {
				Strategy  string `json:"strategy"`
				MaxTokens int    `json:"max_tokens"`
				Overlap   int    `json:"overlap"`
			} `json:"chunking"`
			Embedding struct {
				Enabled    bool   `json:"enabled"`
				Model      string `json:"model"`
				Dimensions int    `json:"dimensions"`
			} `json:"embedding"`
			Graph struct {
				Enabled         bool              `json:"enabled"`
				ExtractEntities bool              `json:"extract_entities"`
				ExternalRefs    map[string]string `json:"external_refs"`
			} `json:"graph"`
			Magma struct {
				Enabled            bool     `json:"enabled"`
				SessionID          string   `json:"session_id"`
				Graphs             []string `json:"graphs"`
				ConsolidationModel string   `json:"consolidation_model"`
				TopSemanticK       int      `json:"top_semantic_k"`
			} `json:"magma"`
			ReingestPolicy string `json:"reingest_policy"`
			Version        int    `json:"version"`
			IdempotencyKey string `json:"idempotency_key"`
		} `json:"options"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}

	if tenant, scoped := graphscope.FromContext(ctx); scoped && (args.Options.Magma.Enabled || strings.HasPrefix(args.Tenant, "chat:")) {
		if tenant == "" {
			return nil, fmt.Errorf("graph memory requires a project or session")
		}
		args.Tenant = tenant
	}
	// Map to ingest.IngestRequest
	pol := ingest.ReingestSkipIfUnchanged
	switch args.Options.ReingestPolicy {
	case string(ingest.ReingestOverwrite):
		pol = ingest.ReingestOverwrite
	case string(ingest.ReingestNewVersion):
		pol = ingest.ReingestNewVersion
	}
	req := ingest.IngestRequest{
		ID:       args.ID,
		Title:    args.Title,
		URL:      args.URL,
		Source:   args.Source,
		Text:     args.Text,
		Metadata: args.Metadata,
		Language: args.Language,
		Tenant:   args.Tenant,
		ACL:      args.ACL,
		Options: ingest.IngestOptions{
			Chunking:       ingest.ChunkingOptions{Strategy: args.Options.Chunking.Strategy, MaxTokens: args.Options.Chunking.MaxTokens, Overlap: args.Options.Chunking.Overlap},
			Embedding:      ingest.EmbeddingOptions{Enabled: args.Options.Embedding.Enabled, Model: args.Options.Embedding.Model, Dimensions: args.Options.Embedding.Dimensions},
			Graph:          ingest.GraphOptions{Enabled: args.Options.Graph.Enabled, ExtractEntities: args.Options.Graph.ExtractEntities, ExternalRefs: args.Options.Graph.ExternalRefs},
			Magma:          ingest.MagmaOptions{Enabled: args.Options.Magma.Enabled, SessionID: args.Options.Magma.SessionID, Graphs: args.Options.Magma.Graphs, ConsolidationModel: args.Options.Magma.ConsolidationModel, TopSemanticK: args.Options.Magma.TopSemanticK},
			ReingestPolicy: pol,
			Version:        args.Options.Version,
			IdempotencyKey: args.Options.IdempotencyKey,
		},
	}

	resp, err := t.s.Ingest(ctx, req)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "doc_id": resp.DocID, "version": resp.Version, "chunk_ids": resp.ChunkIDs, "magma_event_id": resp.MagmaEventID, "stats": resp.Stats, "warnings": resp.Warnings}, nil
}

// Retrieve tool
type retrieveTool struct{ s *ragservice.Service }

// NewRetrieveTool constructs the rag_retrieve tool backed by the RAG service.
func NewRetrieveTool(mgr databases.Manager, opts ...ragservice.Option) *retrieveTool {
	s := ragservice.New(mgr, opts...)
	return &retrieveTool{s: s}
}

func (t *retrieveTool) Name() string { return "rag_retrieve" }

func (t *retrieveTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Execute a hybrid RAG retrieval over Search/Vector/Graph and return fused results.",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"query"},
			"properties": map[string]any{
				"query":           map[string]any{"type": "string"},
				"instruction":     map[string]any{"type": "string", "description": "Optional instruction task description applied to the query at embedding time (we will format as 'Instruct: {instruction}\\nQuery: {query}')"},
				"k":               map[string]any{"type": "integer"},
				"ft_k":            map[string]any{"type": "integer"},
				"vec_k":           map[string]any{"type": "integer"},
				"alpha":           map[string]any{"type": "number"},
				"use_rrf":         map[string]any{"type": "boolean"},
				"rrf_k":           map[string]any{"type": "integer"},
				"include_text":    map[string]any{"type": "boolean"},
				"include_snippet": map[string]any{"type": "boolean"},
				"diversify":       map[string]any{"type": "boolean"},
				"rerank":          map[string]any{"type": "boolean", "description": "When true, use the configured external reranking endpoint. Ignored when reranking.enabled is false."},
				"graph_augment":   map[string]any{"type": "boolean"},
				"magma": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"enabled":               map[string]any{"type": "boolean"},
						"intent_hint":           map[string]any{"type": "string", "enum": []any{"auto", "temporal", "entity", "causal", "semantic"}},
						"max_hops":              map[string]any{"type": "integer"},
						"max_nodes":             map[string]any{"type": "integer"},
						"context_format":        map[string]any{"type": "string", "enum": []any{"structured", "text"}},
						"intent_classification": map[string]any{"type": "string", "enum": []any{"rules", "llm", "semantic", "hybrid"}},
					},
				},
				"tenant": map[string]any{"type": "string"},
				"filter": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
			},
		},
	}
}

func (t *retrieveTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Query          string  `json:"query"`
		Instruction    string  `json:"instruction"`
		K              int     `json:"k"`
		FtK            int     `json:"ft_k"`
		VecK           int     `json:"vec_k"`
		Alpha          float64 `json:"alpha"`
		UseRRF         bool    `json:"use_rrf"`
		RRFK           int     `json:"rrf_k"`
		IncludeText    bool    `json:"include_text"`
		IncludeSnippet bool    `json:"include_snippet"`
		Diversify      bool    `json:"diversify"`
		Rerank         bool    `json:"rerank"`
		GraphAugment   bool    `json:"graph_augment"`
		Magma          struct {
			Enabled              bool   `json:"enabled"`
			IntentHint           string `json:"intent_hint"`
			MaxHops              int    `json:"max_hops"`
			MaxNodes             int    `json:"max_nodes"`
			ContextFormat        string `json:"context_format"`
			IntentClassification string `json:"intent_classification"`
		} `json:"magma"`
		Tenant string            `json:"tenant"`
		Filter map[string]string `json:"filter"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if tenant, scoped := graphscope.FromContext(ctx); scoped && (args.Magma.Enabled || args.GraphAugment || strings.HasPrefix(args.Tenant, "chat:")) {
		if tenant == "" {
			return nil, fmt.Errorf("graph memory requires a project or session")
		}
		args.Tenant = tenant
	}
	opt := retrieve.RetrieveOptions{
		K: args.K, FtK: args.FtK, VecK: args.VecK, Alpha: args.Alpha,
		UseRRF: args.UseRRF, RRFK: args.RRFK,
		IncludeText: args.IncludeText, IncludeSnippet: args.IncludeSnippet,
		Diversify: args.Diversify, Rerank: args.Rerank, GraphAugment: args.GraphAugment,
		Tenant: args.Tenant, Filter: args.Filter, Instruction: args.Instruction,
		Magma: retrieve.MagmaRetrieveOptions{Enabled: args.Magma.Enabled, IntentHint: args.Magma.IntentHint, MaxHops: args.Magma.MaxHops, MaxNodes: args.Magma.MaxNodes, ContextFormat: args.Magma.ContextFormat, IntentClassification: args.Magma.IntentClassification},
	}
	resp, err := t.s.Retrieve(ctx, args.Query, opt)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "query": resp.Query, "items": resp.Items, "debug": resp.Debug}, nil
}
