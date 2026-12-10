package agentd

import (
	"context"
	"encoding/json"
	"fmt"
	"manifold/internal/judgment"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/config"
	"manifold/internal/llm"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"
	"manifold/internal/transit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newZeroMemService(chat persist.ChatStore, embedCfg config.EmbeddingConfig, authEnabled bool) *zeroMemService {
	s := (&app{}).newZeroMemService(chat, embedCfg, authEnabled, config.ZeroMemConfig{})
	if s != nil {
		s.relevance = allowAllEvidence{}
	}
	return s
}

type allowAllEvidence struct{}

func (allowAllEvidence) Evaluate(_ context.Context, _ any, questions map[string]judgment.Question) (judgment.Response, error) {
	answers := map[string]judgment.Answer{}
	for k := range questions {
		answers[k] = judgment.Answer{Type: judgment.QuestionNoul, Noul: 1}
	}
	return judgment.Response{Answers: answers}, nil
}

func TestZeroMemRelevanceBeforePrompt(t *testing.T) {
	const turn = "When did I move to Jersey City?"
	const positive = "I moved to Jersey City on February 14, 2022."
	const negative = "I watched a Jersey City basketball game yesterday."
	seen := make(chan map[string]bool, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model, State string
			Questions    map[string]struct{ Type, Instructions string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			http.Error(w, "invalid", 400)
			return
		}
		assert.Equal(t, "decision-test", req.Model)
		assert.Equal(t, "/v1/systemone", r.URL.Path)
		var state struct {
			Conversation []map[string]string
			Memories     map[string]struct{ Text, Speaker string }
		}
		assert.NoError(t, json.Unmarshal([]byte(req.State), &state))
		assert.Equal(t, []map[string]string{
			{"role": "user", "text": "Jersey City for [REDACTED_EMAIL]"},
			{"role": "user", "text": turn},
		}, state.Conversation)
		candidates := map[string]bool{}
		answers := map[string]any{}
		for k, m := range state.Memories {
			candidates[m.Text] = true
			assert.Equal(t, "noul", req.Questions[k].Type)
			assert.Contains(t, req.Questions[k].Instructions, k)
			assert.Equal(t, "user", m.Speaker)
			p := 0.5
			if m.Text == positive {
				p = 0.99
			}
			answers[k] = map[string]any{"type": "noul", "noul": p}
		}
		seen <- candidates
		json.NewEncoder(w).Encode(map[string]any{"model": req.Model, "answers": answers})
	}))
	defer server.Close()
	store := newPromptHandlerChatStore()
	userID := int64(1)
	ctx := t.Context()
	_, err := store.EnsureSessionKind(ctx, &userID, "old", "old", persist.ChatSessionKindChat)
	require.NoError(t, err)
	for i, txt := range []string{positive, negative} {
		require.NoError(t, store.AppendMessages(ctx, &userID, "old", []persist.ChatMessage{{ID: fmt.Sprint(i), SessionID: "old", ProjectID: "fixture-project", Role: "user", Content: txt, CreatedAt: time.Now()}}, "", ""))
	}
	a := &app{cfg: &config.Config{Decisions: config.DecisionsConfig{Endpoint: server.URL + "/v1/systemone", Model: "decision-test"}}}
	svc := a.newZeroMemService(store, config.EmbeddingConfig{}, true, config.ZeroMemConfig{TimeoutMs: 2000})
	require.NoError(t, svc.syncUser(ctx, userID))
	req := memory.ZeroMemRequest{ProjectID: "fixture-project", UserID: userID, Query: turn, PriorUserTurn: "Jersey City for example@example.com"}
	res, err := svc.RetrieveZeroMemEvidence(ctx, req)
	require.NoError(t, err)
	select {
	case got := <-seen:
		require.Equal(t, map[string]bool{positive: true, negative: true}, got)
	default:
		t.Fatal("missing decision request")
	}
	assert.Equal(t, 1, res.Items)
	assert.Contains(t, res.Text, positive)
	assert.NotContains(t, res.Text, negative)
	for _, policy := range []string{"retrieval-only", "shadow", "active"} {
		pilot := a.newZeroMemService(store, config.EmbeddingConfig{}, true, config.ZeroMemConfig{TimeoutMs: 2000, Mode: "active", RetrievalPolicy: policy})
		require.Equal(t, policy, pilot.policy())
		require.NoError(t, pilot.syncUser(ctx, userID))
		rendered, err := pilot.RetrieveZeroMemEvidence(ctx, req)
		require.NoError(t, err)
		if policy == "active" {
			require.Equal(t, 1, rendered.Items)
		} else {
			require.Contains(t, rendered.Text, negative)
		}
		if policy == "retrieval-only" {
			select {
			case <-seen:
				t.Fatal("unexpected call in control")
			default:
			}
		} else {
			select {
			case <-seen:
			case <-time.After(time.Second):
				t.Fatal("decision request missing")
			}
		}
	}
	server.Close()
	res, err = svc.RetrieveZeroMemEvidence(ctx, req)
	require.Error(t, err)
	assert.Empty(t, res.Text)
	override := "retrieval-only"
	a.zeroMemPolicy.Store(&override)
	res, err = svc.RetrieveZeroMemEvidence(ctx, req)
	require.NoError(t, err)
	require.Contains(t, res.Text, negative)
}

type answerVerifierSelector struct{}

type selectiveFailEmbedder struct{}

func (selectiveFailEmbedder) ID() string { return "selective-fail" }

func (selectiveFailEmbedder) Dim() int { return 2 }

func (selectiveFailEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		if strings.Contains(text, "FAIL_EMBED") {
			return nil, fmt.Errorf("intentional embedding failure")
		}
		vectors[i] = []float32{1, 0}
	}
	return vectors, nil
}

func (answerVerifierSelector) Select(context.Context, string, zeromem.QueryProfile, []zeromem.SemanticCandidate, int) (zeromem.SemanticSelection, error) {
	return zeromem.SemanticSelection{}, nil
}

func (answerVerifierSelector) VerifyAnswer(context.Context, string, string, []string) (zeromem.AnswerVerification, error) {
	return zeromem.AnswerVerification{Status: "supported", HasConfidence: true, Confidence: 0.9, Model: "test"}, nil
}

func TestZeroMemServiceSyncsAndRetrieves(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	ctx := context.Background()
	userID := int64(7)

	_, err := store.EnsureSessionKind(ctx, &userID, "sess-1", "First", persist.ChatSessionKindChat)
	require.NoError(t, err)
	base := time.Date(2022, 2, 14, 12, 0, 0, 0, time.UTC)
	require.NoError(t, store.AppendMessages(ctx, &userID, "sess-1", []persist.ChatMessage{
		{ID: "m1", SessionID: "sess-1", ProjectID: "fixture-project", Role: "user", Content: "I moved to Jersey City on February 14, 2022.", CreatedAt: base},
		{ID: "m2", SessionID: "sess-1", ProjectID: "fixture-project", Role: "assistant", Content: "Congratulations on the Jersey City move!", CreatedAt: base.Add(time.Minute)},
		{ID: "m3", SessionID: "sess-1", ProjectID: "fixture-project", Role: "tool", Content: "{\"ignored\": true}", CreatedAt: base.Add(2 * time.Minute)},
	}, "", ""))

	// No embedding service configured: hash embedder fallback keeps the test
	// offline and deterministic.
	svc := newZeroMemService(store, config.EmbeddingConfig{}, true)
	require.NotNil(t, svc)
	require.NoError(t, svc.syncUser(ctx, userID))

	ix := svc.indexFor(userID)
	stats := ix.Stats()
	assert.Equal(t, 3, stats.Turns, "tool observations should be indexed for provenance")

	res, err := svc.RetrieveZeroMemEvidence(ctx, memory.ZeroMemRequest{ProjectID: "fixture-project",
		Query:  "When did I move to Jersey City?",
		UserID: userID,
	})
	require.NoError(t, err)
	assert.Greater(t, res.Items, 0)
	assert.Contains(t, res.Text, "Retrieved Conversation Evidence (Zero-Mem)")
	assert.Contains(t, res.Text, "February 14, 2022")
	assert.Equal(t, "ready", res.Diagnostics.IndexSyncStatus)
	assert.Equal(t, 3, res.Diagnostics.IndexedTurns)

	// Re-sync is idempotent: message ids dedupe.
	require.NoError(t, svc.syncUser(ctx, userID))
	assert.Equal(t, 3, svc.indexFor(userID).Stats().Turns)
}

func TestZeroMemServiceSkipsTurnsAlreadyInPrompt(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	ctx := context.Background()
	userID := int64(8)
	base := time.Date(2022, 2, 14, 12, 0, 0, 0, time.UTC)
	toolCall := `{"content":"Checking the Jersey City lease.","tool_calls":[{"id":"c1","name":"lookup","args":{}}]}`
	for _, sess := range []struct {
		id   string
		msgs []persist.ChatMessage
	}{
		{id: "old", msgs: []persist.ChatMessage{
			{ID: "o1", SessionID: "old", ProjectID: "fixture-project", Role: "user", Content: "I signed my Jersey City lease on February 14, 2022.", CreatedAt: base},
		}},
		{id: "live", msgs: []persist.ChatMessage{
			{ID: "l1", SessionID: "live", ProjectID: "fixture-project", Role: "user", Content: "My Jersey City lease renews every February.", CreatedAt: base.Add(time.Hour)},
			{ID: "l2", SessionID: "live", ProjectID: "fixture-project", Role: "assistant", Content: toolCall, CreatedAt: base.Add(time.Hour + time.Minute)},
			{ID: "l3", SessionID: "live", ProjectID: "fixture-project", Role: "user", Content: "When did I sign my Jersey City lease?", CreatedAt: base.Add(time.Hour + 2*time.Minute)},
		}},
	} {
		_, err := store.EnsureSessionKind(ctx, &userID, sess.id, sess.id, persist.ChatSessionKindChat)
		require.NoError(t, err)
		require.NoError(t, store.AppendMessages(ctx, &userID, sess.id, sess.msgs, "", ""))
	}
	svc := newZeroMemService(store, config.EmbeddingConfig{}, true)
	require.NoError(t, svc.syncUser(ctx, userID))

	query := "When did I sign my Jersey City lease?"
	baseline, err := svc.RetrieveZeroMemEvidence(ctx, memory.ZeroMemRequest{ProjectID: "fixture-project", Query: query, UserID: userID, SessionID: "live"})
	require.NoError(t, err)
	require.Contains(t, baseline.Text, "renews every February", "fixture should retrieve live turns without exclusion")

	res, err := svc.RetrieveZeroMemEvidence(ctx, memory.ZeroMemRequest{ProjectID: "fixture-project",
		Query:     query,
		UserID:    userID,
		SessionID: "live",
		// The prompt carries the decoded tool-call content, not the stored envelope.
		InPrompt: []string{query, "My Jersey City lease renews every February.", "Checking the Jersey City lease."},
	})
	require.NoError(t, err)
	assert.Contains(t, res.Text, "February 14, 2022")
	assert.NotContains(t, res.Text, "renews every February")
	assert.NotContains(t, res.Text, "Checking the Jersey City lease")
	assert.NotContains(t, res.Text, "session live")
}

func TestInPromptExcluder(t *testing.T) {
	t.Parallel()
	exclude := inPromptExcluder("live", []string{" held text ", "decoded content"})
	tests := []struct {
		name string
		turn zeromem.Turn
		want bool
	}{
		{name: "held turn in session", turn: zeromem.Turn{SessionID: "live", Text: "held text"}, want: true},
		{name: "json envelope content", turn: zeromem.Turn{SessionID: "live", Text: `{"content":"decoded content","tool_id":"t1"}`}, want: true},
		{name: "same text other session", turn: zeromem.Turn{SessionID: "old", ProjectID: "fixture-project", Text: "held text"}, want: false},
		{name: "unheld turn", turn: zeromem.Turn{SessionID: "live", Text: "summarized away"}, want: false},
		{name: "malformed json", turn: zeromem.Turn{SessionID: "live", Text: "{not json"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, exclude(&tt.turn))
		})
	}
	assert.Nil(t, inPromptExcluder("", []string{"x"}))
	assert.Nil(t, inPromptExcluder("live", nil))
}

func TestZeroMemServicePrunesDeletedChatSessions(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	ctx := context.Background()
	userID := int64(8)
	_, err := store.EnsureSessionKind(ctx, &userID, "deleted-session", "Deleted", persist.ChatSessionKindChat)
	require.NoError(t, err)
	require.NoError(t, store.AppendMessages(ctx, &userID, "deleted-session", []persist.ChatMessage{{
		ID: "deleted-turn", SessionID: "deleted-session", ProjectID: "fixture-project", Role: "user", Content: "This should disappear.", CreatedAt: time.Now(),
	}}, "", ""))
	svc := newZeroMemService(store, config.EmbeddingConfig{}, true)
	require.NoError(t, svc.syncUser(ctx, userID))
	assert.Equal(t, 1, svc.indexFor(userID).Stats().Turns)

	require.NoError(t, store.DeleteSession(ctx, &userID, "deleted-session"))
	require.NoError(t, svc.syncUser(ctx, userID))
	assert.Equal(t, 0, svc.indexFor(userID).Stats().Turns)
}

func TestZeroMemServiceIndexesTransitMemory(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	transitStore := databases.NewMemoryTransitStore()
	ctx := context.Background()
	userID := int64(31)
	created, err := transitStore.Create(ctx, userID, userID, []transit.CreateMemoryItem{{
		KeyName:     "people/jax/spouse",
		Description: "Jax's spouse",
		Value:       "Kellie",
	}})
	require.NoError(t, err)
	require.Len(t, created, 1)

	svc := newZeroMemService(store, config.EmbeddingConfig{}, true)
	svc.setTransitStore(transitStore)
	require.NoError(t, svc.syncUser(ctx, userID))
	ix := svc.indexFor(userID)
	assert.True(t, ix.HasSpeaker("transit"))
	assert.Equal(t, 1, ix.Stats().Turns)
	res, err := ix.Query(ctx, "Who is Jax's spouse?", 0)
	require.NoError(t, err)
	require.NotEmpty(t, res.Evidence)
	assert.Contains(t, res.Evidence[0].Text, "Kellie")

	_, err = transitStore.Update(ctx, userID, userID, transit.UpdateMemoryRequest{KeyName: "people/jax/spouse", Value: "Maribel", IfVersion: created[0].Version})
	require.NoError(t, err)
	require.NoError(t, svc.syncUser(ctx, userID))
	res, err = ix.Query(ctx, "Who is Jax's spouse?", 0)
	require.NoError(t, err)
	require.NotEmpty(t, res.Evidence)
	assert.Contains(t, res.Evidence[0].Text, "Maribel")
	assert.NotContains(t, res.Evidence[0].Text, "Kellie")

	require.NoError(t, transitStore.Delete(ctx, userID, []string{"people/jax/spouse"}))
	require.NoError(t, svc.syncUser(ctx, userID))
	assert.False(t, ix.HasSpeaker("transit"))

	_, err = transitStore.Create(ctx, userID, userID, []transit.CreateMemoryItem{{
		KeyName: "people/jax/spouse",
		Value:   "Recreated",
	}})
	require.NoError(t, err)
	require.NoError(t, svc.syncUser(ctx, userID))
	res, err = ix.Query(ctx, "Who is Jax's spouse?", 0)
	require.NoError(t, err)
	require.NotEmpty(t, res.Evidence)
	assert.Contains(t, res.Evidence[0].Text, "Recreated")
}

func TestZeroMemServiceRestoresSnapshotBeforeSync(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	ctx := context.Background()
	userID := int64(32)
	_, err := store.EnsureSessionKind(ctx, &userID, "snapshot-session", "Snapshot", persist.ChatSessionKindChat)
	require.NoError(t, err)
	require.NoError(t, store.AppendMessages(ctx, &userID, "snapshot-session", []persist.ChatMessage{
		{ID: "snapshot-turn", SessionID: "snapshot-session", ProjectID: "fixture-project", Role: "user", Content: "My preferred color is blue.", CreatedAt: time.Now()},
	}, "", ""))

	dir := t.TempDir()
	first := newZeroMemService(store, config.EmbeddingConfig{}, true)
	first.setSnapshotDir(dir)
	require.NoError(t, first.syncUser(ctx, userID))
	require.Equal(t, 1, first.indexFor(userID).Stats().Turns)
	require.NoError(t, first.snapshotStore().Save(userID, first.indexFor(userID).Snapshot()))

	second := newZeroMemService(store, config.EmbeddingConfig{}, true)
	second.setSnapshotDir(dir)
	assert.Equal(t, 1, second.indexFor(userID).Stats().Turns)
}

// Regression: with auth disabled, chat rows persist with a NULL user id while
// the engine runs as the synthetic system user. Scoping history queries by
// that id matched nothing, so the index stayed empty and no evidence was ever
// injected. The service must query unscoped in no-auth mode.
func TestZeroMemServiceNoAuthCrossSessionRecall(t *testing.T) {
	t.Parallel()
	db, err := sqlitep.Open(context.Background(), sqlitep.Config{
		Path:          filepath.Join(t.TempDir(), "manifold.db"),
		BusyTimeoutMs: 10000,
		WAL:           true,
		MaxOpenConns:  1,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	store := databases.NewSQLiteChatStore(db)
	ctx := context.Background()

	// Conversation 1, persisted the way no-auth chat handlers do: nil user.
	_, err = store.EnsureSessionKind(ctx, nil, "conv-1", "Family facts", persist.ChatSessionKindChat)
	require.NoError(t, err)
	base := time.Now().Add(-time.Hour)
	require.NoError(t, store.AppendMessages(ctx, nil, "conv-1", []persist.ChatMessage{
		{ID: "f1", SessionID: "conv-1", ProjectID: "fixture-project", Role: "user", Content: "My daughter Maribel was born on February 14, 2015.", CreatedAt: base},
		{ID: "f2", SessionID: "conv-1", ProjectID: "fixture-project", Role: "assistant", Content: "Noted, Maribel's birthday is February 14, 2015.", CreatedAt: base.Add(time.Minute)},
	}, "", ""))

	// New conversation, engine running as the synthetic system user (0).
	svc := newZeroMemService(store, config.EmbeddingConfig{}, false)
	require.NotNil(t, svc)
	res, err := svc.RetrieveZeroMemEvidence(ctx, memory.ZeroMemRequest{ProjectID: "fixture-project",
		Query:     "When was Maribel born?",
		UserID:    0,
		SessionID: "conv-2",
	})
	require.NoError(t, err)
	require.Greater(t, res.Items, 0, "no evidence retrieved: the no-auth scoping bug is back")
	assert.Contains(t, res.Text, "February 14, 2015")

	// The buggy configuration: auth-style scoping against NULL-user rows
	// yields an empty index. Documents why authEnabled must follow cfg.
	scoped := newZeroMemService(store, config.EmbeddingConfig{}, true)
	require.NoError(t, scoped.syncUser(ctx, 0))
	assert.Equal(t, 0, scoped.indexFor(0).Stats().Turns)
}

func TestZeroMemServiceKeepsPerUserIndexes(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	svc := newZeroMemService(store, config.EmbeddingConfig{}, true)
	require.NotNil(t, svc)
	assert.NotSame(t, svc.indexFor(1), svc.indexFor(2))
	assert.Same(t, svc.indexFor(1), svc.indexFor(1))
}

func TestZeroMemSyncSkipsFailedTurnAndContinues(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	ctx := context.Background()
	userID := int64(11)
	_, err := store.EnsureSessionKind(ctx, &userID, "sync-partial", "Partial", persist.ChatSessionKindChat)
	require.NoError(t, err)
	require.NoError(t, store.AppendMessages(ctx, &userID, "sync-partial", []persist.ChatMessage{
		{ID: "bad", SessionID: "sync-partial", ProjectID: "fixture-project", Role: "user", Content: "FAIL_EMBED", CreatedAt: time.Now()},
		{ID: "good", SessionID: "sync-partial", ProjectID: "fixture-project", Role: "user", Content: "Jax likes fetching sticks.", CreatedAt: time.Now().Add(time.Second)},
	}, "", ""))

	svc := newZeroMemService(store, config.EmbeddingConfig{}, true)
	svc.embedder = selectiveFailEmbedder{}
	report, err := svc.syncUserWithReport(ctx, userID)
	require.NoError(t, err)
	assert.Equal(t, 1, report.skippedTurns)
	assert.Equal(t, 1, report.processedTurns)
	assert.Error(t, report.firstSkipErr)
	assert.Equal(t, 1, svc.indexFor(userID).Stats().Turns)
}

func TestZeroMemAsyncSyncReportsPartialStatus(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	ctx := context.Background()
	userID := int64(12)
	_, err := store.EnsureSessionKind(ctx, &userID, "sync-status", "Partial", persist.ChatSessionKindChat)
	require.NoError(t, err)
	require.NoError(t, store.AppendMessages(ctx, &userID, "sync-status", []persist.ChatMessage{
		{ID: "bad", SessionID: "sync-status", ProjectID: "fixture-project", Role: "user", Content: "FAIL_EMBED", CreatedAt: time.Now()},
		{ID: "good", SessionID: "sync-status", ProjectID: "fixture-project", Role: "user", Content: "Jax likes fetching sticks.", CreatedAt: time.Now().Add(time.Second)},
	}, "", ""))

	svc := newZeroMemService(store, config.EmbeddingConfig{}, true)
	svc.embedder = selectiveFailEmbedder{}
	<-svc.syncAsync(userID)
	res, err := svc.RetrieveZeroMemEvidence(ctx, memory.ZeroMemRequest{ProjectID: "fixture-project", Query: "What does Jax like?", UserID: userID, SessionID: "new-session"})
	require.NoError(t, err)
	assert.Equal(t, "partial", res.Diagnostics.IndexSyncStatus)
	assert.Equal(t, 1, res.Diagnostics.IndexSkippedTurns)
	assert.Greater(t, res.Items, 0)
}

func TestZeroMemInitialSyncWaitPreservesQueryBudget(t *testing.T) {
	t.Parallel()
	longCtx, cancelLong := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelLong()
	assert.InDelta(t, float64(time.Second), float64(zeroMemInitialSyncWait(longCtx)), float64(100*time.Millisecond))

	shortCtx, cancelShort := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelShort()
	assert.Zero(t, zeroMemInitialSyncWait(shortCtx))
}

func TestRenderZeroMemSectionStaysWithinBudget(t *testing.T) {
	t.Parallel()
	excerpt := func(id, text string) zeromem.Evidence {
		return zeromem.Evidence{TurnID: id, SessionID: "session-" + id, Speaker: "assistant", Text: text, TS: 1_700_000_000, Role: zeromem.RoleMain}
	}
	longFirst := []zeromem.Evidence{excerpt("a", strings.Repeat("A", 12_000)+"END-A")}
	for _, id := range []string{"b", "c", "d", "e"} {
		longFirst = append(longFirst, excerpt(id, "short fact "+id))
	}
	many := make([]zeromem.Evidence, 0, 10)
	for i := range 10 {
		many = append(many, excerpt(fmt.Sprint(i), strings.Repeat("x", 800)))
	}
	tests := []struct {
		name        string
		evidence    []zeromem.Evidence
		maxTokens   int
		wantItems   int
		wantContain []string
	}{
		{name: "unbounded renders everything verbatim", evidence: longFirst, wantItems: 5, wantContain: []string{"END-A", "short fact e"}},
		{name: "one long excerpt cannot crowd out the rest", evidence: longFirst, maxTokens: 1100, wantItems: 5, wantContain: []string{"tokens omitted", "END-A", "short fact e"}},
		{name: "excess excerpts are counted, not silently dropped", evidence: many, maxTokens: 300, wantContain: []string{"more excerpts omitted to fit the memory budget"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := zeromem.QueryResult{Route: zeromem.RouteRelational, Evidence: tt.evidence}
			res.SemanticProfile.FallbackReason = "disabled"
			text, passages := renderZeroMemSection(res, tt.maxTokens, false)
			items := len(passages)
			for _, want := range tt.wantContain {
				if !strings.Contains(text, want) {
					t.Fatalf("expected %q in section:\n%s", want, text)
				}
			}
			if tt.wantItems > 0 && items != tt.wantItems {
				t.Fatalf("rendered %d excerpts, want %d", items, tt.wantItems)
			}
			if tt.maxTokens > 0 {
				if got := llm.EstimateTokens(text); got > tt.maxTokens {
					t.Fatalf("section is %d tokens, budget %d", got, tt.maxTokens)
				}
				if tt.wantItems == 0 && (items == 0 || items >= len(tt.evidence)) {
					t.Fatalf("expected a partial section, rendered %d of %d", items, len(tt.evidence))
				}
			}
		})
	}
}

func TestRenderedToolOverlapRequiresCompleteUniqueGate(t *testing.T) {
	for _, tc := range []struct {
		name, raw          string
		complete, eligible bool
	}{
		{"complete", `{"tool_id":"c","content":"{\"gates\":[{\"name\":\"build\"}]}"}`, true, true},
		{"clipped", `{"tool_id":"c","content":"{\"gates\":[{\"name\":\"build\"}]}"}`, false, false},
		{"multiple refs with same name", `{"tool_id":"c","content":"{\"gates\":[{\"name\":\"build\",\"ref\":\"HEAD\"},{\"name\":\"build\",\"ref\":\"base\"}]}"}`, true, false},
		{"legacy bare result", `{"gates":[{"name":"build"}]}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p memory.RenderedPassage
			identifyRenderedTool(&p, tc.raw, tc.complete)
			require.Equal(t, tc.eligible, p.ToolDigest != "")
		})
	}
}
