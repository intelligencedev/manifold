package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/config"
	"manifold/internal/persistence/databases"
)

func TestBeliefsRewordAndSources(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store := databases.NewMemoryBeliefStore()
	scope, err := store.EnsureScope(ctx, belief.Scope{TenantID: systemUserID, Kind: belief.ScopeKindProject, Path: "project"})
	require.NoError(t, err)
	episode, err := store.UpsertEpisode(ctx, belief.Episode{
		TenantID: systemUserID, ScopeID: scope.ID, SessionID: "chat-1", AgentRole: "coder", StartedAt: time.Now().UTC(),
	})
	require.NoError(t, err)
	candidate, err := store.RecordCandidate(ctx, belief.CandidateRecord{
		TenantID: systemUserID, EpisodeID: episode.ID, ScopeID: scope.ID,
		Statement: "check rendering", StatementHash: belief.StatementHash("check rendering"),
		Kind: belief.BeliefKindProcedure, Enforcement: belief.EnforcementPrompt, Polarity: belief.EvidencePolarityFor,
		Confidence: 0.6, SourceQuality: 0.7, ReviewState: belief.ReviewStateNeedsReview,
		EvidenceNote: "A blank canvas was reported as done.", ValidationStatus: belief.CandidateValidationQueued,
	})
	require.NoError(t, err)
	router := newRouter(&app{cfg: &config.Config{}, mgr: &databases.Manager{Belief: store, Graph: databases.NewMemoryGraph()}})
	call := func(method, path, body string, wantStatus int, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body)))
		require.Equal(t, wantStatus, rec.Code, rec.Body.String())
		if out != nil {
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), out))
		}
	}

	var from []beliefSource
	call(http.MethodGet, "/api/beliefs/sources?episode_id=missing,"+episode.ID, "", http.StatusOK, &from)
	require.Len(t, from, 1)
	require.Equal(t, "chat-1", from[0].SessionID)
	call(http.MethodPost, "/api/beliefs/sources", "", http.StatusMethodNotAllowed, nil)

	path := "/api/beliefs/candidates/" + candidate.ID + "/accept"
	call(http.MethodPost, path, `{"statement":`, http.StatusBadRequest, nil)
	var kept struct {
		Belief belief.Belief `json:"belief"`
	}
	call(http.MethodPost, path, `{"statement":"Check rendering with a screenshot."}`, http.StatusOK, &kept)
	require.Contains(t, kept.Belief.Statement, "with a screenshot")
	require.Equal(t, belief.BeliefKindProcedure, kept.Belief.Kind)

	supersede := "/api/beliefs/" + kept.Belief.ID + "/supersede"
	call(http.MethodPost, supersede, `{"statement":" "}`, http.StatusBadRequest, nil)
	var reworded belief.Belief
	call(http.MethodPost, supersede, `{"statement":"Look at a screenshot before saying it works."}`, http.StatusOK, &reworded)
	require.Equal(t, kept.Belief.Kind, reworded.Kind)
	require.Equal(t, kept.Belief.Enforcement, reworded.Enforcement)
	require.InDelta(t, kept.Belief.Confidence, reworded.Confidence, 0.001)
	require.Equal(t, kept.Belief.EvidenceFor, reworded.EvidenceFor)
	require.Equal(t, belief.ReviewStateOperatorApproved, reworded.ReviewState)

	var detail struct {
		Sources []beliefSource `json:"sources"`
	}
	call(http.MethodGet, "/api/beliefs/"+reworded.ID, "", http.StatusOK, &detail)
	require.Len(t, detail.Sources, 1)
	require.Equal(t, "coder", detail.Sources[0].Agent)
	require.Equal(t, "A blank canvas was reported as done.", detail.Sources[0].Note)
	require.Equal(t, belief.EvidencePolarityFor, detail.Sources[0].Polarity)
}
