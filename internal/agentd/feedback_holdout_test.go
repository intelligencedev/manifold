//go:build memorypilot

package agentd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"manifold/internal/judgment"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/require"
)

type feedbackCase struct{ Name, Prior, Followup, Target, Relation string }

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
