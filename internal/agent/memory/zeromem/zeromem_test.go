package zeromem

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"manifold/internal/judgment"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeJudgmentEvaluator struct {
	called int
	err    error
}

type blockingSemanticSelector struct {
	started chan struct{}
	release chan struct{}
}

type supportJudgmentEvaluator struct{}

type missingConfidenceEvaluator struct{}

func (supportJudgmentEvaluator) Evaluate(context.Context, any, map[string]judgment.Question) (judgment.Response, error) {
	return judgment.Response{
		Model: "test",
		Answers: map[string]judgment.Answer{
			"support": {Type: judgment.QuestionChoice, Choice: "supported", Confidence: 0.9, HasConfidence: true},
		},
	}, nil
}

func (missingConfidenceEvaluator) Evaluate(_ context.Context, _ any, questions map[string]judgment.Question) (judgment.Response, error) {
	answers := make(map[string]judgment.Answer, len(questions))
	for name, question := range questions {
		switch question.Type {
		case judgment.QuestionScore:
			answers[name] = judgment.Answer{Type: judgment.QuestionScore, Score: 3}
		case judgment.QuestionChoice:
			answers[name] = judgment.Answer{Type: judgment.QuestionChoice, Choice: "explicit_correction"}
		case judgment.QuestionNoul:
			answers[name] = judgment.Answer{Type: judgment.QuestionNoul, Noul: 0.9}
		}
	}
	return judgment.Response{Model: "test", Answers: answers}, nil
}

func (s *blockingSemanticSelector) Select(_ context.Context, _ string, _ QueryProfile, candidates []SemanticCandidate, _ int) (SemanticSelection, error) {
	close(s.started)
	<-s.release
	selected := make([]Selected, 0, len(candidates))
	for _, candidate := range candidates {
		selected = append(selected, Selected{Turn: candidate.ID, Score: candidate.DeterministicScore, Role: candidate.Role, Anchor: candidate.Anchor})
	}
	return SemanticSelection{Selected: selected, CandidateCount: len(candidates), Applied: true}, nil
}

func (f *fakeJudgmentEvaluator) Evaluate(_ context.Context, _ any, questions map[string]judgment.Question) (judgment.Response, error) {
	f.called++
	if f.err != nil {
		return judgment.Response{}, f.err
	}
	answers := make(map[string]judgment.Answer, len(questions))
	for name, question := range questions {
		switch question.Type {
		case judgment.QuestionNoul:
			answers[name] = judgment.Answer{Type: judgment.QuestionNoul, Noul: 0.95}
		case judgment.QuestionScore:
			answers[name] = judgment.Answer{Type: judgment.QuestionScore, Score: 3, Confidence: 0.95, HasConfidence: true}
		case judgment.QuestionChoice:
			answers[name] = judgment.Answer{Type: judgment.QuestionChoice, Choice: "explicit_correction", Confidence: 0.95, HasConfidence: true}
		}
	}
	return judgment.Response{Model: "test", Answers: answers}, nil
}

func TestJevSelectorReranksAndSuppressesExplicitCorrection(t *testing.T) {
	t.Parallel()
	evaluator := &fakeJudgmentEvaluator{}
	selector := NewJevSelector(evaluator, SemanticConfig{Mode: "active", CandidateLimit: 4, MaxPairs: 1})
	profile := BuildProfile("What is the current rent?", HeuristicNER{})
	selection, err := selector.Select(context.Background(), "What is the current rent?", profile, []SemanticCandidate{
		{ID: 1, Role: RoleMain, Text: "My rent is $1200.", TS: 10, DeterministicScore: 0.9},
		{ID: 2, Role: RoleMain, Text: "Correction: my rent is $1450.", TS: 20, DeterministicScore: 0.8},
	}, 1)
	require.NoError(t, err)
	require.Equal(t, 1, evaluator.called)
	require.True(t, selection.Applied)
	require.True(t, selection.Suppressed[1])
	require.Len(t, selection.Selected, 1)
	require.Equal(t, uint32(2), selection.Selected[0].Turn)
}

func TestJevSelectorDoesNotTreatMissingConfidenceAsCorrectionProof(t *testing.T) {
	t.Parallel()
	selector := NewJevSelector(missingConfidenceEvaluator{}, SemanticConfig{Mode: "active", MaxPairs: 1})
	selection, err := selector.Select(context.Background(), "What is my current rent?", QueryProfile{}, []SemanticCandidate{
		{ID: 1, Role: RoleMain, Text: "My rent is $1200.", TS: 10, DeterministicScore: 0.9},
		{ID: 2, Role: RoleMain, Text: "Correction: my rent is $1450.", TS: 20, DeterministicScore: 0.8},
	}, 1)
	require.NoError(t, err)
	require.True(t, selection.Applied)
	require.Empty(t, selection.Suppressed)
}

func TestJevProfilerAppliesTypedQueryMetadata(t *testing.T) {
	t.Parallel()
	evaluator := &fakeJudgmentEvaluator{}
	selector := NewJevSelector(evaluator, SemanticConfig{Mode: "active"})
	base := BuildProfile("How many times did I visit the park?", HeuristicNER{})
	profile, diagnostics, err := selector.Profile(context.Background(), "How many times did I visit the park?", base)
	require.NoError(t, err)
	require.True(t, diagnostics.Applied)
	require.True(t, profile.Aggregation)
}

func TestJevSelectorVerifiesAnswerWithoutRewritingIt(t *testing.T) {
	t.Parallel()
	selector := NewJevSelector(supportJudgmentEvaluator{}, SemanticConfig{Mode: "active"})
	verification, err := selector.VerifyAnswer(context.Background(), "Where do I live?", "Jersey City", []string{"I moved to Jersey City."})
	require.NoError(t, err)
	require.Equal(t, "supported", verification.Status)
	require.True(t, verification.HasConfidence)
}

func TestJevSelectorPreservesBaselineOnEvaluationFailure(t *testing.T) {
	t.Parallel()
	evaluator := &fakeJudgmentEvaluator{err: fmt.Errorf("unavailable")}
	selector := NewJevSelector(evaluator, SemanticConfig{Mode: "active"})
	selection, err := selector.Select(context.Background(), "query", QueryProfile{}, []SemanticCandidate{{ID: 1, Role: RoleMain, Text: "text", DeterministicScore: 1}}, 1)
	require.Error(t, err)
	require.False(t, selection.Applied)
	require.Equal(t, "evaluation_error", selection.FallbackReason)
}

func TestQueryReleasesIndexLockBeforeSemanticSelection(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	cfg.Semantic.Mode = "active"
	ix := NewIndex(cfg, NewHashEmbedder(), nil)
	require.NoError(t, ix.IngestTurn(context.Background(), "m1", "s1", "user", "Carrie moved to Jersey City.", 1))
	selector := &blockingSemanticSelector{started: make(chan struct{}), release: make(chan struct{})}
	ix.SetSemanticSelector(selector)

	type queryOutcome struct {
		result QueryResult
		err    error
	}
	queryDone := make(chan queryOutcome, 1)
	go func() {
		result, err := ix.Query(context.Background(), "Where did Carrie move?", 0)
		queryDone <- queryOutcome{result: result, err: err}
	}()
	select {
	case <-selector.started:
	case <-time.After(time.Second):
		t.Fatal("semantic selector was not called")
	}
	ingestDone := make(chan error, 1)
	go func() {
		ingestDone <- ix.IngestTurn(context.Background(), "m2", "s1", "user", "She moved last week.", 2)
	}()
	select {
	case err := <-ingestDone:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("ingestion remained blocked during semantic selection")
	}
	close(selector.release)
	outcome := <-queryDone
	require.NoError(t, outcome.err)
	require.False(t, outcome.result.SnapshotFresh)
	require.NotZero(t, outcome.result.SnapshotRevision)
}

func TestIndexQueryResolvesEvidenceAgainstItsOwnViewWhenTurnsAreRemoved(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	cfg.Semantic.Mode = "active"
	ix := NewIndex(cfg, NewHashEmbedder(), nil)
	for i := range 30 {
		session := "sess-a"
		if i >= 25 {
			session = "sess-b"
		}
		require.NoError(t, ix.IngestTurn(context.Background(), fmt.Sprintf("m%d", i), session, "user", fmt.Sprintf("Carrie visited museum number %d in Jersey City.", i), int64(i)))
	}
	selector := &blockingSemanticSelector{started: make(chan struct{}), release: make(chan struct{})}
	ix.SetSemanticSelector(selector)

	type queryOutcome struct {
		result QueryResult
		err    error
	}
	queryDone := make(chan queryOutcome, 1)
	go func() {
		result, err := ix.Query(context.Background(), "Which museum did Carrie visit?", 0)
		queryDone <- queryOutcome{result: result, err: err}
	}()
	select {
	case <-selector.started:
	case <-time.After(time.Second):
		t.Fatal("semantic selector was not called")
	}
	// Deleting a session rebuilds the index and renumbers the surviving
	// turns while the query is between its two read locks.
	removeIDs := make(map[string]bool, 25)
	for i := range 25 {
		removeIDs[fmt.Sprintf("m%d", i)] = true
	}
	require.Equal(t, 25, ix.RemoveTurnIDs(removeIDs))
	close(selector.release)

	outcome := <-queryDone
	require.NoError(t, outcome.err)
	require.False(t, outcome.result.SnapshotFresh)
	require.NotEmpty(t, outcome.result.Evidence)
	for _, evidence := range outcome.result.Evidence {
		var n int
		_, err := fmt.Sscanf(evidence.TurnID, "m%d", &n)
		require.NoError(t, err)
		assert.Equal(t, fmt.Sprintf("Carrie visited museum number %d in Jersey City.", n), evidence.Text, "evidence %s resolved to another turn's text", evidence.TurnID)
	}
}

func TestQueryIntegratesSemanticProfileAndSelection(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	cfg.Semantic.Mode = "active"
	ix := NewIndex(cfg, NewHashEmbedder(), nil)
	require.NoError(t, ix.IngestTurn(context.Background(), "m1", "s1", "user", "Carrie moved to Jersey City.", 1))
	selector := NewJevSelector(&fakeJudgmentEvaluator{}, cfg.Semantic)
	ix.SetSemanticSelector(selector)
	ix.SetSemanticProfiler(selector)
	result, err := ix.Query(context.Background(), "Where did Carrie move?", 0)
	require.NoError(t, err)
	require.True(t, result.SemanticProfile.Applied)
	require.Greater(t, result.SemanticProfile.QuestionCount, 0)
	require.True(t, result.Semantic.Applied)
	require.Greater(t, result.Semantic.QuestionCount, 0)
}

func TestQueryWithExcludeSkipsHeldTurns(t *testing.T) {
	t.Parallel()
	ix := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	ctx := context.Background()
	for i := range 6 {
		require.NoError(t, ix.IngestTurn(ctx, fmt.Sprintf("old%d", i), "old", "user", fmt.Sprintf("Carrie visited museum number %d in Jersey City.", i), int64(i)))
	}
	for i := range 6 {
		require.NoError(t, ix.IngestTurn(ctx, fmt.Sprintf("live%d", i), "live", "user", fmt.Sprintf("Carrie toured museum number %d in Jersey City.", i), int64(100+i)))
	}
	const query = "Which museum did Carrie visit in Jersey City?"

	baseline, err := ix.Query(ctx, query, 0)
	require.NoError(t, err)
	require.Zero(t, baseline.ExcludedTurns)
	require.True(t, slices.ContainsFunc(baseline.Evidence, func(e Evidence) bool { return e.SessionID == "live" }), "fixture should retrieve live turns without exclusion")

	result, err := ix.QueryWith(ctx, query, QueryOptions{Exclude: func(turn *Turn) bool { return turn.SessionID == "live" }})
	require.NoError(t, err)
	require.NotEmpty(t, result.Evidence)
	assert.Positive(t, result.ExcludedTurns)
	for _, e := range result.Evidence {
		assert.Equal(t, "old", e.SessionID, "excluded turn %s returned as evidence", e.TurnID)
	}
	mains := func(res QueryResult) int {
		n := 0
		for _, e := range res.Evidence {
			if e.Role == RoleMain {
				n++
			}
		}
		return n
	}
	assert.Equal(t, mains(baseline), mains(result), "excluded mains should be replaced from the remaining turns")
}

func TestQueryReportsEmptyIndexSeparately(t *testing.T) {
	t.Parallel()
	ix := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	result, err := ix.Query(context.Background(), "Where do I live?", 0)
	require.NoError(t, err)
	require.Empty(t, result.Evidence)
	require.Equal(t, 0, result.IndexedTurns)
	require.Equal(t, "empty_index", result.Semantic.FallbackReason)
	require.True(t, result.SnapshotFresh)
}

func canons(t *testing.T, text string) []string {
	t.Helper()
	var out []string
	for _, e := range (HeuristicNER{}).Extract(text) {
		out = append(out, e.Canon)
	}
	return out
}

func TestTokenizeBasic(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []string{"carrie's", "dog", "lychee"}, tokenize("Carrie's dog, Lychee!"))
}

func TestSplitSentences(t *testing.T) {
	t.Parallel()
	assert.Equal(t,
		[]string{"I moved to Jersey City.", "It was hot!", "Really?"},
		splitSentences("I moved to Jersey City. It was hot! Really?"))
	assert.Equal(t, []string{"v2.5 shipped today"}, splitSentences("v2.5 shipped today"))
}

func TestNERExtractsMultiwordNames(t *testing.T) {
	t.Parallel()
	c := canons(t, "Yesterday I met Carrie Vu at the Word Bookstore.")
	assert.Contains(t, c, "carrie vu")
	assert.Contains(t, c, "word bookstore")
}

func TestNERExtractsDatesNotTheirDigits(t *testing.T) {
	t.Parallel()
	ents := (HeuristicNER{}).Extract("We moved on February 14, 2022 and paid $1200.")
	var dates, nums []Entity
	for _, e := range ents {
		switch e.Kind {
		case EntityDate:
			dates = append(dates, e)
		case EntityNumber:
			nums = append(nums, e)
		}
	}
	require.Len(t, dates, 1, "%v", ents)
	require.Len(t, nums, 1, "%v", ents)
	assert.Equal(t, "$1200", nums[0].Canon)
}

func TestNERSentenceStartStopwordNotEntity(t *testing.T) {
	t.Parallel()
	assert.NotContains(t, canons(t, "Yesterday was rough."), "yesterday")
}

func TestNERConnectorJoinsSpan(t *testing.T) {
	t.Parallel()
	assert.Contains(t, canons(t, "She works at the Museum of Modern Art now."), "museum of modern art")
}

func TestGraphWeightsNormalizePerTurn(t *testing.T) {
	t.Parallel()
	g := NewEntityGraph()
	ents := (HeuristicNER{}).Extract("Carrie met Carrie's friend Panat in Jersey City.")
	g.AddTurn(0, ents)
	w := g.TurnWeights(0)
	var total float32
	for _, et := range w {
		total += et.Count
	}
	assert.InDelta(t, 1.0, total, 1e-6)
	carrie, ok := g.EntityID("carrie")
	require.True(t, ok)
	panat, ok := g.EntityID("panat")
	require.True(t, ok)
	get := func(id uint32) float32 {
		for _, et := range w {
			if et.ID == id {
				return et.Count
			}
		}
		return 0
	}
	assert.Greater(t, get(carrie), get(panat))
}

func testHierCfg() Config {
	cfg := DefaultConfig()
	cfg.WindowSize = 2
	cfg.EpisodeGapSecs = 100
	return cfg
}

func TestHierarchyWindowsFillThenRoll(t *testing.T) {
	t.Parallel()
	var h Hierarchy
	cfg := testHierCfg()
	e := []float32{1, 0}
	for i := uint32(0); i < 4; i++ {
		h.PushTurn(i, "s1", 10+int64(i), e, &cfg)
	}
	assert.Len(t, h.Windows, 2)
	assert.Len(t, h.Episodes, 1)
	assert.Equal(t, []uint32{0, 0, 1, 1}, h.TurnWindow)
}

func TestHierarchySessionChangeAndGapSplitEpisodes(t *testing.T) {
	t.Parallel()
	var h Hierarchy
	cfg := testHierCfg()
	e := []float32{1, 0}
	h.PushTurn(0, "s1", 10, e, &cfg)
	h.PushTurn(1, "s1", 500, e, &cfg) // gap
	h.PushTurn(2, "s2", 501, e, &cfg) // session change
	require.Len(t, h.Episodes, 3)
	assert.Equal(t, "s2", h.Episodes[2].SessionID)
}

func TestBM25RareTermOutranksCommon(t *testing.T) {
	t.Parallel()
	idx := NewBM25()
	idx.AddDoc(tokenize("the cat sat on the mat"))
	idx.AddDoc(tokenize("the dog chased the zeppelin"))
	idx.AddDoc(tokenize("the cat and the dog"))
	s := idx.Scores(tokenize("zeppelin"))
	require.Len(t, s, 1)
	assert.Contains(t, s, uint32(1))
}

func TestPhraseMatchCaseInsensitive(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 1, phraseMatches([]string{"blue bottle"}, "at Blue Bottle today"))
}

func TestProfileWhoQuestion(t *testing.T) {
	t.Parallel()
	p := BuildProfile("Who did Carrie meet at the farmers market?", HeuristicNER{})
	assert.Equal(t, AnswerPerson, p.AnswerType)
	assert.Contains(t, p.Subjects, "carrie")
}

func TestProfileWhenQuestion(t *testing.T) {
	t.Parallel()
	p := BuildProfile("When did she last visit Jersey City?", HeuristicNER{})
	assert.Equal(t, AnswerTime, p.AnswerType)
}

func TestProfileBoundaryFirstSession(t *testing.T) {
	t.Parallel()
	p := BuildProfile("What did I say in the first conversation?", HeuristicNER{})
	require.NotNil(t, p.Boundary)
	assert.Equal(t, BoundarySessionOrdinal, p.Boundary.Kind)
	assert.Equal(t, 0, p.Boundary.Ordinal)
}

func TestParseDateRanges(t *testing.T) {
	t.Parallel()
	year, ok := parseDateRange("2023")
	require.True(t, ok)
	assert.Equal(t, civilTS(2023, 1, 1), year[0])
	assert.Equal(t, civilTS(2023, 12, 31)+86399, year[1])

	iso, ok := parseDateRange("2022-02-14")
	require.True(t, ok)
	assert.Equal(t, int64(86399), iso[1]-iso[0])

	mdy, ok := parseDateRange("february 14, 2022")
	require.True(t, ok)
	assert.Equal(t, iso, mdy)
	dmy, ok := parseDateRange("14th february 2022")
	require.True(t, ok)
	assert.Equal(t, iso, dmy)
}

func TestEpochSanity(t *testing.T) {
	t.Parallel()
	assert.Equal(t, int64(0), daysFromCivil(1970, 1, 1))
	assert.Equal(t, int64(11017), daysFromCivil(2000, 3, 1))
}

func TestRouting(t *testing.T) {
	t.Parallel()
	p := BuildProfile("Who is Panat's roommate?", HeuristicNER{})
	assert.Equal(t, RouteRelational, RouteQuery(&p))

	p = BuildProfile("When did Carrie adopt the dog?", HeuristicNER{})
	assert.Equal(t, RouteLocal, RouteQuery(&p))

	g, h := ViewWeights(RouteRelational, 0.6)
	assert.InDelta(t, 0.6, g, 1e-6)
	assert.InDelta(t, 0.4, h, 1e-6)
	g, h = ViewWeights(RouteLocal, 0.6)
	assert.InDelta(t, 0.4, g, 1e-6)
	assert.InDelta(t, 0.6, h, 1e-6)
}

func TestFuseAbsentCandidatesScoreZero(t *testing.T) {
	t.Parallel()
	g := map[uint32]float32{0: 10, 1: 5}
	h := map[uint32]float32{1: 2, 2: 1}
	fused := fuse(g, h, 0.6, 0.4, 10)
	score := func(d uint32) float32 {
		for _, st := range fused {
			if st.Turn == d {
				return st.Score
			}
		}
		t.Fatalf("missing %d", d)
		return 0
	}
	assert.InDelta(t, 0.6, score(0), 1e-6)
	assert.InDelta(t, 0.4, score(1), 1e-6) // min of g (0.0) + max of h (0.4)
	assert.InDelta(t, 0.0, score(2), 1e-6)
}

func TestMinMaxSingleCandidateNormalizesToOne(t *testing.T) {
	t.Parallel()
	n := minMaxNormalize(map[uint32]float32{3: 0.2})
	assert.Equal(t, float32(1), n[3])
}

func TestClosureAddsBridgeAndLocalSpan(t *testing.T) {
	t.Parallel()
	turns := []Turn{
		{ID: "0", SessionID: "s1", Text: "Carrie got a dog named Lychee.", TS: 1000},
		{ID: "1", SessionID: "s1", Text: "The weather was nice.", TS: 1001},
		{ID: "2", SessionID: "s1", Text: "Lychee chewed the couch, Carrie was furious about the couch damage.", TS: 1002},
	}
	g := NewEntityGraph()
	for i, tr := range turns {
		g.AddTurn(uint32(i), (HeuristicNER{}).Extract(tr.Text))
	}
	cfg := DefaultConfig()
	out := closeEvidence([]scoredTurn{{Turn: 0, Score: 1}}, g, turns, &cfg)
	var bridges []uint32
	hasLocalNeighbor1 := false
	for _, s := range out {
		if s.Role == RoleGraphBridge {
			bridges = append(bridges, s.Turn)
		}
		if s.Role == RoleLocalNeighbor && s.Turn == 1 {
			hasLocalNeighbor1 = true
		}
	}
	assert.Equal(t, []uint32{2}, bridges)
	assert.True(t, hasLocalNeighbor1)
}

func TestAnswerCalibration(t *testing.T) {
	t.Parallel()
	ner := HeuristicNER{}

	p := BuildProfile("When did Carrie move to Jersey City?", ner)
	out := CalibrateAnswer("June 2021", &p, []string{"Carrie moved to Jersey City on February 14, 2022."})
	assert.True(t, out.Changed)
	assert.Equal(t, "february 14, 2022", out.Answer)

	out = CalibrateAnswer("February 14, 2022", &p, []string{"Carrie moved to Jersey City on February 14, 2022."})
	assert.False(t, out.Changed)
	assert.True(t, out.Supported)

	lp := BuildProfile("List all the pets Carrie has.", ner)
	out = CalibrateAnswer("Lychee, Mochi, Rex", &lp, []string{"Carrie has a dog Lychee.", "She adopted a cat named Mochi."})
	assert.True(t, out.Changed)
	assert.Equal(t, "Lychee, Mochi", out.Answer)

	wp := BuildProfile("Who did Carrie meet at the market?", ner)
	out = CalibrateAnswer("someone", &wp, []string{"Carrie met Panat at the market."})
	assert.True(t, out.Changed)
	assert.Equal(t, "panat", out.Answer)

	tp := BuildProfile("When did Carrie move?", ner)
	out = CalibrateAnswer("sometime in spring", &tp, []string{"She moved February 14, 2022.", "Or was it June 2, 2023?"})
	assert.False(t, out.Changed)
	assert.False(t, out.Supported)
}

// --- pipeline tests over a small corpus ---

func testCorpus(t *testing.T) *Index {
	t.Helper()
	ix := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	ctx := context.Background()
	ingest := func(id, session, speaker, text string, ts int64) {
		t.Helper()
		require.NoError(t, ix.IngestTurn(ctx, id, session, speaker, text, ts))
	}
	base := civilTS(2022, 2, 14)
	ingest("m1", "s1", "user", "I moved to Jersey City on February 14, 2022 and paid $1200 deposit.", base)
	ingest("m2", "s1", "assistant", "Congratulations on the move to Jersey City!", base+60)
	ingest("m3", "s1", "user", "My friend Carrie Vu helped me unpack all the boxes.", base+120)
	ingest("m4", "s2", "user", "Carrie Vu adopted a dog named Lychee last month.", base+90*86400)
	ingest("m5", "s2", "assistant", "Lychee sounds adorable. What breed is the dog?", base+90*86400+60)
	ingest("m6", "s2", "user", "A corgi. Lychee chewed Carrie's couch already.", base+90*86400+120)
	ingest("m7", "s3", "user", "Update: my rent went up to $1450 this year.", base+400*86400)
	return ix
}

func topTexts(t *testing.T, ix *Index, q string) []string {
	t.Helper()
	res, err := ix.Query(context.Background(), q, 0)
	require.NoError(t, err)
	var out []string
	for _, e := range res.Evidence {
		out = append(out, e.Text)
	}
	return out
}

func TestPipelineEntityQuestionFindsCrossSessionEvidence(t *testing.T) {
	t.Parallel()
	texts := topTexts(t, testCorpus(t), "Who adopted a dog named Lychee?")
	joined := strings.Join(texts, " | ")
	assert.Contains(t, joined, "Carrie Vu adopted a dog named Lychee")
}

func TestPipelineTemporalQuestionSurfacesDatedTurn(t *testing.T) {
	t.Parallel()
	texts := topTexts(t, testCorpus(t), "When did I move to Jersey City?")
	joined := strings.Join(texts, " | ")
	assert.Contains(t, joined, "February 14, 2022")
}

func TestPipelineClosureAttachesSupportingContext(t *testing.T) {
	t.Parallel()
	res, err := testCorpus(t).Query(context.Background(), "What did Lychee chew?", 0)
	require.NoError(t, err)
	require.NotEmpty(t, res.Evidence)
	hasSupport := false
	for _, e := range res.Evidence {
		if e.Role != RoleMain {
			hasSupport = true
		}
	}
	assert.True(t, hasSupport, "expected non-main supporting evidence: %+v", res.Evidence)
}

func TestPipelineBoundaryRestrictsToFirstSession(t *testing.T) {
	t.Parallel()
	res, err := testCorpus(t).Query(context.Background(), "What did I pay in the first conversation?", 0)
	require.NoError(t, err)
	require.NotEmpty(t, res.Evidence)
	for _, e := range res.Evidence {
		assert.Equal(t, "s1", e.SessionID, "boundary leak: %+v", e)
	}
	joined := ""
	for _, e := range res.Evidence {
		joined += e.Text + " | "
	}
	assert.Contains(t, joined, "$1200")
}

func TestPipelineDuplicateTurnIDsSkipped(t *testing.T) {
	t.Parallel()
	ix := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	ctx := context.Background()
	require.NoError(t, ix.IngestTurn(ctx, "a", "s1", "user", "Hello world from Copenhagen.", 100))
	require.NoError(t, ix.IngestTurn(ctx, "a", "s1", "user", "Hello world from Copenhagen.", 100))
	assert.Equal(t, 1, ix.Stats().Turns)
}

func TestPipelineEmptyIndexQuery(t *testing.T) {
	t.Parallel()
	ix := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	res, err := ix.Query(context.Background(), "Anything at all?", 0)
	require.NoError(t, err)
	assert.Empty(t, res.Evidence)
}

func TestPipelineAnswerCalibrationReplacesUnsupportedDate(t *testing.T) {
	t.Parallel()
	ix := testCorpus(t)
	res, err := ix.Query(context.Background(), "When did I move to Jersey City?", 0)
	require.NoError(t, err)
	var texts []string
	for _, e := range res.Evidence {
		texts = append(texts, e.Text)
	}
	dated := false
	for _, tx := range texts {
		if strings.Contains(tx, "February 14, 2022") {
			dated = true
		}
	}
	require.True(t, dated, "retrieval missed the dated turn: %v", texts)
	out := ix.CalibrateAnswer("When did I move to Jersey City?", "June 2021", texts)
	assert.True(t, out.Changed, "%+v", out)
	assert.Contains(t, out.Answer, "february 14, 2022")
}

func TestSnapshotRestoreRebuildsDerivedViewsWithoutEmbedding(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ix := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	require.NoError(t, ix.IngestTurn(ctx, "one", "session", "user", "Jax lives in Jersey City.", 100))
	require.NoError(t, ix.IngestTurn(ctx, "two", "session", "assistant", "Jax moved there in 2022.", 101))
	snapshot := ix.Snapshot()

	restored := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	require.NoError(t, restored.Restore(snapshot))
	assert.Equal(t, ix.Stats(), restored.Stats())
	assert.Equal(t, snapshot.Turns, restored.Snapshot().Turns)
	assert.True(t, restored.HasSpeaker("assistant"))
}

func TestRemoveSpeakerRebuildsIndex(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ix := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	require.NoError(t, ix.IngestTurn(ctx, "chat", "chat", "user", "My name is Jax.", 100))
	require.NoError(t, ix.IngestTurn(ctx, "transit", "transit:key", "transit", "Transit memory key: name\nValue: Jax", 101))
	assert.Equal(t, 1, ix.RemoveSpeaker("transit"))
	assert.Equal(t, 1, ix.Stats().Turns)
	assert.False(t, ix.HasSpeaker("transit"))
}

func TestRemoveTurnIDsReconcilesDeletedSourceRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ix := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	require.NoError(t, ix.IngestTurn(ctx, "keep", "chat", "user", "Keep this fact.", 100))
	require.NoError(t, ix.IngestTurn(ctx, "delete", "chat", "assistant", "Delete this fact.", 101))
	require.NoError(t, ix.IngestTurn(ctx, "transit:key", "transit:key", "transit", "Keep durable memory.", 102))
	assert.Equal(t, 1, ix.RemoveTurnIDs(map[string]bool{"delete": true}))
	assert.Equal(t, 2, ix.Stats().Turns)
	assert.True(t, ix.HasSpeaker("transit"))
	assert.False(t, ix.HasSpeaker("assistant"))
}

// scriptedJudgmentEvaluator records the request and answers each question
// through answer, falling back to a neutral answer of the question's type.
type scriptedJudgmentEvaluator struct {
	state     any
	questions map[string]judgment.Question
	answer    func(name string, question judgment.Question) (judgment.Answer, bool)
}

func (e *scriptedJudgmentEvaluator) Evaluate(_ context.Context, state any, questions map[string]judgment.Question) (judgment.Response, error) {
	e.state, e.questions = state, questions
	answers := make(map[string]judgment.Answer, len(questions))
	for name, question := range questions {
		if e.answer != nil {
			if answer, ok := e.answer(name, question); ok {
				answers[name] = answer
				continue
			}
		}
		switch question.Type {
		case judgment.QuestionNoul:
			answers[name] = judgment.Answer{Type: judgment.QuestionNoul, Noul: 0.1}
		case judgment.QuestionScore:
			answers[name] = judgment.Answer{Type: judgment.QuestionScore, Score: 0, Confidence: 0.9, HasConfidence: true}
		case judgment.QuestionChoice:
			answers[name] = judgment.Answer{Type: judgment.QuestionChoice, Choice: "unclear", Confidence: 0.9, HasConfidence: true}
		}
	}
	return judgment.Response{Model: "test", Answers: answers}, nil
}

func budgetCandidates(n int) []SemanticCandidate {
	candidates := make([]SemanticCandidate, 0, n)
	for i := range n {
		candidate := SemanticCandidate{
			ID:                 uint32(i),
			Role:               RoleMain,
			Anchor:             uint32(i),
			Text:               fmt.Sprintf("candidate text number %d", i),
			TS:                 int64(i),
			DeterministicScore: float32(n-i) / float32(n),
		}
		if i%3 == 2 {
			candidate.Role, candidate.Anchor = RoleLocalNeighbor, uint32(i-1)
		}
		candidates = append(candidates, candidate)
	}
	return candidates
}

func TestJevSelectorReservesBudgetForBundleQuestions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		cfg          SemanticConfig
		candidates   int
		wantRelevant int
		wantPairs    int
	}{
		{name: "defaults with full candidate pool", cfg: DefaultConfig().Semantic, candidates: 32, wantRelevant: 32, wantPairs: 8},
		{name: "tight budget keeps half for relevance", cfg: SemanticConfig{Mode: "active", MaxQuestions: 6, MaxPairs: 8}, candidates: 10, wantRelevant: 3, wantPairs: 2},
		{name: "single question goes to relevance", cfg: SemanticConfig{Mode: "active", MaxQuestions: 1, MaxPairs: 8}, candidates: 4, wantRelevant: 1, wantPairs: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			evaluator := &scriptedJudgmentEvaluator{}
			selector := NewJevSelector(evaluator, tt.cfg)
			_, err := selector.Select(context.Background(), "What is my rent?", QueryProfile{Subjects: []string{"rent"}}, budgetCandidates(tt.candidates), 5)
			require.NoError(t, err)
			relevance, relations := 0, 0
			for name := range evaluator.questions {
				switch {
				case strings.HasPrefix(name, "relevance_"):
					relevance++
				case strings.HasPrefix(name, "relation_"):
					relations++
				}
			}
			assert.LessOrEqual(t, len(evaluator.questions), normalizeSemanticConfig(tt.cfg).MaxQuestions)
			assert.Equal(t, tt.wantRelevant, relevance)
			assert.Equal(t, tt.wantPairs, relations)
			_, hasSufficiency := evaluator.questions["sufficiency"]
			assert.Equal(t, tt.wantRelevant < len(evaluator.questions), hasSufficiency)
		})
	}
}

func TestJevSelectorUsesLowConfidenceRelevance(t *testing.T) {
	t.Parallel()
	evaluator := &scriptedJudgmentEvaluator{answer: func(name string, question judgment.Question) (judgment.Answer, bool) {
		if name == "relevance_c2" {
			return judgment.Answer{Type: judgment.QuestionScore, Score: 2.4, Confidence: 0.2, HasConfidence: true}, true
		}
		return judgment.Answer{}, false
	}}
	selector := NewJevSelector(evaluator, SemanticConfig{Mode: "active", MaxPairs: 1})
	selection, err := selector.Select(context.Background(), "What is my rent?", QueryProfile{}, []SemanticCandidate{
		{ID: 1, Role: RoleMain, Anchor: 1, Text: "Unrelated chatter.", TS: 10, DeterministicScore: 0.9},
		{ID: 2, Role: RoleMain, Anchor: 2, Text: "My rent is $1450.", TS: 20, DeterministicScore: 0.5},
	}, 1)
	require.NoError(t, err)
	require.True(t, selection.Applied)
	require.Len(t, selection.Selected, 2)
	assert.Equal(t, uint32(2), selection.Selected[0].Turn)
	assert.InDelta(t, 0.35*0.5+0.65*0.8, selection.Selected[0].Score, 1e-6)
}

func TestJevSelectorRanksUnjudgedCandidatesBelowJudged(t *testing.T) {
	t.Parallel()
	evaluator := &scriptedJudgmentEvaluator{}
	selector := NewJevSelector(evaluator, SemanticConfig{Mode: "active", MaxQuestions: 2, MaxPairs: 1})
	selection, err := selector.Select(context.Background(), "query", QueryProfile{}, []SemanticCandidate{
		{ID: 1, Role: RoleMain, Anchor: 1, Text: "judged", DeterministicScore: 0.6},
		{ID: 2, Role: RoleMain, Anchor: 2, Text: "unjudged", DeterministicScore: 0.55},
	}, 1)
	require.NoError(t, err)
	require.Contains(t, evaluator.questions, "relevance_c1")
	require.NotContains(t, evaluator.questions, "relevance_c2")
	require.Len(t, selection.Selected, 2)
	assert.Equal(t, uint32(1), selection.Selected[0].Turn)
	assert.InDelta(t, 0.35*0.55, selection.Selected[1].Score, 1e-6)
}

func TestJevSelectorKeepsCandidateTextInStateOnly(t *testing.T) {
	t.Parallel()
	evaluator := &scriptedJudgmentEvaluator{}
	selector := NewJevSelector(evaluator, SemanticConfig{Mode: "active", MaxPairs: 1})
	candidates := budgetCandidates(3)
	_, err := selector.Select(context.Background(), "What is my rent?", QueryProfile{Subjects: []string{"rent"}}, candidates, 1)
	require.NoError(t, err)
	for name, question := range evaluator.questions {
		instructions, ok := question.Instructions.(string)
		require.True(t, ok, name)
		for _, candidate := range candidates {
			assert.NotContains(t, instructions, candidate.Text, name)
		}
	}
	assert.Contains(t, evaluator.questions["relevance_c1"].Instructions, "`candidates[1]` (id c1)")
	assert.Contains(t, evaluator.questions["dependency_c2"].Instructions, "anchor candidate `candidates[1]` (id c1)")
	state, ok := evaluator.state.(map[string]any)
	require.True(t, ok)
	stateCandidates, ok := state["candidates"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, stateCandidates, len(candidates))
	for i, candidate := range candidates {
		assert.Equal(t, candidate.Text, stateCandidates[i]["text"])
	}
}

// gatedEmbedder blocks while embedding one specific text, like a slow network
// embedder, and embeds everything else immediately.
type gatedEmbedder struct {
	Embedder
	gate    string
	started chan struct{}
	release chan struct{}
}

func (e *gatedEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) > 0 && texts[0] == e.gate {
		close(e.started)
		<-e.release
	}
	return e.Embedder.Embed(ctx, texts)
}

func TestIndexQueryDoesNotBlockIngestionWhileEmbedding(t *testing.T) {
	t.Parallel()
	embedder := &gatedEmbedder{Embedder: NewHashEmbedder(), gate: "Where did Carrie move?", started: make(chan struct{}), release: make(chan struct{})}
	ix := NewIndex(DefaultConfig(), embedder, nil)
	require.NoError(t, ix.IngestTurn(context.Background(), "m1", "s1", "user", "Carrie moved to Jersey City.", 1))

	queryDone := make(chan error, 1)
	go func() {
		_, err := ix.Query(context.Background(), "Where did Carrie move?", 0)
		queryDone <- err
	}()
	select {
	case <-embedder.started:
	case <-time.After(time.Second):
		t.Fatal("query never started embedding")
	}

	ingestDone := make(chan error, 1)
	go func() {
		ingestDone <- ix.IngestTurn(context.Background(), "m2", "s1", "user", "She moved last week.", 2)
	}()
	select {
	case err := <-ingestDone:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("ingestion blocked behind a query's embedding call")
	}
	close(embedder.release)
	require.NoError(t, <-queryDone)
}
