package agentd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/gym"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"
	"manifold/internal/tools"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type shadowPromptRecorder struct {
	agentRunScriptedProvider
	messages []llm.Message
}

func (p *shadowPromptRecorder) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	p.messages = append([]llm.Message(nil), msgs...)
	return llm.Message{Role: "assistant", Content: "RUN signed-build"}, nil
}

func TestShadowWriteDoesNotChangeSpecialistPrompt(t *testing.T) {
	ctx := t.Context()
	db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "pilot.db"), WAL: true, MaxOpenConns: 2})
	require.NoError(t, err)
	defer db.Close()
	chat := databases.NewSQLiteChatStore(db)
	require.NoError(t, chat.Init(ctx))
	store := databases.NewSQLiteEvolvingMemoryStoreWithDimensions(db, 2)
	origin, fresh := uuid.NewString(), uuid.NewString()
	for _, s := range []string{origin, fresh} {
		_, err := chat.EnsureSessionKind(ctx, nil, s, s, persistence.ChatSessionKindChat)
		require.NoError(t, err)
	}
	src := memory.OutcomeSource{UserMessageID: uuid.NewString(), AssistantID: uuid.NewString(), RunID: "run", ProjectID: "project"}
	entry := &memory.MemoryEntry{ID: uuid.NewString(), Input: "Build release for pilot@example.org", Output: "The signed build passed", Summary: "Validate the signed build", MemoryType: memory.MemoryProcedural, Scope: memory.MemoryScopeProject, Embedding: []float32{1, 0}, CreatedAt: time.Now(), StructuredFeedback: &memory.StructuredFeedback{
		Type: "completed_unverified", AssessmentVersion: 1, Source: src, Checks: []memory.CheckEvidence{{Tool: "code_qa_run", Target: "signed-build", Passed: true, Project: "project", Repository: "repo", Revision: "abc", Ref: "HEAD", CallID: "call", Digest: "digest"}},
	}}
	require.NoError(t, chat.AppendMessages(ctx, nil, origin, []persistence.ChatMessage{
		{ID: src.UserMessageID, Role: "user", ProjectID: "project", Content: entry.Input, CreatedAt: time.Now()},
		{ID: src.AssistantID, Role: "assistant", ProjectID: "project", Content: entry.Output, CreatedAt: time.Now()},
	}, "", ""))
	capture := func() []llm.Message {
		reader := &shadowPromptRecorder{}
		manager := memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{SessionID: fresh, ProjectReuse: true, EnableRAG: true, Store: store, EmbedFn: func(context.Context, config.EmbeddingConfig, []string) ([][]float32, error) {
			return [][]float32{{1, 0}}, nil
		}})
		engine := agent.Engine{LLM: reader, AgentRole: "orchestrator", SessionID: fresh, ProjectID: "project", MaxSteps: 1, Tools: tools.NewRegistry(),
			Memory: &memory.Runtime{Config: gym.DefaultKnobs().RuntimeConfig(), Evolving: manager}}
		_, err := engine.Run(ctx, "Which verified release gate should run?", nil)
		require.NoError(t, err)
		raw, err := json.Marshal(reader.messages)
		require.NoError(t, err)
		require.Contains(t, string(raw), "signed-build")
		return reader.messages
	}
	save := func() { require.NoError(t, store.Save(ctx, 0, origin, []*memory.MemoryEntry{entry})) }
	save()
	baseline := capture()
	var calls atomic.Int32
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		select {
		case requests <- string(raw):
		case <-r.Context().Done():
			return
		}
		if calls.Add(1) == 1 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		answers := map[string]any{"memory_type": map[string]any{"type": "choice", "choice": "episodic", "confidence": 1, "probabilities": map[string]float64{"episodic": 1}}}
		for _, k := range []string{"reusable_lesson", "failure_trap", "prompt_injection", "secret_like", "unsupported_claim"} {
			p := 1
			if k == "reusable_lesson" {
				p = 0
			}
			answers[k] = map[string]any{"type": "noul", "noul": p}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "shadow-fixture", "answers": answers})
	}))
	defer server.Close()
	a := &app{cfg: &config.Config{Decisions: config.DecisionsConfig{Endpoint: server.URL + "/v1/systemone", Model: "shadow-fixture"}}}
	a.shadowCtx = ctx
	a.mgr = &databases.Manager{EvolvingMemory: store}
	settings := config.EvolvingMemoryConfig{Enabled: true, ShadowWriteClassification: true}
	require.NoError(t, a.configureShadowWrites(settings))
	t.Cleanup(func() {
		if a.shadowWrites != nil {
			a.shadowWrites.stop()
		}
	})
	worker := a.shadowWrites
	require.NoError(t, a.configureShadowWrites(settings))
	require.Same(t, worker, a.shadowWrites)
	save()
	// The retry response deliberately disagrees with the verified procedure.
	require.Eventually(t, func() bool {
		var result string
		return db.QueryRowContext(ctx, "SELECT result FROM memory_shadow_jobs WHERE result IS NOT NULL").Scan(&result) == nil
	}, 10*time.Second, 20*time.Millisecond)
	require.Equal(t, int32(2), calls.Load())
	for range 2 {
		r := <-requests
		require.NotContains(t, r, "pilot@example.org")
		require.Contains(t, r, "[REDACTED_EMAIL]")
		require.Contains(t, r, "reusable_lesson")
	}
	var result string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT result FROM memory_shadow_jobs").Scan(&result))
	require.Contains(t, result, "episodic")
	require.Contains(t, result, "unsupported_claim")
	require.Equal(t, baseline, capture(), "complete provider message array must be unchanged by the shadow judgment")
	settings.ShadowWriteClassification = false
	require.NoError(t, a.configureShadowWrites(settings))
	require.Nil(t, a.shadowWrites)
	entry.Summary = "change while shadow mode is paused"
	save()
	var queued int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM memory_shadow_jobs").Scan(&queued))
	require.Zero(t, queued, "paused mode does not enqueue new revisions")
}

func TestShadowWriteSettingsApplyWithoutRestart(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	path := filepath.Join(dir, "config.yaml")
	t.Setenv("MANIFOLD_CONFIG", path)
	t.Setenv("MANIFOLD_CONFIG_PATH", path)
	require.NoError(t, os.WriteFile(path, []byte("memory:\n  enabled: true\n  evolving:\n    shadowWriteClassification: false\n"), 0600))
	cfg, err := config.Load()
	require.NoError(t, err)
	db, err := sqlitep.Open(t.Context(), sqlitep.Config{Path: filepath.Join(dir, "pilot.db"), WAL: true, MaxOpenConns: 1})
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, databases.NewSQLiteChatStore(db).Init(t.Context()))
	a := &app{cfg: &cfg, shadowCtx: t.Context(), mgr: &databases.Manager{EvolvingMemory: databases.NewSQLiteEvolvingMemoryStore(db)}}
	defer func() {
		if a.shadowWrites != nil {
			a.shadowWrites.stop()
		}
	}()
	for _, enabled := range []bool{true, false} {
		patch := fmt.Sprintf(`{"configPatch":{"memory":{"evolving":{"shadowWriteClassification":%t}}}}`, enabled)
		rec := httptest.NewRecorder()
		a.agentdConfigHandler()(rec, httptest.NewRequest(http.MethodPatch, "/api/config/agentd", strings.NewReader(patch)))
		require.Equal(t, 200, rec.Code)
		require.Empty(t, rec.Header().Get("X-Needs-Restart"))
		require.Equal(t, enabled, a.shadowWrites != nil)
		require.Equal(t, enabled, a.currentAgentdSettings().ServerConfig.Memory.Evolving.ShadowWriteClassification)
		reloaded, err := config.Load()
		require.NoError(t, err)
		require.Equal(t, enabled, reloaded.EvolvingMemory.ShadowWriteClassification)
	}
}
