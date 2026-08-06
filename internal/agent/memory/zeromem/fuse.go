package zeromem

import "sort"

// scoredTurn is a fused candidate.
type scoredTurn struct {
	Turn  uint32
	Score float32
}

// minMaxNormalize implements paper eq 12: per-view min-max over the view's own
// candidates; a single candidate normalizes to 1.
func minMaxNormalize(scores map[uint32]float32) map[uint32]float32 {
	out := make(map[uint32]float32, len(scores))
	if len(scores) == 0 {
		return out
	}
	first := true
	var min, max float32
	for _, s := range scores {
		if first {
			min, max = s, s
			first = false
			continue
		}
		if s < min {
			min = s
		}
		if s > max {
			max = s
		}
	}
	for d, s := range scores {
		if max > min {
			out[d] = (s - min) / (max - min)
		} else {
			out[d] = 1
		}
	}
	return out
}

// fuse implements paper eq 13: candidates absent from a view score 0 there;
// the normalized rankings combine under the routing weights. Returns fused
// candidates sorted descending, truncated to keep.
func fuse(graph, hier map[uint32]float32, graphWeight, hierWeight float32, keep int) []scoredTurn {
	g := minMaxNormalize(graph)
	h := minMaxNormalize(hier)
	fused := make(map[uint32]float32, len(g)+len(h))
	for d, s := range g {
		fused[d] += graphWeight * s
	}
	for d, s := range h {
		fused[d] += hierWeight * s
	}
	out := make([]scoredTurn, 0, len(fused))
	for d, s := range fused {
		out = append(out, scoredTurn{Turn: d, Score: s})
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Score != out[b].Score {
			return out[a].Score > out[b].Score
		}
		return out[a].Turn < out[b].Turn
	})
	if len(out) > keep {
		out = out[:keep]
	}
	return out
}
