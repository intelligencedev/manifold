package agentd

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/gym"
	"manifold/internal/config"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"
	"manifold/internal/tools"
)

// MANIFOLD_PILOT_ORCHESTRATOR opts into running the configured primary model
// through the chat engine. Every query gets a fresh session and empty history.
func TestVersionedMemoryFreshSessions(t *testing.T) {
	ctx := t.Context()
	cfg := sqlitep.Config{Path: filepath.Join(t.TempDir(), "versions.db"), WAL: true, MaxOpenConns: 2, BusyTimeoutMs: 5000}
	db, err := sqlitep.Open(ctx, cfg)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	chat := databases.NewSQLiteChatStore(db)
	session := func(id string) { _, err := chat.EnsureSession(ctx, nil, id, "Birch"); require.NoError(t, err) }
	session("origin")
	now := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	appendMsg := func(id, project, role, content string) {
		now = now.Add(time.Hour)
		msg := persistence.ChatMessage{ID: id, Role: role, ProjectID: project, Content: content, CreatedAt: now}
		for range 2 {
			require.NoError(t, chat.AppendMessagesOnce(ctx, nil, "origin", []persistence.ChatMessage{msg}, "", ""))
		}
	}
	appendMsg("seed", "birch", "user", "Project fact: release gate is amber-713.")
	appendMsg("echo", "birch", "assistant", "The release gate is amber-713.")
	appendMsg("replacement", "birch", "user", "The release gate changed from amber-713 to cobalt-842, effective 2025-01-02.")
	now = now.AddDate(0, 0, 2)
	appendMsg("confirmation", "birch", "user", "Confirm: release gate = cobalt-842.")
	appendMsg("unbound", "birch", "user", "That didn't work!")
	appendMsg("conflict", "birch", "user", "The release gate changed from violet-199 to red-504.")
	appendMsg("other", "birch-copy", "user", "Project fact: release gate is violet-199.")
	count := func(kind string, n int) {
		var got int
		require.NoError(t, db.QueryRow("SELECT count(*) FROM project_memory_events WHERE kind=?", kind).Scan(&got))
		require.Equal(t, n, got)
	}
	count("shadow", 2)
	count("confirm", 1)
	count("correction", 1)
	require.NoError(t, db.Close())
	db, err = sqlitep.Open(ctx, cfg)
	require.NoError(t, err)
	chat = databases.NewSQLiteChatStore(db)
	a := &app{cfg: &config.Config{}}
	svc := a.newZeroMemService(chat, config.EmbeddingConfig{}, false, config.ZeroMemConfig{Mode: "off", RetrievalPolicy: "retrieval-only"})
	require.NoError(t, svc.syncUser(ctx, 0))
	reader := pilotOrchestrator()
	i := 0
	ask := func(project, q, want string, exclude ...string) {
		t.Helper()
		i++
		fresh := fmt.Sprintf("fresh-%d", i)
		session(fresh)
		env, err := gym.NewEnv(ctx, gym.Scenario{Seed: gym.Seed{ZeroMem: svc}}, gym.DefaultKnobs())
		require.NoError(t, err)
		block, diag, err := env.Runtime.PrepareContext(ctx, memory.Request{ProjectID: project, SessionID: fresh, UserInput: q, PromptTexts: []string{q}})
		require.NoError(t, err)
		require.Empty(t, diag.Lanes["zeromem"].Error)
		require.Contains(t, block.Text, want)
		for _, x := range exclude {
			require.NotContains(t, block.Text, x)
		}
		if reader != nil {
			engine := agent.Engine{LLM: reader, AgentRole: "orchestrator", ProjectID: project, SessionID: fresh,
				Memory: env.Runtime, MaxSteps: 1, Tools: tools.NewRegistry(), System: "Answer the question using the project evidence. Reply with just the value, or DISPUTED if the value is disputed."}
			reply, err := engine.Run(ctx, q, nil)
			require.NoError(t, err)
			answer := strings.TrimSpace(reply)
			require.Equal(t, strings.ToLower(want), strings.ToLower(answer))
			t.Logf("%s: %s -> %s", fresh, q, answer)
		}
	}
	ask("birch", "What is the current release gate?", "cobalt-842", "amber-713", "red-504", "violet-199")
	ask("birch", "What was the release gate as of 2025-01-01?", "amber-713", "cobalt-842", "violet-199")
	ask("birch", "What was the previous release gate?", "amber-713", "cobalt-842")
	ask("birch-copy", "What is the current release gate?", "violet-199", "cobalt-842")
	appendMsg("dispute", "birch", "user", "Dispute: release gate = cobalt-842.")
	ask("birch", "What is the current release gate?", "disputed", "cobalt-842", "amber-713")
	require.NoError(t, chat.DeleteMessage(ctx, nil, "origin", "replacement"))
	count("confirm", 0)
	count("dispute", 0)
	ask("birch", "What is the current release gate?", "amber-713", "cobalt-842")
}
