package zeromem

import "sort"

// hierViewInput carries the read-only state for the hierarchical view (paper
// eq 11): coarse-to-fine retrieval from episodes to windows to turns.
type hierViewInput struct {
	hier     *Hierarchy
	graph    *EntityGraph
	turns    []Turn
	turnVecs [][]float32
	queryVec []float32
	bm25     *BM25
	profile  *QueryProfile
	// sessionOrder lists session ids in first-seen order, for boundary checks.
	sessionOrder []string
}

// hierRetrieve returns sparse turn scores from the hierarchical view.
func hierRetrieve(input *hierViewInput, cfg *Config) map[uint32]float32 {
	out := map[uint32]float32{}
	if len(input.turns) == 0 {
		return out
	}
	bm25Scores := input.bm25.Scores(input.profile.Keywords)
	var bm25Max float32 = 1e-6
	for _, s := range bm25Scores {
		if s > bm25Max {
			bm25Max = s
		}
	}
	base := func(turn uint32) float32 {
		dense := cosine(input.queryVec, input.turnVecs[turn])
		if dense < 0 {
			dense = 0
		}
		lex := bm25Scores[turn] / bm25Max
		return 0.5*dense + 0.5*lex
	}

	// Episode beam.
	type scored struct {
		id    uint32
		score float32
	}
	episodeScores := make([]scored, 0, len(input.hier.Episodes))
	for i, ep := range input.hier.Episodes {
		var best, sum, n float32
		for t := ep.Start; t <= ep.End; t++ {
			s := base(t)
			if s > best {
				best = s
			}
			sum += s
			n++
		}
		if n == 0 {
			n = 1
		}
		episodeScores = append(episodeScores, scored{uint32(i), best + 0.1*sum/n})
	}
	sort.Slice(episodeScores, func(a, b int) bool { return episodeScores[a].score > episodeScores[b].score })
	if len(episodeScores) > cfg.EpisodeBeam {
		episodeScores = episodeScores[:cfg.EpisodeBeam]
	}

	// Window beam within surviving episodes.
	var windowScores []scored
	for _, ep := range episodeScores {
		for _, ww := range input.hier.WindowsOfEpisode(ep.id) {
			centroid := append([]float32(nil), ww.Window.Centroid...)
			l2Normalize(centroid)
			dense := cosine(input.queryVec, centroid)
			if dense < 0 {
				dense = 0
			}
			var bestTurn float32
			for t := ww.Window.Start; t <= ww.Window.End; t++ {
				if s := base(t); s > bestTurn {
					bestTurn = s
				}
			}
			windowScores = append(windowScores, scored{ww.ID, 0.4*dense + 0.6*bestTurn})
		}
	}
	sort.Slice(windowScores, func(a, b int) bool { return windowScores[a].score > windowScores[b].score })
	if len(windowScores) > cfg.WindowBeam {
		windowScores = windowScores[:cfg.WindowBeam]
	}

	// Turn scoring with structural compatibility against the query profile.
	for _, ws := range windowScores {
		w := &input.hier.Windows[ws.id]
		for t := w.Start; t <= w.End; t++ {
			s := base(t) * (1 + compatibility(input, t))
			if s > 0 {
				out[t] = s
			}
		}
	}
	return out
}

// compatibility is the bonus term for the (1 + bonus) multiplier: subject,
// temporal, boundary, answer-type, and phrase signals refine the semantic
// ranking rather than acting as independent evidence. Boundary mismatch goes
// strongly negative.
func compatibility(input *hierViewInput, turn uint32) float32 {
	t := &input.turns[turn]
	p := input.profile
	var bonus float32

	if len(p.Subjects) > 0 {
		ents := input.graph.TurnEntities[turn]
		hits := 0
		for _, s := range p.Subjects {
			id, ok := input.graph.EntityID(s)
			if !ok {
				continue
			}
			for _, et := range ents {
				if et.ID == id {
					hits++
					break
				}
			}
		}
		bonus += 0.25 * float32(hits) / float32(len(p.Subjects))
	}
	if len(p.Temporal.Ranges) > 0 {
		for _, r := range p.Temporal.Ranges {
			if t.TS >= r[0] && t.TS <= r[1] {
				bonus += 0.3
				break
			}
		}
	}
	if p.Boundary != nil {
		sessionPos := -1
		for i, s := range input.sessionOrder {
			if s == t.SessionID {
				sessionPos = i
				break
			}
		}
		matches := false
		if sessionPos >= 0 {
			switch p.Boundary.Kind {
			case BoundarySessionOrdinal:
				matches = sessionPos == p.Boundary.Ordinal
			case BoundaryLastSession:
				matches = sessionPos+1 == len(input.sessionOrder)
			}
		}
		if matches {
			bonus += 0.3
		} else {
			bonus -= 0.9
		}
	}
	typeHit := false
	switch p.AnswerType {
	case AnswerTime:
		typeHit = hasKind(input, turn, EntityDate)
	case AnswerNumber:
		typeHit = hasKind(input, turn, EntityNumber)
	case AnswerPerson, AnswerEntity, AnswerPlace:
		typeHit = hasKind(input, turn, EntityNamed)
	}
	if typeHit {
		bonus += 0.15
	}
	matches := phraseMatches(p.Phrases, t.Text)
	if matches > 3 {
		matches = 3
	}
	bonus += 0.1 * float32(matches)
	return bonus
}

func hasKind(input *hierViewInput, turn uint32, kind EntityKind) bool {
	for _, et := range input.graph.TurnEntities[turn] {
		if input.graph.Entities[et.ID].Kind == kind {
			return true
		}
	}
	return false
}
