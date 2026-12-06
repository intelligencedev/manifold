package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/prompts"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
)

func TestSavedSummaryInstructionsReachNextCompaction(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(config.EnvConfigPath, path)
	require.NoError(t, os.WriteFile(path, []byte("summary:\n  enabled: true\n"), 0600))
	cfg := &config.Config{ConfigPath: path, Summary: config.SummaryConfig{Enabled: true}}
	a := &app{cfg: cfg}
	store := databases.NewSQLiteChatStore(openAgentdTestSQLite(t))
	provider := &recordingProvider{resp: llm.Message{Role: "assistant", Content: "condensed handoff"}}
	require.NoError(t, a.initChatMemory(cfg, databases.Manager{Chat: store, SpecialistActivity: databases.NewMemorySpecialistActivityStore(), LLMRequests: databases.NewMemoryLLMRequestStore(store)}, provider, "test"))
	session, err := store.CreateSession(ctx, nil, "summary instructions")
	require.NoError(t, err)
	manager := a.chatMemory
	handler := a.agentdConfigHandler()
	compact := func(want string) {
		t.Helper()
		require.NoError(t, store.AppendMessages(ctx, nil, session.ID, []persistence.ChatMessage{{Role: "user", Content: "Preserve the release notes."}}, "", ""))
		result, err := manager.CompactSession(ctx, nil, session.ID, nil, "", memory.SummaryPolicy{})
		require.NoError(t, err)
		require.True(t, result.Triggered)
		require.True(t, strings.HasPrefix(provider.lastMessages[0].Content, want+"\n"))
	}
	compact(prompts.DefaultSummaryInstructions)
	for _, value := range []string{"Keep exact release identifiers.", ""} {
		body, err := json.Marshal(map[string]string{"summaryInstructions": value})
		require.NoError(t, err)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, httptest.NewRequest(http.MethodPatch, "/api/config/agentd", strings.NewReader(string(body))))
		require.Equal(t, http.StatusOK, resp.Code)
		require.Empty(t, resp.Header().Get("X-Needs-Restart"))
		require.Same(t, manager, a.chatMemory)
		var settings struct {
			SummaryInstructions string         `json:"summaryInstructions"`
			PromptDefaults      promptDefaults `json:"promptDefaults"`
		}
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &settings))
		require.Equal(t, value, settings.SummaryInstructions)
		require.Equal(t, prompts.DefaultSummaryInstructions, settings.PromptDefaults.SummaryInstructions)
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		var stored config.Config
		require.NoError(t, yaml.Unmarshal(raw, &stored))
		require.Equal(t, value, stored.Summary.Instructions)
		require.True(t, stored.Summary.Enabled)
		if value == "" {
			compact(prompts.DefaultSummaryInstructions)
		} else {
			compact(value)
		}
	}
}
