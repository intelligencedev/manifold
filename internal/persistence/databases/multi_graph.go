package databases

import (
	"context"
	"time"
)

// TypedGraphDB is an optional extension for graph backends that can store
// orthogonal graph views without encoding the graph type into the relation.
type TypedGraphDB interface {
	TypedUpsertEdge(ctx context.Context, srcID, graphType, rel, dstID string, props map[string]any) error
	TypedNeighbors(ctx context.Context, id, graphType, rel string) ([]string, error)
}

// TypedEdge is a graph-view-specific edge with its stored properties. It is
// used by maintenance operations that need confidence, weight, or review state.
type TypedEdge struct {
	Source    string
	GraphType string
	Rel       string
	Target    string
	Weight    float64
	Props     map[string]any
}

type TypedEdgeInput struct {
	Source    string
	GraphType string
	Rel       string
	Target    string
	Props     map[string]any
}

// MagmaEventSummary is the minimal durable event shape needed for lifecycle
// operations without depending on the memory/magma package.
type MagmaEventSummary struct {
	ID        string
	Tenant    string
	Session   string
	CreatedAt time.Time
}

// MagmaEdgeReader returns outgoing edges, including their policy and weight metadata.
type MagmaEdgeReader interface {
	MagmaNeighborEdges(context.Context, string, string, string) ([]TypedEdge, error)
}

// MagmaGraphMaintenanceDB is an optional graph backend extension for MAGMA
// lifecycle operations. Backends without this interface still support normal
// ingestion and retrieval, but pruning and review APIs become no-ops.
type MagmaGraphMaintenanceDB interface {
	ListMagmaEvents(ctx context.Context) ([]MagmaEventSummary, error)
	ListMagmaEdges(ctx context.Context) ([]TypedEdge, error)
	UpsertMagmaEdgeProps(ctx context.Context, edge TypedEdge) error
	DeleteMagmaEdge(ctx context.Context, srcID, graphType, rel, dstID string) error
	DeleteMagmaEvent(ctx context.Context, id string) error
}

// TypedUpsertEdge writes a graph-view-specific edge. Backends that do not
// implement TypedGraphDB are supported by prefixing the relation name.
func TypedUpsertEdge(ctx context.Context, graph GraphDB, edge TypedEdgeInput) error {
	if graph == nil {
		return nil
	}
	if typed, ok := graph.(TypedGraphDB); ok {
		return typed.TypedUpsertEdge(ctx, edge.Source, edge.GraphType, edge.Rel, edge.Target, edge.Props)
	}
	cp := make(map[string]any, len(edge.Props)+1)
	for k, v := range edge.Props {
		cp[k] = v
	}
	cp["graph_type"] = edge.GraphType
	return graph.UpsertEdge(ctx, edge.Source, typedRel(edge.GraphType, edge.Rel), edge.Target, cp)
}

// TypedNeighbors reads graph-view-specific neighbors with the same fallback
// relation encoding used by TypedUpsertEdge.
func TypedNeighbors(ctx context.Context, graph GraphDB, id, graphType, rel string) ([]string, error) {
	if graph == nil {
		return nil, nil
	}
	if typed, ok := graph.(TypedGraphDB); ok {
		return typed.TypedNeighbors(ctx, id, graphType, rel)
	}
	return graph.Neighbors(ctx, id, typedRel(graphType, rel))
}

func typedRel(graphType, rel string) string {
	if graphType == "" {
		return rel
	}
	return graphType + ":" + rel
}
