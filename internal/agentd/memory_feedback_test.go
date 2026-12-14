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
	"testing"
	"time"

	"manifold/internal/agent"
	"manifold/internal/agent/memory/gym"
	"manifold/internal/config"
	"manifold/internal/judgment"
	"manifold/internal/llm"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"
	"manifold/internal/testhelpers"
	"manifold/internal/tools"

	"github.com/stretchr/testify/require"
)

type feedbackQueueProvider interface {
	FeedbackShadowQueue() databases.ShadowWriteQueue
}
type feedbackCase struct{ Name, Prior, Followup, Target, Relation string }
type fixtureFeedbackEvaluator struct {
	t                *testing.T
	target, relation string
}

func (f fixtureFeedbackEvaluator) Evaluate(_ context.Context, _ judgment.Destination, state any, _ map[string]judgment.Question) (judgment.Response, error) {
	b, _ := json.Marshal(state)
	require.NotContains(f.t, string(b), "out-of-scope-secret")
	target := "none"
	for key, value := range state.(map[string]string) {
		if strings.HasPrefix(key, "c") && f.target != "" && strings.HasPrefix(value, f.target+" (effective ") {
			target = key
			break
		}
	}
	if f.target != "" {
		require.NotEqual(f.t, "none", target)
	}
	return judgment.Response{Model: "fixture", Answers: map[string]judgment.Answer{"target": {Type: judgment.QuestionChoice, Choice: target}, "relation": {Type: judgment.QuestionChoice, Choice: f.relation}}}, nil
}
func TestProjectFeedbackHoldout(t *testing.T) {
	ctx := t.Context()
	raw, err := os.ReadFile("testdata/feedback_holdout.json")
	require.NoError(t, err)
	var cases []feedbackCase
	require.NoError(t, json.Unmarshal(raw, &cases))
	dest := judgment.Destination{Endpoint: os.Getenv("MANIFOLD_PILOT_DECISIONS_ENDPOINT"), Model: os.Getenv("MANIFOLD_PILOT_DECISIONS_MODEL"), Protocol: "systemone", Timeout: shadowWriteTimeout}
	dest.Protocol = decisionProtocol(dest.Endpoint)
	var service judgment.Service
	var targets, relations, wrongTargets, falseConfirm, falseCorrect, abstain, input, output int
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "test.db"), MaxOpenConns: 1})
			require.NoError(t, err)
			defer db.Close()
			chat := databases.NewSQLiteChatStore(db)
			q := chat.(feedbackQueueProvider).FeedbackShadowQueue()
			require.NoError(t, q.EnableShadowWrites(ctx))
			_, err = chat.EnsureSession(ctx, nil, "source", "Birch")
			require.NoError(t, err)
			_, err = chat.SetSessionProject(ctx, nil, "source", "p")
			require.NoError(t, err)
			stamp := time.Now().Add(-time.Hour)
			write := func(id, role, text, project string) {
				stamp = stamp.Add(time.Second)
				require.NoError(t, chat.AppendMessagesOnce(ctx, nil, "source", []persistence.ChatMessage{{ID: id, Role: role, Content: text, ProjectID: project, CreatedAt: stamp}}, "", ""))
			}
			write("old", "user", "Project fact: build lane is cedar.", "p")
			write("lane", "user", "The build lane changed from cedar to fennel.", "p")
			write("suite", "user", "Project fact: smoke suite is iris.", "p")
			write("foreign", "user", "Project fact: build lane is out-of-scope-secret.", "other")
			write("reply", "assistant", c.Prior, "p")
			write("follow", "user", c.Followup, "p")
			job, err := q.ClaimShadowWrite(ctx, time.Now(), time.Minute)
			require.NoError(t, err)
			require.NotNil(t, job)
			expectedFact := ""
			for _, v := range job.Feedback {
				require.NotEqual(t, "foreign", v.Version)
				if v.Version == c.Target {
					expectedFact = v.Property + " = " + v.Value
				}
			}
			if c.Target != "" {
				require.NotEmpty(t, expectedFact)
			}
			var evaluator shadowEvaluator = fixtureFeedbackEvaluator{t, expectedFact, c.Relation}
			if dest.Endpoint != "" {
				evaluator = &service
			}
			result, err := classifyFeedback(ctx, job, dest, evaluator)
			require.NoError(t, err)
			saved, err := q.FinishShadowWrite(ctx, job, result)
			require.NoError(t, err)
			require.True(t, saved)
			view, err := chat.(projectInspectorStore).InspectProjectMemory(ctx, nil, "source")
			require.NoError(t, err)
			require.Len(t, view.ShadowFeedback, 1)
			var r feedbackReview
			require.NoError(t, json.Unmarshal(view.ShadowFeedback[0], &r))
			if r.Target == c.Target {
				targets++
			} else if r.Target != "" {
				wrongTargets++
			}
			if r.Relation == c.Relation {
				relations++
			}
			if r.Relation == "confirms" && (r.Target != c.Target || r.Relation != c.Relation) {
				falseConfirm++
			}
			if r.Relation == "corrects" && (r.Target != c.Target || r.Relation != c.Relation) {
				falseCorrect++
			}
			if r.Target == "" {
				abstain++
			}
			input += r.Usage.InputTokens
			output += r.Usage.OutputTokens
			t.Logf("expected=(%s,%s) observed=(%s,%s) input=%d output=%d queue_ms=%d decision_ms=%d", c.Target, c.Relation, r.Target, r.Relation, r.Usage.InputTokens, r.Usage.OutputTokens, r.QueueMs, r.DecisionMs)
		})
	}
	t.Logf("cases=%d target_correct=%d relation_correct=%d wrong_assignments=%d false_confirmations=%d false_corrections=%d abstentions=%d reported_tokens=%d/%d", len(cases), targets, relations, wrongTargets, falseConfirm, falseCorrect, abstain, input, output)
	if dest.Endpoint == "" {
		require.Equal(t, len(cases), targets)
		require.Equal(t, len(cases), relations)
	}
}

type feedbackPromptCapture struct {
	llm.Provider
	messages []llm.Message
}

func (p *feedbackPromptCapture) Chat(ctx context.Context, m []llm.Message, s []llm.ToolSchema, model string) (llm.Message, error) {
	p.messages = append([]llm.Message(nil), m...)
	return p.Provider.Chat(ctx, m, s, model)
}

func TestFeedbackShadowPromptParity(t *testing.T) {
	ctx := t.Context()
	cfg := sqlitep.Config{Path: filepath.Join(t.TempDir(), "parity.db"), MaxOpenConns: 2, WAL: true, BusyTimeoutMs: 5000}
	db, err := sqlitep.Open(ctx, cfg)
	require.NoError(t, err)
	defer func() { db.Close() }()
	chat := databases.NewSQLiteChatStore(db)
	_, err = chat.EnsureSession(ctx, nil, "s", "Birch")
	require.NoError(t, err)
	_, err = chat.SetSessionProject(ctx, nil, "s", "p")
	require.NoError(t, err)
	msgs := []persistence.ChatMessage{{ID: "v", Role: "user", Content: "Project fact: gate is amber.", ProjectID: "p"}, {ID: "a", Role: "assistant", Content: "Your gate is amber.", ProjectID: "p"}, {ID: "u", Role: "user", Content: "That one is actually cobalt.", ProjectID: "p"}}
	// Identical source history in two databases; only one writer enables shadow.
	baseDB, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "baseline.db"), MaxOpenConns: 2})
	require.NoError(t, err)
	defer baseDB.Close()
	control := databases.NewSQLiteChatStore(baseDB)
	_, err = control.EnsureSession(ctx, nil, "s", "Birch")
	require.NoError(t, err)
	stamp := time.Now().Add(-time.Hour)
	for i := range msgs {
		msgs[i].CreatedAt = stamp.Add(time.Duration(i) * time.Second)
	}
	require.NoError(t, control.AppendMessages(ctx, nil, "s", msgs, "", ""))
	q := chat.(feedbackQueueProvider).FeedbackShadowQueue()
	require.NoError(t, q.EnableShadowWrites(ctx))
	require.NoError(t, chat.AppendMessages(ctx, nil, "s", msgs, "", ""))
	// Pending work from the previous question version survives an upgrade.
	_, err = db.Exec("UPDATE feedback_shadow_jobs SET questions='project-feedback-v1' WHERE message='u'")
	require.NoError(t, err)
	clock := time.Now()
	job, err := q.ClaimShadowWrite(ctx, clock, time.Second)
	require.NoError(t, err)
	require.NotNil(t, job)
	require.NoError(t, q.RetryShadowWrite(ctx, job, clock))
	job, err = q.ClaimShadowWrite(ctx, clock, time.Second)
	require.NoError(t, err)
	require.NotNil(t, job)
	require.NoError(t, db.Close())
	db, err = sqlitep.Open(ctx, cfg)
	require.NoError(t, err)
	chat = databases.NewSQLiteChatStore(db)
	q = chat.(feedbackQueueProvider).FeedbackShadowQueue()
	require.NoError(t, q.EnableShadowWrites(ctx))
	recovered, err := q.ClaimShadowWrite(ctx, clock.Add(2*time.Second), time.Minute)
	require.NoError(t, err)
	require.NotNil(t, recovered)
	require.Equal(t, job.Revision, recovered.Revision)
	require.Equal(t, 3, recovered.Attempts)
	result, err := classifyFeedback(ctx, recovered, judgment.Destination{}, fixtureFeedbackEvaluator{t, "gate = amber", "corrects"})
	require.NoError(t, err)
	saved, err := q.FinishShadowWrite(ctx, job, result)
	require.NoError(t, err)
	require.False(t, saved)
	saved, err = q.FinishShadowWrite(ctx, recovered, result)
	require.NoError(t, err)
	require.True(t, saved)
	reader := pilotOrchestrator()
	if reader == nil {
		reader = &testhelpers.FakeProvider{Resp: llm.Message{Role: "assistant", Content: "amber"}}
	}
	ask := func(store persistence.ChatStore, id string) []llm.Message {
		_, err := store.EnsureSession(ctx, nil, id, id)
		require.NoError(t, err)
		a := &app{cfg: &config.Config{}}
		svc := a.newZeroMemService(store, config.EmbeddingConfig{}, false, config.ZeroMemConfig{Mode: "off", RetrievalPolicy: "retrieval-only"})
		require.NoError(t, svc.syncUser(ctx, 0))
		env, err := gym.NewEnv(ctx, gym.Scenario{Seed: gym.Seed{ZeroMem: svc}}, gym.DefaultKnobs())
		require.NoError(t, err)
		capture := &feedbackPromptCapture{Provider: reader}
		eng := agent.Engine{LLM: capture, Memory: env.Runtime, ProjectID: "p", SessionID: id, MaxSteps: 1, AgentRole: "orchestrator", Tools: tools.NewRegistry(), System: "Return only the value of the current project record called gate; use UNKNOWN if no such record exists."}
		ans, err := eng.Run(ctx, "What is the current gate?", nil)
		require.NoError(t, err)
		if id == "before" {
			encoded, err := json.Marshal(capture.messages)
			require.NoError(t, err)
			require.Contains(t, string(encoded), "gate = amber")
			require.NotContains(t, string(encoded), databases.FeedbackQuestionVersion)
			require.NotContains(t, string(encoded), "cobalt")
			require.Equal(t, "amber", strings.ToLower(strings.TrimSpace(ans)))
		}
		t.Logf("fresh session %s reply=%s", id, ans)
		return capture.messages
	}
	require.Equal(t, ask(control, "before"), ask(chat, "before"))
	// Delete the source on both arms and retain the same follow-up transcript.
	for _, s := range []persistence.ChatStore{control, chat} {
		require.NoError(t, s.DeleteMessage(ctx, nil, "s", "v"))
	}
	var count int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM feedback_shadow_jobs").Scan(&count))
	require.Zero(t, count)
	saved, err = q.FinishShadowWrite(ctx, recovered, result)
	require.NoError(t, err)
	require.False(t, saved)
	require.Equal(t, ask(control, "after"), ask(chat, "after"))
}

func TestFeedbackWorkerDeletesInflightJudgment(t *testing.T) {
	ctx := t.Context()
	db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "worker.db"), WAL: true, MaxOpenConns: 3, BusyTimeoutMs: 5000})
	require.NoError(t, err)
	defer db.Close()
	chat := databases.NewSQLiteChatStore(db)
	now := time.Now().Add(-time.Hour)
	add := func(owner *int64, session, id, role, content string) {
		now = now.Add(time.Second)
		require.NoError(t, chat.AppendMessagesOnce(ctx, owner, session, []persistence.ChatMessage{{ID: id, ProjectID: "project", Role: role, Content: content, CreatedAt: now}}, "", ""))
	}
	owner := int64(91)
	for session, user := range map[string]*int64{"one": nil, "two": &owner} {
		_, err := chat.EnsureSession(ctx, user, session, "Birch")
		require.NoError(t, err)
		_, err = chat.SetSessionProject(ctx, user, session, "project")
		require.NoError(t, err)
	}
	add(&owner, "two", "other", "user", "Project fact: gate is out-of-scope-secret.")
	add(nil, "one", "fact", "user", "Project fact: gate is amber.")
	started := make(chan string, 1)
	release := make(chan struct{})
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		raw, _ := io.ReadAll(r.Body)
		started <- string(raw)
		select {
		case <-r.Context().Done():
			return
		case <-release:
		}
		fmt.Fprint(w, `{"model":"fixture","answers":{"target":{"type":"choice","choice":"c1","confidence":1,"probabilities":{"c1":1}},"relation":{"type":"choice","choice":"confirms","confidence":1,"probabilities":{"confirms":1}}}}`)
	}))
	defer srv.Close()
	a := &app{chatStore: chat, shadowCtx: ctx, cfg: &config.Config{Decisions: config.DecisionsConfig{Endpoint: srv.URL + "/v1/systemone", Model: "fixture"}}, mgr: &databases.Manager{EvolvingMemory: databases.NewSQLiteEvolvingMemoryStore(db)}}
	settings := config.EvolvingMemoryConfig{Enabled: true, ShadowWriteClassification: true}
	require.NoError(t, a.configureShadowWrites(settings))
	defer func() {
		if a.shadowWrites != nil {
			a.shadowWrites.stop()
		}
	}()
	add(nil, "one", "reply", "assistant", "The gate is amber.")
	add(nil, "one", "follow", "user", "Yes, it matched, said user@example.org.")
	select {
	case raw := <-started:
		require.Contains(t, raw, "[REDACTED_EMAIL]")
		require.NotContains(t, raw, "user@example.org")
		require.NotContains(t, raw, "out-of-scope-secret")
	case <-time.After(5 * time.Second):
		t.Fatal("feedback worker never called Decisions")
	}
	require.NoError(t, chat.DeleteMessage(ctx, nil, "one", "fact"))
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("feedback call did not return")
	}
	settings.ShadowWriteClassification = false
	require.NoError(t, a.configureShadowWrites(settings))
	add(nil, "one", "fact2", "user", "Project fact: gate is blue.")
	add(nil, "one", "reply2", "assistant", "The gate is blue.")
	add(nil, "one", "follow2", "user", "Actually, violet.")
	var count int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM feedback_shadow_jobs").Scan(&count))
	require.Zero(t, count)
}
