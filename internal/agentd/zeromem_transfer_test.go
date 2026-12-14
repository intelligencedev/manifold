//go:build memorypilot

package agentd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/gym"
	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/require"
)

// TestZeroMemTransfer uses only synthetic history in a private database. Set both
// pilot variables to compare the old turn-only judgment with contextual admission.
func TestZeroMemTransfer(t *testing.T) {
	endpoint, model := os.Getenv("MANIFOLD_PILOT_DECISIONS_ENDPOINT"), os.Getenv("MANIFOLD_PILOT_DECISIONS_MODEL")
	if (endpoint == "") != (model == "") {
		t.Fatal("set both pilot Decisions variables or neither")
	}
	for n, f := range []struct{ topic, question, answer, other string }{
		{"desktop preview", "Which port did we settle on?", "4173", "8181"},
		{"signed build", "Which make target produced it?", "bundle-cobalt", "bundle-amber"},
		{"frontend tests", "Which suite caught the regression?", "smoke-lilac", "smoke-hazel"},
		{"artifact retention", "How many days did we choose?", "37 days", "92 days"},
	} {
		t.Run(f.topic, func(t *testing.T) {
			ctx := t.Context()
			db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "pilot.db"), MaxOpenConns: 1, BusyTimeoutMs: 5000, WAL: true})
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			store := databases.NewSQLiteChatStore(db)
			for _, id := range []string{"history", "fresh"} {
				_, err := store.EnsureSessionKind(ctx, nil, id, id, persist.ChatSessionKindChat)
				require.NoError(t, err)
			}
			base := time.Unix(1700000000, 0)
			require.NoError(t, store.AppendMessages(ctx, nil, "history", []persist.ChatMessage{
				{ID: "atlas", SessionID: "history", ProjectID: "fixture-project", Role: "user", Content: fmt.Sprintf("For Atlas, the verified %s setting is %s.", f.topic, f.other), CreatedAt: base},
				{ID: "birch", SessionID: "history", ProjectID: "fixture-project", Role: "user", Content: fmt.Sprintf("For Birch, the verified %s setting is %s.", f.topic, f.answer), CreatedAt: base.Add(time.Minute)},
			}, "", ""))
			prior := fmt.Sprintf("We are working on the Birch %s.", f.topic)
			require.NoError(t, store.AppendMessages(ctx, nil, "fresh", []persist.ChatMessage{{ID: "prior", SessionID: "fresh", ProjectID: "fixture-project", Role: "user", Content: prior, CreatedAt: base.Add(time.Hour)}}, "", ""))
			a := &app{cfg: &config.Config{Decisions: config.DecisionsConfig{Endpoint: endpoint, Model: model}}}
			arms := []string{"retrieval-only"}
			if endpoint != "" {
				if n%2 == 0 {
					arms = append(arms, "baseline", "active")
				} else {
					arms = append(arms, "active", "baseline")
				}
			}
			for _, arm := range arms {
				policy := arm
				if arm == "baseline" {
					policy = ""
				}
				svc := a.newZeroMemService(store, config.EmbeddingConfig{}, false, config.ZeroMemConfig{Mode: "off", RetrievalPolicy: policy, TimeoutMs: 6000})
				require.NoError(t, svc.syncUser(ctx, 0))
				knobs := gym.DefaultKnobs()
				knobs.MaxTokensPerPrompt = 1000
				env, err := gym.NewEnv(ctx, gym.Scenario{Seed: gym.Seed{ZeroMem: svc}}, knobs)
				require.NoError(t, err)
				rt := env.Runtime
				rt.ZeroMemTimeout = 8 * time.Second
				req := memory.Request{ProjectID: "fixture-project", UserInput: f.question, SessionID: "fresh", PriorUserTurn: prior, PromptTexts: []string{prior, f.question}}
				if arm == "baseline" {
					req.PriorUserTurn = ""
				}
				start := time.Now()
				block, diag, err := rt.PrepareContext(ctx, req)
				elapsed := time.Since(start)
				require.NoError(t, err)
				lane := diag.Lanes["zeromem"]
				require.Empty(t, lane.Error)
				require.False(t, lane.TimedOut)
				target := strings.Contains(block.Text, f.answer)
				distractor := strings.Contains(block.Text, f.other)
				if arm == "retrieval-only" {
					require.True(t, target)
					require.True(t, distractor)
				}
				if arm == "retrieval-only" {
					switched := req
					switched.ProjectID = "other-project"
					outside, _, err := rt.PrepareContext(ctx, switched)
					require.NoError(t, err)
					require.NotContains(t, outside.Text, f.answer)
					require.NotContains(t, outside.Text, f.other)
				}
				t.Logf("arm=%s target=%t distractor=%t memory_ms=%.2f tokens=%d", arm, target, distractor, float64(elapsed.Microseconds())/1000, block.TokenEstimate)
			}
		})
	}
}
