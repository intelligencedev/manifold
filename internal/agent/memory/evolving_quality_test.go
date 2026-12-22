package memory

import (
	"context"
	"errors"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

func TestRelevancePruneKeepsOrderAndRecordsRemovals(t *testing.T) {
	t.Parallel()
	em := NewEvolvingMemory(EvolvingMemoryConfig{MaxSize: 10, EnableSmartPrune: true, MinRelevance: 0.5, RelevanceDecay: 0.5})
	defer em.Close()
	now, old := time.Now().UTC(), time.Now().UTC().Add(-90*24*time.Hour)
	entry := func(id string, at time.Time) *MemoryEntry {
		return &MemoryEntry{ID: id, CreatedAt: at, LastAccessedAt: at}
	}
	em.mu.Lock()
	defer em.mu.Unlock()
	// Under the size limit, a decayed entry is still removed for good.
	em.entries = []*MemoryEntry{entry("a", now), entry("stale", old), entry("b", now)}
	em.relevanceBasedPrune(context.Background())
	require.Len(t, em.entries, 2)
	require.Equal(t, []string{"a", "b"}, []string{em.entries[0].ID, em.entries[1].ID})
	require.Contains(t, em.deletedIDs, "stale")
}

func TestKeywordOnlyHitsRankOnTheCosineScale(t *testing.T) {
	t.Parallel()
	em := NewEvolvingMemory(EvolvingMemoryConfig{RetrievalSimilarityThreshold: 0.5})
	defer em.Close()
	hit := func(id string, vec []float32, keyword float64) ScoredMemoryEntry {
		return ScoredMemoryEntry{Entry: &MemoryEntry{ID: id, Embedding: vec}, Keyword: keyword, HasKeyword: true, Score: 1}
	}
	var diag SearchDiagnostics
	got := em.scoreKeywordOnly([]float32{1, 0}, []ScoredMemoryEntry{
		hit("weak", []float32{0.1, 0}, 0.5),
		hit("exact", []float32{0.1, 0}, 1),
		hit("close", []float32{0.8, 0}, 0.5),
		hit("unembedded", nil, 0.5),
	}, &diag)
	ids := make([]string, len(got))
	for i, c := range got {
		ids[i] = c.Entry.ID
	}
	require.Equal(t, []string{"exact", "close", "unembedded"}, ids)
	require.Equal(t, 1, diag.VectorFiltered)

	vector := ScoredMemoryEntry{Entry: &MemoryEntry{ID: "vector", CreatedAt: time.Now()}, Dense: 0.9, HasDense: true, Score: 0.5}
	half := ScoredMemoryEntry{Entry: &MemoryEntry{ID: "half", CreatedAt: time.Now()}, Dense: 0.2, HasDense: true, Keyword: 0.5, HasKeyword: true, Score: 1}
	ranked := em.scoreMemoryCandidates([]ScoredMemoryEntry{half, vector}, true)
	require.Equal(t, "vector", ranked[0].Entry.ID)
}

func TestRedactMemoryTextSecretsAndOrdinaryWords(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"skipTranscriptionValidation",
		"skeleton_loading_component",
		"pkg-manager-configuration",
		"password := os.Getenv(\"PW\")",
		"apiKey: string",
		"secret=${DEPLOY_SECRET_2}",
	} {
		require.Equal(t, text, RedactMemoryText(text))
	}
	for _, text := range []string{
		"password=hunter2secret",
		`"api_key": "abc123def456"`,
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz",
		"sk-proj-abcdefghijklmnop1234",
		"ghp_abcdefghijklmnop1234",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----",
	} {
		require.Contains(t, RedactMemoryText(text), "[REDACTED_", text)
	}
}

func TestTruncateKeepsValidUTF8(t *testing.T) {
	t.Parallel()
	got := truncate("ééééé", 3)
	require.True(t, utf8.ValidString(got))
	require.Equal(t, "é...", got)
}

func TestSmartMergeRespectsProjectsAndEvidence(t *testing.T) {
	t.Parallel()
	run := func(project string) *StructuredFeedback {
		return &StructuredFeedback{Type: "completed_unverified", AssessmentVersion: 1, Source: OutcomeSource{ProjectID: project}}
	}
	disputed := run("p")
	disputed.UserObservation = userDisputed
	tests := []struct {
		name          string
		first, second *StructuredFeedback
		want          int
	}{
		{name: "same project", first: run("p"), second: run("p"), want: 1},
		{name: "another project", first: run("other"), second: run("p"), want: 2},
		{name: "user feedback", first: disputed, second: run("p"), want: 2},
		{name: "different outcome", first: run("p"), second: &StructuredFeedback{Type: FeedbackFailure, Source: OutcomeSource{ProjectID: "p"}}, want: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			em := NewEvolvingMemory(EvolvingMemoryConfig{EmbedFn: testEmbedFn, EnableRAG: true, EnableSmartPrune: true, PruneThreshold: 0.95})
			defer em.Close()
			require.NoError(t, em.EvolveEnhanced(WithEntryID(context.Background(), "a"), "same", "out", "f", tt.first, nil, ""))
			require.NoError(t, em.EvolveEnhanced(WithEntryID(context.Background(), "b"), "same", "out", "f", tt.second, nil, ""))
			require.Len(t, em.ExportMemories(), tt.want)
			// Storing the same episode again must not merge it into nothing.
			require.NoError(t, em.EvolveEnhanced(WithEntryID(context.Background(), "b"), "same", "out", "f", tt.second, nil, ""))
			require.Len(t, em.ExportMemories(), tt.want)
		})
	}
}

func TestFeedbackBeforeTheEpisodeIsStored(t *testing.T) {
	t.Parallel()
	em := NewEvolvingMemory(EvolvingMemoryConfig{EmbedFn: func(context.Context, config.EmbeddingConfig, []string) ([][]float32, error) {
		return [][]float32{{1}}, nil
	}})
	defer em.Close()
	source := OutcomeSource{ProjectID: "p", UserMessageID: "u"}
	em.pending.Add(1)
	require.False(t, em.RecordUserObservation(source, "reply", "that didn't work"))
	em.pending.Add(-1)
	f := &StructuredFeedback{Type: "completed_unverified", AssessmentVersion: 1, Source: OutcomeSource{ProjectID: "p", AssistantID: "reply"}}
	require.NoError(t, em.EvolveEnhanced(context.Background(), "in", "out", "f", f, nil, ""))
	require.Equal(t, userDisputed, em.ExportMemories()[0].StructuredFeedback.UserObservation)
}

func TestUserFeedbackSetsQualityAndProtection(t *testing.T) {
	t.Parallel()
	em := NewEvolvingMemory(EvolvingMemoryConfig{PruneQualityFloor: 1})
	defer em.Close()
	entry := func(observation string) *MemoryEntry {
		return &MemoryEntry{AccessCount: 1, StructuredFeedback: &StructuredFeedback{
			Type: "completed_unverified", AssessmentVersion: 1, UserObservation: observation,
		}}
	}
	require.True(t, em.isProtectedByQualityFloor(entry(userConfirmed)))
	require.False(t, em.isProtectedByQualityFloor(entry(userDisputed)))
	require.False(t, em.isProtectedByQualityFloor(entry("")))
}

type fakeDerived struct {
	err error
	got []string
}

func (f *fakeDerived) ForgetDerived(_ context.Context, _ int64, ids []string) error {
	f.got = ids
	return f.err
}

func TestDeleteForgetsWhatWasDerived(t *testing.T) {
	t.Parallel()
	derived := &fakeDerived{err: errors.New("store offline")}
	em := NewEvolvingMemory(EvolvingMemoryConfig{Derived: derived})
	defer em.Close()
	em.entries = []*MemoryEntry{{ID: "merged", Metadata: map[string]any{"merged_from": []string{"older"}}}}

	_, err := em.Delete(context.Background(), []string{"merged"})
	require.Error(t, err)
	require.Len(t, em.ExportMemories(), 1)

	derived.err = nil
	removed, err := em.Delete(context.Background(), []string{"merged"})
	require.NoError(t, err)
	require.Equal(t, 1, removed)
	require.Equal(t, []string{"merged", "older"}, derived.got)
}

func TestSmartMergeKeepsEveryStrategy(t *testing.T) {
	t.Parallel()
	em := NewEvolvingMemory(EvolvingMemoryConfig{EmbedFn: testEmbedFn, EnableRAG: true, EnableSmartPrune: true, PruneThreshold: 0.95})
	defer em.Close()
	require.NoError(t, em.EvolveEnhanced(WithEntryID(context.Background(), "a"), "same", "out", "f", nil, nil, "check the logs"))
	require.NoError(t, em.EvolveEnhanced(WithEntryID(context.Background(), "b"), "same", "out", "f", nil, nil, "restart the pod"))
	got := em.ExportMemories()
	require.Len(t, got, 1)
	require.Contains(t, got[0].StrategyCard, "check the logs")
	require.Contains(t, got[0].StrategyCard, "restart the pod")
}
