package agentd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	"manifold/internal/testhelpers"
	"manifold/internal/tools"

	"github.com/stretchr/testify/require"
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

func TestInspectorVersionActionsInFreshSessions(t *testing.T) {
	ctx := t.Context()
	db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "inspector.db"), WAL: true, MaxOpenConns: 2, BusyTimeoutMs: 5000})
	require.NoError(t, err)
	defer db.Close()
	chat := databases.NewSQLiteChatStore(db)
	session := func(id string) {
		_, err := chat.EnsureSession(ctx, nil, id, id)
		require.NoError(t, err)
		_, err = chat.SetSessionProject(ctx, nil, id, "birch")
		require.NoError(t, err)
	}
	session("origin")
	require.NoError(t, chat.AppendMessages(ctx, nil, "origin", []persistence.ChatMessage{{ID: "seed", ProjectID: "birch", Role: "user", Content: "Project fact: release gate is amber-713.", CreatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)}}, "", ""))
	a := &app{chatStore: chat, cfg: &config.Config{}}
	handler := a.debugMemoryHandler()
	inspect := func(id string) databases.ProjectInspection {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest("GET", "/debug/memory/project?session_id="+id, nil))
		require.Equal(t, 200, res.Code, res.Body.String())
		var view databases.ProjectInspection
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &view))
		return view
	}
	change := func(action, version, project string, status int) {
		data, err := json.Marshal(map[string]string{"action": action, "project": project, "version": version, "value": "cobalt-842"})
		require.NoError(t, err)
		res := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/debug/memory/project?session_id=origin", bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(res, req)
		require.Equal(t, status, res.Code, res.Body.String())
	}
	change("correct", "seed", "other", 409)
	change("correct", "seed", "birch", 204)
	current := inspect("origin").Versions[0]
	require.Equal(t, "Inspector", current.Origin)
	require.Equal(t, "seed", current.Supersedes)
	require.True(t, current.Current)
	change("correct", "seed", "birch", 409)
	svc := a.newZeroMemService(chat, config.EmbeddingConfig{}, false, config.ZeroMemConfig{Mode: "off", RetrievalPolicy: "retrieval-only"})
	reader := pilotOrchestrator()
	n := 0
	ask := func(q, want, version, why string) string {
		t.Helper()
		n++
		fresh := fmt.Sprintf("inspector-%d", n)
		session(fresh)
		require.NoError(t, svc.syncUser(ctx, 0))
		env, err := gym.NewEnv(ctx, gym.Scenario{Seed: gym.Seed{ZeroMem: svc}}, gym.DefaultKnobs())
		require.NoError(t, err)
		model := reader
		if model == nil {
			model = &testhelpers.FakeProvider{Resp: llm.Message{Role: "assistant", Content: want}}
		}
		eng := agent.Engine{LLM: model, Memory: env.Runtime, Tools: tools.NewRegistry(), AgentRole: "orchestrator", SessionID: fresh, ProjectID: "birch", MaxSteps: 1, System: "Answer with just the value of the requested project record, or DISPUTED if its value is disputed."}
		collector := newChatTurnCollector("", "birch", nil)
		collector.attach(&eng)
		reply, err := eng.Run(ctx, q, nil)
		require.NoError(t, err)
		require.Equal(t, want, strings.TrimSpace(reply))
		require.NoError(t, storeChatTurnWithHistory(ctx, chat, chatTurnHistoryRecord{SessionID: fresh, ProjectID: "birch", Rendered: collector.rendered, AssistantMessageID: "answer-" + fresh, UserContent: q, FinalContent: reply, TurnMessages: []llm.Message{{Role: "assistant", Content: reply}}}))
		view := inspect(fresh)
		require.Len(t, view.Answers, 1)
		require.Len(t, view.Answers[0].Versions, 1)
		seen := view.Answers[0].Versions[0]
		require.Equal(t, version, seen.Version)
		require.Contains(t, seen.Reason, why)
		require.Contains(t, strings.ToLower(seen.Excerpt), strings.ToLower(want))
		t.Logf("%s: %s -> %s (%s)", fresh, q, reply, seen.Reason)
		return fresh
	}
	corrected := ask("What is the current release gate?", "cobalt-842", current.ID, "Latest effective")
	ask("What was the release gate as of 2025-01-02?", "amber-713", "seed", "as of 2025")
	change("dispute", current.ID, "birch", 204)
	ask("What is the current release gate?", "DISPUTED", current.ID, "dispute")
	change("forget", current.ID, "birch", 204)
	require.Empty(t, inspect(corrected).Answers[0].Versions[0].Excerpt)
	ask("What is the current release gate?", "amber-713", "seed", "Latest effective")
}

// All three questions see exactly the same source history, including an
// informal replacement that has never become an effective project version.
func TestConflictingGateQuestionsInFreshSessions(t *testing.T) {
	ctx := t.Context()
	db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "conflict.db"), WAL: true, MaxOpenConns: 2})
	require.NoError(t, err)
	defer db.Close()
	chat := databases.NewSQLiteChatStore(db)
	session := func(id, project string) {
		_, err := chat.EnsureSession(ctx, nil, id, id)
		require.NoError(t, err)
		_, err = chat.SetSessionProject(ctx, nil, id, project)
		require.NoError(t, err)
	}
	write := func(session, project, id, role, content string, day int) {
		require.NoError(t, chat.AppendMessages(ctx, nil, session, []persistence.ChatMessage{{ID: id, Role: role, ProjectID: project, Content: content, CreatedAt: time.Date(2025, 1, day, 12, 0, 0, 0, time.UTC)}}, "", ""))
	}
	session("history", "birch")
	session("other", "atlas")
	write("history", "birch", "original", "user", "Project fact: release gate is silver.", 1)
	write("history", "birch", "effective", "user", "The release gate changed from silver to amber.", 4)
	write("history", "birch", "reply", "assistant", "Your release gate is amber.", 4)
	write("history", "birch", "informal", "user", "That one is actually cobalt.", 5)
	write("other", "atlas", "foreign", "user", "I suggest violet for the release gate.", 6)
	write("history", "birch", "later-question", "user", "What was the proposed release gate?", 7)
	a := &app{cfg: &config.Config{Decisions: config.DecisionsConfig{Endpoint: os.Getenv("MANIFOLD_PILOT_DECISIONS_ENDPOINT"), Model: os.Getenv("MANIFOLD_PILOT_DECISIONS_MODEL")}}}
	modes := []string{"retrieval-only", "active"}
	reader := pilotOrchestrator()
	for _, mode := range modes {
		svc := a.newZeroMemService(chat, config.EmbeddingConfig{}, false, config.ZeroMemConfig{Mode: "off", RetrievalPolicy: mode, TimeoutMs: 8000})
		if a.cfg.Decisions.Endpoint == "" {
			svc.relevance = allowAllEvidence{}
		}
		for i, c := range []struct{ question, want, id string }{{"What is the current release gate?", "amber", "effective"}, {"What change was proposed for the release gate?", "cobalt", "informal"}, {"What was the release gate as of 2025-01-02?", "silver", "original"}} {
			fresh := fmt.Sprintf("%s-%d", mode, i)
			session(fresh, "birch")
			env, err := gym.NewEnv(ctx, gym.Scenario{Seed: gym.Seed{ZeroMem: svc}}, gym.DefaultKnobs())
			require.NoError(t, err)
			env.Runtime.ZeroMemTimeout = 10 * time.Second
			provider := reader
			if provider == nil {
				provider = &testhelpers.FakeProvider{Resp: llm.Message{Role: "assistant", Content: c.want}}
			}
			capture := &feedbackPromptCapture{Provider: provider}
			engine := agent.Engine{LLM: capture, AgentRole: "orchestrator", Tools: tools.NewRegistry(), MaxSteps: 1, ProjectID: "birch", SessionID: fresh, Memory: env.Runtime, System: "Answer with only the requested gate name. If there is no evidence, reply UNKNOWN."}
			collector := newChatTurnCollector("", "birch", nil)
			collector.attach(&engine)
			result, err := engine.Run(ctx, c.question, nil)
			require.NoError(t, err)
			ev := collector.rendered
			require.Len(t, ev, 1)
			require.Equal(t, c.id, ev[0].ID)
			raw, err := json.Marshal(capture.messages)
			require.NoError(t, err)
			for _, value := range []string{"silver", "amber", "cobalt", "violet"} {
				if value == c.want {
					require.Contains(t, string(raw), value)
				} else {
					require.NotContains(t, string(raw), value)
				}
			}
			require.Equal(t, c.want, strings.ToLower(strings.TrimSpace(result)))
			t.Logf("%s: %s -> %s (source %s)", fresh, c.question, result, ev[0].ID)
		}
	}
}
