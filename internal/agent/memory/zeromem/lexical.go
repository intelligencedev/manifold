package zeromem

import (
	"math"
	"strings"
)

const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

// BM25 is a lexical index over turns. Lexical signals identify exact names,
// dates, numbers, titles, and phrases where dense similarity is weak.
type BM25 struct {
	termIDs map[string]uint32
	// postings maps term -> [(doc, tf)].
	postings [][]entityTurn
	docLen   []float32
	totalLen float32
}

// NewBM25 returns an empty index.
func NewBM25() *BM25 {
	return &BM25{termIDs: map[string]uint32{}}
}

// AddDoc appends a tokenized document.
func (b *BM25) AddDoc(tokens []string) {
	doc := uint32(len(b.docLen))
	tf := map[uint32]float32{}
	for _, t := range tokens {
		id, ok := b.termIDs[t]
		if !ok {
			id = uint32(len(b.postings))
			b.termIDs[t] = id
			b.postings = append(b.postings, nil)
		}
		tf[id]++
	}
	for id, f := range tf {
		b.postings[id] = append(b.postings[id], entityTurn{ID: doc, Count: f})
	}
	b.docLen = append(b.docLen, float32(len(tokens)))
	b.totalLen += float32(len(tokens))
}

// Scores returns sparse scores over all docs matching at least one query term.
func (b *BM25) Scores(queryTokens []string) map[uint32]float32 {
	n := float32(len(b.docLen))
	out := map[uint32]float32{}
	if n == 0 {
		return out
	}
	avgdl := b.totalLen / n
	for _, t := range queryTokens {
		id, ok := b.termIDs[t]
		if !ok {
			continue
		}
		posting := b.postings[id]
		df := float32(len(posting))
		idf := float32(math.Log(float64((n-df+0.5)/(df+0.5) + 1.0)))
		for _, p := range posting {
			dl := b.docLen[p.ID]
			s := idf * (p.Count * (bm25K1 + 1)) / (p.Count + bm25K1*(1-bm25B+bm25B*dl/avgdl))
			out[p.ID] += s
		}
	}
	return out
}

// phraseMatches counts query phrases (names, dates, numbers, quotes) appearing
// verbatim in text, case-insensitively.
func phraseMatches(phrases []string, text string) int {
	lower := strings.ToLower(text)
	count := 0
	for _, p := range phrases {
		if p != "" && strings.Contains(lower, p) {
			count++
		}
	}
	return count
}
