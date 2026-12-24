package agentd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/observability"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
)

func TestAgentTrialRunsTheDraftAndKeepsNothing(t *testing.T) {
	t.Parallel()
	var gotBody, gotKey string
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotBody, gotKey = string(body), r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"It compares paths.","tool_calls":[]}}]}`))
	}))
	t.Cleanup(model.Close)

	a := newAgentTestApp(t, model.URL, nil)
	a.specStore = databases.NewMemoryAgentsStore()
	saved := persist.Agent{Name: "debugger", Provider: "openai", BaseURL: model.URL, APIKey: "saved-key", Model: "old", System: "The saved way."}
	_, err := a.specStore.Upsert(t.Context(), systemUserID, saved)
	require.NoError(t, err)

	draft := saved
	draft.APIKey, draft.Model, draft.System, draft.Paused = observability.RedactedValue, "new", "The edited way.", true
	body, err := json.Marshal(agentTrialRequest{Agent: draft, Question: " Why does it fail? "})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	a.agentTrialHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/agent-trials", strings.NewReader(string(body))))

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "It compares paths.")
	require.Contains(t, gotBody, "The edited way.")
	require.Contains(t, gotBody, `"new"`)
	require.NotContains(t, gotBody, "The saved way.")
	require.Equal(t, "Bearer saved-key", gotKey)

	kept, _, err := a.specStore.GetByName(t.Context(), systemUserID, "debugger")
	require.NoError(t, err)
	require.Equal(t, "The saved way.", kept.System)
	require.Equal(t, "old", kept.Model)
}

func TestAgentTrialNeverSendsASavedKeyToAnotherAddress(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://saved.invalid", nil)
	a.specStore = databases.NewMemoryAgentsStore()
	saved := persist.Agent{Name: "debugger", Provider: "openai", BaseURL: "http://saved.invalid", APIKey: "saved-key", Model: "m"}
	_, err := a.specStore.Upsert(t.Context(), systemUserID, saved)
	require.NoError(t, err)
	var gotKey string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	t.Cleanup(other.Close)
	draft := saved
	draft.APIKey, draft.BaseURL = observability.RedactedValue, other.URL
	body, err := json.Marshal(agentTrialRequest{Agent: draft, Question: "hello"})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	a.agentTrialHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/agent-trials", strings.NewReader(string(body))))
	require.NotContains(t, gotKey, "saved-key")
}

func TestAgentTrialRefusesWhatItCannotRun(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://model.invalid", []config.AgentConfig{})
	a.specStore = databases.NewMemoryAgentsStore()
	tests := []struct {
		name, method, body string
		code               int
	}{
		{"wrong method", http.MethodGet, "", http.StatusMethodNotAllowed},
		{"not JSON", http.MethodPost, "{", http.StatusBadRequest},
		{"no question", http.MethodPost, `{"agent":{"name":"x","model":"m"}}`, http.StatusBadRequest},
		{"missing credential", http.MethodPost, `{"question":"hi","agent":{"name":"x","model":"m","apiKeySecret":"gone"}}`, http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			a.agentTrialHandler().ServeHTTP(rec, httptest.NewRequest(tc.method, "/api/agent-trials", strings.NewReader(tc.body)))
			require.Equal(t, tc.code, rec.Code, rec.Body.String())
		})
	}
}

func TestTrialRegistryNamesTheLeadAndUnnamedAgents(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://model.invalid", nil)
	for name, want := range map[string]string{"orchestrator": "orchestrator-edited", "": "new-agent", "coder": "coder"} {
		_, got, err := a.trialRegistry(t.Context(), systemUserID, persist.Agent{Name: name, Provider: "openai", BaseURL: "http://model.invalid", Model: "m"})
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}
