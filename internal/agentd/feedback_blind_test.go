//go:build memorypilot

package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"net"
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

// TestBlindedFeedbackSQLite reads only the reviewer packet. Scoring is offline.
func TestBlindedFeedbackSQLite(t *testing.T) {
	packet := os.Getenv("MANIFOLD_FEEDBACK_PACKET")
	if packet == "" {
		t.Skip("requires a blinded packet and live Decisions endpoint")
	}
	runFeedbackPacket(t, packet, nil, &judgment.Service{})
}

// Both independent reviewers agreed on all 32 labels. Check the stored shadow
// result after inference, keeping the reference answers out of the request.
func TestReviewedFeedbackRegression(t *testing.T) {
	if os.Getenv("MANIFOLD_PILOT_DECISIONS_ENDPOINT") == "" {
		t.Skip("requires live Decisions endpoint")
	}
	const dir = "testdata/blind_feedback/"
	raw, err := os.ReadFile(dir + "reference.json")
	require.NoError(t, err)
	var agreed map[string][2]string
	require.NoError(t, json.Unmarshal(raw, &agreed))
	require.Len(t, agreed, 32)
	runFeedbackPacket(t, dir+"cases.json", agreed, &judgment.Service{})
}

func runFeedbackPacket(t *testing.T, packet string, agreed map[string][2]string, service shadowEvaluator) {
	t.Helper()
	dest := judgment.Destination{Endpoint: os.Getenv("MANIFOLD_PILOT_DECISIONS_ENDPOINT"), Model: os.Getenv("MANIFOLD_PILOT_DECISIONS_MODEL"), Timeout: shadowWriteTimeout}
	require.NotEmpty(t, dest.Endpoint)
	dest.Protocol = decisionProtocol(dest.Endpoint)
	raw, err := os.ReadFile(packet)
	require.NoError(t, err)
	var cases []struct {
		ID, Project, Prior, Followup string
		Facts                        []string
	}
	require.NoError(t, json.Unmarshal(raw, &cases))
	if agreed != nil {
		require.Len(t, cases, len(agreed))
	}
	for _, c := range cases {
		t.Run(c.ID, func(t *testing.T) {
			ctx := t.Context()
			db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "blind.db"), MaxOpenConns: 1})
			require.NoError(t, err)
			defer db.Close()
			chat := databases.NewSQLiteChatStore(db)
			q := chat.(feedbackQueueProvider).FeedbackShadowQueue()
			require.NoError(t, q.EnableShadowWrites(ctx))
			_, err = chat.EnsureSession(ctx, nil, "source", c.Project)
			require.NoError(t, err)
			_, err = chat.SetSessionProject(ctx, nil, "source", c.Project)
			require.NoError(t, err)
			stamp := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
			write := func(id, role, text string) {
				require.NoError(t, chat.AppendMessagesOnce(ctx, nil, "source", []persistence.ChatMessage{{ID: id, Role: role, Content: text, ProjectID: c.Project, CreatedAt: stamp}}, "", ""))
				stamp = stamp.AddDate(0, 0, 1)
			}
			require.Len(t, c.Facts, 3)
			for i, f := range c.Facts {
				write([]string{"a", "b", "c"}[i], "user", f)
			}
			write("reply", "assistant", c.Prior)
			write("follow", "user", c.Followup)
			job, err := q.ClaimShadowWrite(ctx, time.Now(), time.Minute)
			require.NoError(t, err)
			row := map[string]any{"id": c.ID, "status": "no_job"}
			if job != nil {
				require.Equal(t, "follow", job.EntryID)
				var candidates []string
				for _, cand := range job.Feedback {
					candidates = append(candidates, cand.Version)
				}
				row["candidates"] = candidates
				start := time.Now()
				result, callErr := classifyFeedback(ctx, job, dest, service)
				row["ms"] = time.Since(start).Milliseconds()
				if callErr != nil {
					row["status"] = "error"
					row["error"] = callErr.Error()
					var netErr net.Error
					if errors.Is(callErr, context.DeadlineExceeded) || (errors.As(callErr, &netErr) && netErr.Timeout()) {
						row["status"] = "timeout"
					}
				} else {
					saved, err := q.FinishShadowWrite(ctx, job, result)
					require.NoError(t, err)
					require.True(t, saved)
					view, err := chat.(projectInspectorStore).InspectProjectMemory(ctx, nil, "source")
					require.NoError(t, err)
					require.Len(t, view.ShadowFeedback, 1)
					var review feedbackReview
					require.NoError(t, json.Unmarshal(view.ShadowFeedback[0], &review))
					row["status"] = "ok"
					row["target"] = review.Target
					row["relation"] = review.Relation
					row["input"] = review.Usage.InputTokens
					row["output"] = review.Usage.OutputTokens
				}
			}
			b, err := json.Marshal(row)
			require.NoError(t, err)
			t.Logf("BLIND_ROW %s", b)
			if agreed != nil {
				want, exists := agreed[c.ID]
				require.True(t, exists)
				require.Equal(t, "ok", row["status"])
				require.Equal(t, want[0], row["target"], "target version")
				require.Equal(t, want[1], row["relation"], "feedback relation")
			}
		})
	}
}
