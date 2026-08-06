package zeromem

import (
	"sort"
	"strings"
)

// calibrateEvidence implements paper eq 15: Filter enforces hard provenance
// and boundary constraints, Rank orders the admissible evidence by structural
// compatibility without altering its content. Supports stay attached to
// surviving mains, one bridge and the nearest neighbor each, total budget
// 2*TopK.
func calibrateEvidence(selected []Selected, turns []Turn, profile *QueryProfile, sessionOrder []string, cfg *Config) []Selected {
	admissible := make([]Selected, 0, len(selected))
	for _, s := range selected {
		if !violatesBoundary(&turns[s.Turn], profile, sessionOrder) {
			admissible = append(admissible, s)
		}
	}

	superseded := supersededMains(admissible, turns, profile)

	mains := make([]Selected, 0, len(admissible))
	for _, s := range admissible {
		if s.Role == RoleMain && !superseded[s.Turn] {
			mains = append(mains, s)
		}
	}
	sort.Slice(mains, func(a, b int) bool {
		if mains[a].Score != mains[b].Score {
			return mains[a].Score > mains[b].Score
		}
		return mains[a].Turn < mains[b].Turn
	})
	if len(mains) > cfg.TopK {
		mains = mains[:cfg.TopK]
	}

	mainIDs := map[uint32]bool{}
	for _, m := range mains {
		mainIDs[m.Turn] = true
	}
	out := make([]Selected, 0, 2*cfg.TopK)
	for _, m := range mains {
		out = append(out, m)
		var supports []Selected
		for _, s := range admissible {
			if s.Role != RoleMain && s.Anchor == m.Turn && !mainIDs[s.Turn] {
				supports = append(supports, s)
			}
		}
		anchor := m.Turn
		sort.Slice(supports, func(a, b int) bool {
			ra, rb := roleRank(supports[a].Role), roleRank(supports[b].Role)
			if ra != rb {
				return ra < rb
			}
			return turnDistance(supports[a].Turn, anchor) < turnDistance(supports[b].Turn, anchor)
		})
		taken := 0
		for _, s := range supports {
			if taken >= 2 || len(out) >= 2*cfg.TopK {
				break
			}
			dup := false
			for _, x := range out {
				if x.Turn == s.Turn {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, s)
				taken++
			}
		}
	}
	return out
}

func roleRank(r EvidenceRole) int {
	switch r {
	case RoleMain:
		return 0
	case RoleGraphBridge:
		return 1
	default:
		return 2
	}
}

func turnDistance(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

func violatesBoundary(turn *Turn, profile *QueryProfile, sessionOrder []string) bool {
	if profile.Boundary == nil {
		return false
	}
	pos := -1
	for i, s := range sessionOrder {
		if s == turn.SessionID {
			pos = i
			break
		}
	}
	if pos < 0 {
		return true
	}
	switch profile.Boundary.Kind {
	case BoundarySessionOrdinal:
		return pos != profile.Boundary.Ordinal
	case BoundaryLastSession:
		return pos+1 != len(sessionOrder)
	}
	return false
}

// supersededMains drops mains whose date/number value conflicts with a
// later-session main when the query prefers the latest state. This is the
// deterministic conflicting-evidence discard of the calibration stage.
func supersededMains(selected []Selected, turns []Turn, profile *QueryProfile) map[uint32]bool {
	out := map[uint32]bool{}
	if profile.AnswerType != AnswerTime && profile.AnswerType != AnswerNumber {
		return out
	}
	if profile.Temporal.Prefer != RecencyLatest {
		return out
	}
	kind := EntityNumber
	if profile.AnswerType == AnswerTime {
		kind = EntityDate
	}
	type valued struct {
		turn   uint32
		ts     int64
		values map[string]bool
	}
	var all []valued
	var ner HeuristicNER
	for _, s := range selected {
		if s.Role != RoleMain {
			continue
		}
		t := &turns[s.Turn]
		values := map[string]bool{}
		for _, e := range ner.Extract(t.Text) {
			if e.Kind == kind {
				values[e.Canon] = true
			}
		}
		if len(values) > 0 {
			all = append(all, valued{s.Turn, t.TS, values})
		}
	}
	for _, v := range all {
		for _, v2 := range all {
			if v2.turn != v.turn && v2.ts > v.ts && disjoint(v.values, v2.values) {
				out[v.turn] = true
				break
			}
		}
	}
	return out
}

func disjoint(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return false
		}
	}
	return true
}

// CalibratedAnswer is the outcome of post-reader answer calibration.
type CalibratedAnswer struct {
	Answer     string
	Changed    bool
	Supported  bool
	Candidates []string
}

// CalibrateAnswer implements paper eq 16: replace an unsupported scalar answer
// only when the evidence has exactly one type-compatible candidate; prune list
// items absent from evidence; otherwise retain the reader's answer.
func CalibrateAnswer(answer string, profile *QueryProfile, evidenceTexts []string) CalibratedAnswer {
	evidenceLower := make([]string, len(evidenceTexts))
	for i, t := range evidenceTexts {
		evidenceLower[i] = strings.ToLower(t)
	}
	subjects := map[string]bool{}
	for _, s := range profile.Subjects {
		subjects[s] = true
	}
	var candidates []string
	for _, c := range typedCandidates(profile.AnswerType, evidenceTexts) {
		if !subjects[c] {
			candidates = append(candidates, c)
		}
	}
	answerLower := strings.ToLower(answer)

	supported := false
	for _, c := range candidates {
		if strings.Contains(answerLower, c) {
			supported = true
			break
		}
	}
	if !supported {
		a := strings.TrimSuffix(strings.TrimSpace(answerLower), ".")
		if a != "" {
			for _, t := range evidenceLower {
				if strings.Contains(t, a) {
					supported = true
					break
				}
			}
		}
	}

	if profile.AnswerType == AnswerList {
		items := splitListItems(answer)
		var kept []string
		for _, item := range items {
			il := strings.ToLower(item)
			for _, t := range evidenceLower {
				if strings.Contains(t, il) {
					kept = append(kept, item)
					break
				}
			}
		}
		if len(kept) > 0 && len(kept) < len(items) {
			return CalibratedAnswer{Answer: strings.Join(kept, ", "), Changed: true, Supported: true, Candidates: candidates}
		}
		return CalibratedAnswer{Answer: answer, Supported: supported, Candidates: candidates}
	}

	if !supported && len(candidates) == 1 && scalarType(profile.AnswerType) {
		return CalibratedAnswer{Answer: candidates[0], Changed: true, Supported: true, Candidates: candidates}
	}
	return CalibratedAnswer{Answer: answer, Supported: supported, Candidates: candidates}
}

func splitListItems(answer string) []string {
	raw := strings.FieldsFunc(answer, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	})
	var out []string
	for _, s := range raw {
		s = strings.TrimSpace(s)
		s = strings.TrimSpace(strings.TrimPrefix(s, "and "))
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func scalarType(t AnswerType) bool {
	switch t {
	case AnswerTime, AnswerNumber, AnswerPerson, AnswerPlace, AnswerEntity:
		return true
	}
	return false
}

func typedCandidates(answerType AnswerType, evidenceTexts []string) []string {
	var want []EntityKind
	switch answerType {
	case AnswerTime:
		want = []EntityKind{EntityDate}
	case AnswerNumber:
		want = []EntityKind{EntityNumber}
	case AnswerPerson, AnswerPlace, AnswerEntity:
		want = []EntityKind{EntityNamed}
	case AnswerList:
		want = []EntityKind{EntityNamed, EntityNumber, EntityDate}
	default:
		return nil
	}
	seen := map[string]bool{}
	var ner HeuristicNER
	for _, text := range evidenceTexts {
		for _, e := range ner.Extract(text) {
			for _, k := range want {
				if e.Kind == k {
					seen[e.Canon] = true
					break
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}
