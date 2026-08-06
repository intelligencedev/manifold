package zeromem

// EntityGraph is the entity-context graph of paper eq 3-4: observed
// co-occurrence only, no inferred relations. Context units are turns; the
// bipartite entity-turn structure plus in-session turn adjacency (recovered at
// PPR time) is equivalent to the paper's V_d ∪ V_e with E_de and E_dd edges.
// Edge weight w(d,e) = c(e,d) / Σ_e' c(e',d).
type EntityGraph struct {
	Entities []EntityNode
	byCanon  map[string]uint32
	// Postings maps entity -> [(turn, count)].
	Postings [][]entityTurn
	// TurnEntities maps turn -> [(entity, count)].
	TurnEntities [][]entityTurn
}

// EntityNode is one entity vertex.
type EntityNode struct {
	Canon   string
	Display string
	Kind    EntityKind
}

type entityTurn struct {
	ID    uint32
	Count float32
}

// NewEntityGraph returns an empty graph.
func NewEntityGraph() *EntityGraph {
	return &EntityGraph{byCanon: map[string]uint32{}}
}

// EntityID resolves a canonical name to its node id.
func (g *EntityGraph) EntityID(canon string) (uint32, bool) {
	id, ok := g.byCanon[canon]
	return id, ok
}

// AddTurn registers a turn's extracted entities and returns the ids of
// entities new to the graph. Turn indices must be densely sequential.
func (g *EntityGraph) AddTurn(turn uint32, extracted []Entity) []uint32 {
	counts := map[uint32]float32{}
	var fresh []uint32
	order := make([]uint32, 0, len(extracted))
	for _, e := range extracted {
		id, ok := g.byCanon[e.Canon]
		if !ok {
			id = uint32(len(g.Entities))
			g.byCanon[e.Canon] = id
			g.Entities = append(g.Entities, EntityNode{Canon: e.Canon, Display: e.Display, Kind: e.Kind})
			g.Postings = append(g.Postings, nil)
			fresh = append(fresh, id)
		}
		if _, seen := counts[id]; !seen {
			order = append(order, id)
		}
		counts[id]++
	}
	row := make([]entityTurn, 0, len(counts))
	for _, id := range sortedIDs(order) {
		row = append(row, entityTurn{ID: id, Count: counts[id]})
	}
	for _, et := range row {
		g.Postings[et.ID] = append(g.Postings[et.ID], entityTurn{ID: turn, Count: et.Count})
	}
	g.TurnEntities = append(g.TurnEntities, row)
	return fresh
}

// TurnWeights returns the normalized w(d,e) rows for one turn.
func (g *EntityGraph) TurnWeights(turn uint32) []entityTurn {
	row := g.TurnEntities[turn]
	var total float32
	for _, et := range row {
		total += et.Count
	}
	if total == 0 {
		return nil
	}
	out := make([]entityTurn, len(row))
	for i, et := range row {
		out[i] = entityTurn{ID: et.ID, Count: et.Count / total}
	}
	return out
}

// EntityWeights returns the turns containing an entity, count-weighted and
// normalized over the posting.
func (g *EntityGraph) EntityWeights(entity uint32) []entityTurn {
	posting := g.Postings[entity]
	var total float32
	for _, et := range posting {
		total += et.Count
	}
	if total == 0 {
		return nil
	}
	out := make([]entityTurn, len(posting))
	for i, et := range posting {
		out[i] = entityTurn{ID: et.ID, Count: et.Count / total}
	}
	return out
}

// Len is the number of entity nodes.
func (g *EntityGraph) Len() int { return len(g.Entities) }

// IsEmpty reports whether the graph has no entities.
func (g *EntityGraph) IsEmpty() bool { return len(g.Entities) == 0 }

func sortedIDs(ids []uint32) []uint32 {
	out := append([]uint32(nil), ids...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
