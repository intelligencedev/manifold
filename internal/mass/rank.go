package mass

import (
	"context"
	"math"
	"sort"
)

// PairResult is one pairwise judgment between two collected runs.
type PairResult struct {
	LeftRun  string
	RightRun string
	Pref     Preference // WinnerA: left, WinnerB: right, WinnerTie: tie
}

// RankRoundRobin judges every unordered pair of runs once and returns the
// pair outcomes. This is the paper's self-ranking sweep.
func RankRoundRobin(ctx context.Context, evaluator Evaluator, task Task, runs []RunRecord) ([]PairResult, error) {
	var results []PairResult
	for i := 0; i < len(runs); i++ {
		for j := i + 1; j < len(runs); j++ {
			pref, err := evaluator.Compare(comparisonContext(ctx, runs[i].ID, runs[j].ID, "round_robin"), task, runs[i].Workspace, runs[j].Workspace)
			if err != nil {
				return results, err
			}
			results = append(results, PairResult{LeftRun: runs[i].ID, RightRun: runs[j].ID, Pref: pref})
		}
	}
	return results, nil
}

// BradleyTerry fits per-run strength scores with the standard
// minorize-maximize iteration. Ties count half a win for each side. Scores are
// normalized to sum to 1 and are deterministic for a fixed preference graph.
func BradleyTerry(runIDs []string, pairs []PairResult) map[string]float64 {
	n := len(runIDs)
	if n == 0 {
		return map[string]float64{}
	}
	index := make(map[string]int, n)
	for i, id := range runIDs {
		index[id] = i
	}
	wins := make([]float64, n)
	games := make([][]float64, n)
	for i := range games {
		games[i] = make([]float64, n)
	}
	for _, pair := range pairs {
		li, lok := index[pair.LeftRun]
		ri, rok := index[pair.RightRun]
		if !lok || !rok || li == ri {
			continue
		}
		games[li][ri]++
		games[ri][li]++
		switch pair.Pref.Winner {
		case WinnerA:
			wins[li]++
		case WinnerB:
			wins[ri]++
		default:
			wins[li] += 0.5
			wins[ri] += 0.5
		}
	}

	p := make([]float64, n)
	for i := range p {
		p[i] = 1.0 / float64(n)
	}
	for iter := 0; iter < 500; iter++ {
		next := make([]float64, n)
		for i := 0; i < n; i++ {
			denom := 0.0
			for j := 0; j < n; j++ {
				if i == j || games[i][j] == 0 {
					continue
				}
				denom += games[i][j] / (p[i] + p[j])
			}
			if denom == 0 {
				next[i] = p[i]
				continue
			}
			next[i] = wins[i] / denom
		}
		total := 0.0
		for _, v := range next {
			total += v
		}
		if total == 0 {
			return map[string]float64{}
		}
		delta := 0.0
		for i := range next {
			next[i] /= total
			delta = math.Max(delta, math.Abs(next[i]-p[i]))
		}
		p = next
		if delta < 1e-12 {
			break
		}
	}

	scores := make(map[string]float64, n)
	for id, i := range index {
		scores[id] = p[i]
	}
	return scores
}

// RankCollect judges the collected runs round-robin, fits Bradley-Terry
// scores, and stamps score/rank back onto the records. Ranking is deterministic:
// ties on score break by run ID.
func RankCollect(ctx context.Context, evaluator Evaluator, task Task, runs []RunRecord) ([]PairResult, error) {
	pairs, err := RankRoundRobin(ctx, evaluator, task, runs)
	if err != nil {
		return pairs, err
	}
	ids := make([]string, 0, len(runs))
	for _, run := range runs {
		ids = append(ids, run.ID)
	}
	scores := BradleyTerry(ids, pairs)
	for i := range runs {
		runs[i].Score = scores[runs[i].ID]
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if runs[i].Score != runs[j].Score {
			return runs[i].Score > runs[j].Score
		}
		return runs[i].ID < runs[j].ID
	})
	for i := range runs {
		runs[i].Rank = i + 1
	}
	return pairs, nil
}

// ScoreOrder returns run IDs sorted by Bradley-Terry score descending, with a
// stable tie-break by ID.
func ScoreOrder(scores map[string]float64) []string {
	ids := make([]string, 0, len(scores))
	for id := range scores {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if scores[ids[i]] != scores[ids[j]] {
			return scores[ids[i]] > scores[ids[j]]
		}
		return ids[i] < ids[j]
	})
	return ids
}
