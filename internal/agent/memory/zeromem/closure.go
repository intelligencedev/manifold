package zeromem

import "strings"

// EvidenceRole labels how a turn entered the evidence set (paper eq 14).
type EvidenceRole string

const (
	// RoleMain is fused primary evidence.
	RoleMain EvidenceRole = "main"
	// RoleGraphBridge is a turn added for relational/bridging support.
	RoleGraphBridge EvidenceRole = "graph_bridge"
	// RoleLocalNeighbor is a turn added to restore local conversational state.
	RoleLocalNeighbor EvidenceRole = "local_neighbor"
)

// Selected is one member of the closed evidence set.
type Selected struct {
	Turn  uint32
	Score float32
	Role  EvidenceRole
	// Anchor is the main turn this supports (itself for mains).
	Anchor uint32
}

// closeEvidence implements paper eq 14: main evidence plus graph bridges and
// local neighbors, deduped by turn.
func closeEvidence(main []scoredTurn, graph *EntityGraph, turns []Turn, cfg *Config) []Selected {
	seen := map[uint32]bool{}
	out := make([]Selected, 0, len(main)*3)
	for _, m := range main {
		seen[m.Turn] = true
		out = append(out, Selected{Turn: m.Turn, Score: m.Score, Role: RoleMain, Anchor: m.Turn})
	}
	for _, m := range main {
		if bridge, ok := bestGraphNeighbor(m.Turn, graph, seen); ok {
			seen[bridge] = true
			out = append(out, Selected{Turn: bridge, Score: m.Score * 0.5, Role: RoleGraphBridge, Anchor: m.Turn})
		}
		for _, nb := range localNeighbors(m.Turn, turns, cfg) {
			if !seen[nb] {
				seen[nb] = true
				out = append(out, Selected{Turn: nb, Score: m.Score * 0.5, Role: RoleLocalNeighbor, Anchor: m.Turn})
			}
		}
	}
	return out
}

// bestGraphNeighbor finds the turn sharing entities with m, scored by minimum
// shared weight.
func bestGraphNeighbor(m uint32, graph *EntityGraph, seen map[uint32]bool) (uint32, bool) {
	mWeights := graph.TurnWeights(m)
	var bestTurn uint32
	var bestScore float32
	found := false
	for _, ew := range mWeights {
		for _, posting := range graph.Postings[ew.ID] {
			d := posting.ID
			if d == m || seen[d] {
				continue
			}
			var wd float32
			for _, de := range graph.TurnWeights(d) {
				if de.ID == ew.ID {
					wd = de.Count
					break
				}
			}
			s := ew.Count
			if wd < s {
				s = wd
			}
			if s > 0 && (!found || s > bestScore) {
				bestTurn, bestScore, found = d, s, true
			}
		}
	}
	return bestTurn, found
}

// localNeighbors returns the prev/next turn in-session; short or anaphoric
// turns get the full local span.
func localNeighbors(m uint32, turns []Turn, cfg *Config) []uint32 {
	t := &turns[m]
	needsSpan := len(t.Text) < 48 || startsAnaphoric(t.Text)
	radius := int64(1)
	if needsSpan {
		radius = int64(cfg.LocalSpan)
	}
	var out []uint32
	for delta := -radius; delta <= radius; delta++ {
		idx := int64(m) + delta
		if delta == 0 || idx < 0 || idx >= int64(len(turns)) {
			continue
		}
		if turns[idx].SessionID == t.SessionID {
			out = append(out, uint32(idx))
		}
	}
	return out
}

func startsAnaphoric(text string) bool {
	first := ""
	if fields := strings.Fields(text); len(fields) > 0 {
		first = strings.ToLower(fields[0])
	}
	switch first {
	case "he", "she", "they", "it", "that", "this", "those", "these", "yes", "no", "yeah", "same":
		return true
	}
	return false
}
