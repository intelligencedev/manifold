package zeromem

// graphViewInput carries the read-only state for the graph view (paper eq
// 8-10): entity alignment, activation propagation, personalized PageRank,
// exact-match refinement.
type graphViewInput struct {
	graph      *EntityGraph
	turns      []Turn
	turnVecs   [][]float32
	entityVecs [][]float32
	queryVec   []float32
	// subjectVecs maps unmatched query subjects to their own dense vectors so
	// eq 8 aligns each subject rather than the whole query.
	subjectVecs map[string][]float32
	profile     *QueryProfile
}

// graphRetrieve returns sparse turn scores from the graph view.
func graphRetrieve(input *graphViewInput, cfg *Config) map[uint32]float32 {
	if len(input.turns) == 0 {
		return map[uint32]float32{}
	}
	activations := seedAndPropagate(input, cfg)
	pi := personalizedPageRank(input, activations, cfg)

	scores := make(map[uint32]float32)
	for turn, score := range pi {
		if score > 0 {
			boost := float32(phraseMatches(input.profile.Phrases, input.turns[turn].Text))
			scores[uint32(turn)] = score * (1 + 0.25*boost)
		}
	}
	return scores
}

// seedAndPropagate implements eq 8-9: seed from query entities, spread
// activation through query-relevant co-occurrence.
func seedAndPropagate(input *graphViewInput, cfg *Config) map[uint32]float32 {
	g := input.graph
	act := map[uint32]float32{}

	for _, subject := range input.profile.Subjects {
		if id, ok := g.EntityID(subject); ok {
			act[id] = 1
		}
	}
	for _, phrase := range input.profile.Phrases {
		if id, ok := g.EntityID(phrase); ok {
			act[id] = 1
		}
	}
	// No exact match: dense alignment of each subject against observed
	// entities (eq 8), gated by the alignment threshold.
	if len(act) == 0 && !g.IsEmpty() {
		for _, subject := range input.profile.Subjects {
			subVec, ok := input.subjectVecs[subject]
			if !ok || len(subVec) == 0 {
				subVec = input.queryVec
			}
			var best int64 = -1
			bestSim := cfg.AlignThreshold
			for id, vec := range input.entityVecs {
				if sim := cosine(subVec, vec); sim > bestSim {
					best = int64(id)
					bestSim = sim
				}
			}
			if best >= 0 {
				act[uint32(best)] = bestSim
			}
		}
	}
	if len(act) == 0 {
		return act
	}

	// sim(q, z) per turn, shared across propagation steps.
	turnSim := make([]float32, len(input.turnVecs))
	for i, v := range input.turnVecs {
		if s := cosine(input.queryVec, v); s > 0 {
			turnSim[i] = s
		}
	}

	for step := 0; step < cfg.PropagationSteps; step++ {
		next := make(map[uint32]float32, len(act))
		for e, w := range act {
			next[e] = w
		}
		for e, weight := range act {
			for _, posting := range g.Postings[e] {
				sim := turnSim[posting.ID]
				if sim <= 0 {
					continue
				}
				for _, te := range g.TurnEntities[posting.ID] {
					if te.ID != e {
						next[te.ID] += weight * sim
					}
				}
			}
		}
		var max float32
		for _, v := range next {
			if v > max {
				max = v
			}
		}
		if max > 0 {
			for k := range next {
				next[k] /= max
			}
		}
		act = next
	}
	return act
}

// personalizedPageRank implements eq 10 over the bipartite entity-turn graph
// plus in-session turn adjacency. Node order: entities then turns. Returns
// turn-node mass.
func personalizedPageRank(input *graphViewInput, activations map[uint32]float32, cfg *Config) []float32 {
	g := input.graph
	ne := g.Len()
	nt := len(input.turns)
	n := ne + nt

	// Reset distribution: entity activations plus dense context priors, half
	// mass each when both are present.
	reset := make([]float32, n)
	var actTotal float32
	for _, a := range activations {
		actTotal += a
	}
	priors := make([]float32, nt)
	var priorTotal float32
	for i, v := range input.turnVecs {
		if s := cosine(input.queryVec, v); s > 0 {
			priors[i] = s
			priorTotal += s
		}
	}
	if actTotal == 0 && priorTotal == 0 {
		return make([]float32, nt)
	}
	var actMass, priorMass float32
	switch {
	case actTotal > 0 && priorTotal > 0:
		actMass, priorMass = 0.5, 0.5
	case actTotal > 0:
		actMass = 1
	default:
		priorMass = 1
	}
	for e, a := range activations {
		reset[e] = actMass * a / actTotal
	}
	for t, p := range priors {
		if p > 0 {
			reset[ne+t] += priorMass * p / priorTotal
		}
	}

	pi := append([]float32(nil), reset...)
	next := make([]float32, n)
	for iter := 0; iter < cfg.PPRIters; iter++ {
		for i := range next {
			next[i] = (1 - cfg.Gamma) * reset[i]
		}
		for e := 0; e < ne; e++ {
			mass := pi[e]
			if mass <= 0 {
				continue
			}
			out := g.EntityWeights(uint32(e))
			if len(out) == 0 {
				next[e] += cfg.Gamma * mass
				continue
			}
			for _, tw := range out {
				next[ne+int(tw.ID)] += cfg.Gamma * mass * tw.Count
			}
		}
		for t := 0; t < nt; t++ {
			mass := pi[ne+t]
			if mass <= 0 {
				continue
			}
			ents := g.TurnWeights(uint32(t))
			neighbors := adjacentTurns(t, nt, input.turns)
			var entityShare float32
			if len(ents) > 0 {
				entityShare = 0.8
			}
			var adjShare float32
			if len(neighbors) > 0 {
				adjShare = 1 - entityShare
			}
			if len(ents) == 0 && len(neighbors) == 0 {
				next[ne+t] += cfg.Gamma * mass
				continue
			}
			for _, ew := range ents {
				next[ew.ID] += cfg.Gamma * mass * entityShare * ew.Count
			}
			if len(neighbors) > 0 {
				per := adjShare / float32(len(neighbors))
				for _, nb := range neighbors {
					next[ne+nb] += cfg.Gamma * mass * per
				}
			}
		}
		var delta float32
		for i := range pi {
			d := pi[i] - next[i]
			if d < 0 {
				d = -d
			}
			delta += d
		}
		pi, next = next, pi
		if delta < 1e-7 {
			break
		}
	}
	return append([]float32(nil), pi[ne:]...)
}

// adjacentTurns returns the in-session previous/next turn indices.
func adjacentTurns(t, nt int, turns []Turn) []int {
	out := make([]int, 0, 2)
	if t > 0 && turns[t-1].SessionID == turns[t].SessionID {
		out = append(out, t-1)
	}
	if t+1 < nt && turns[t+1].SessionID == turns[t].SessionID {
		out = append(out, t+1)
	}
	return out
}
