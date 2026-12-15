package databases

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/artifact"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/decision"
	"manifold/internal/config"
	"manifold/internal/persistence"
	"manifold/internal/secrets"
)

// These suites hold the memory stores, which tests elsewhere stand on, to the
// behavior of the SQLite stores the desktop app uses.

func TestNamedSecretStoresAgree(t *testing.T) {
	t.Parallel()
	codec, err := secrets.NewCodec([]byte("contract-test-key-00000000000000"))
	require.NoError(t, err)
	for name, store := range map[string]persistence.NamedSecretsStore{
		"memory": NewMemoryNamedSecretsStore(),
		"sqlite": NewSQLiteNamedSecretsStoreWithCodec(openTestSQLite(t), codec),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			_, err := store.Upsert(ctx, 1, persistence.NamedSecret{Name: "EMPTY"}, " ")
			require.ErrorContains(t, err, "value required")

			first, err := store.Upsert(ctx, 1, persistence.NamedSecret{Name: "ZULU", Description: "last"}, "z-value")
			require.NoError(t, err)
			_, err = store.Upsert(ctx, 1, persistence.NamedSecret{Name: "ALPHA"}, "a-value")
			require.NoError(t, err)
			_, err = store.Upsert(ctx, 2, persistence.NamedSecret{Name: "ZULU"}, "other owner")
			require.NoError(t, err)

			listed, err := store.List(ctx, 1)
			require.NoError(t, err)
			require.Len(t, listed, 2)
			require.Equal(t, []string{"ALPHA", "ZULU"}, []string{listed[0].Name, listed[1].Name})
			for _, secret := range listed {
				require.True(t, secret.HasValue)
				require.Empty(t, secret.Value, "a listing must not carry plaintext")
			}

			// A description edit sends no value and must keep the stored one.
			edited, err := store.Upsert(ctx, 1, persistence.NamedSecret{Name: "ZULU", Description: "edited"}, "")
			require.NoError(t, err)
			require.Equal(t, first.ID, edited.ID)
			got, ok, err := store.Get(ctx, 1, " ZULU ")
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "edited", got.Description)
			require.Empty(t, got.Value)
			value, ok, err := store.GetValue(ctx, 1, "ZULU")
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "z-value", value)

			require.NoError(t, store.Delete(ctx, 1, "ALPHA"))
			require.NoError(t, store.Delete(ctx, 1, "ALPHA"), "deleting twice is harmless")
			_, ok, err = store.Get(ctx, 1, "ALPHA")
			require.NoError(t, err)
			require.False(t, ok)
			added, err := store.Upsert(ctx, 1, persistence.NamedSecret{Name: "BRAVO"}, "b-value")
			require.NoError(t, err)
			require.NotEqual(t, first.ID, added.ID, "a new secret must not take a live secret's id")

			require.NoError(t, store.Delete(ctx, 1, "ZULU"))
			value, ok, err = store.GetValue(ctx, 2, "ZULU")
			require.NoError(t, err)
			require.True(t, ok, "another owner's secret survives")
			require.Equal(t, "other owner", value)
		})
	}
}

func TestArtifactStoresAgree(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]artifact.Store{
		"memory": NewMemoryArtifactStore(), "sqlite": NewSQLiteArtifactStore(openTestSQLite(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
			put := func(tenant int64, kind artifact.ArtifactKind, external, title string, captured time.Time) artifact.Artifact {
				t.Helper()
				item, err := store.UpsertArtifact(ctx, artifact.Artifact{TenantID: tenant, Kind: kind, ExternalID: external, Title: title, Excerpt: title + " body", CapturedAt: captured, Metadata: map[string]any{"title": title}})
				require.NoError(t, err)
				return item
			}
			second := put(1, "commit", "abc", "Second revision", at.Add(time.Hour))
			first := put(1, "commit", "abc", "First revision", at)
			doc := put(1, "document", "guide", "Deploy guide", at.Add(2*time.Hour))
			put(2, "commit", "abc", "First revision", at)

			again := put(1, "commit", "abc", "First revision", at.Add(9*time.Hour))
			require.Equal(t, first.ID, again.ID, "the same content is one artifact")
			require.True(t, again.CapturedAt.Equal(at.Add(9*time.Hour)), "seeing it again refreshes the capture")
			put(1, "commit", "abc", "First revision", at)

			revisions, err := store.FindByExternalID(ctx, 1, "commit", " abc ")
			require.NoError(t, err)
			require.Len(t, revisions, 2)
			require.Equal(t, []string{first.ID, second.ID}, []string{revisions[0].ID, revisions[1].ID})

			got, ok, err := store.GetArtifact(ctx, 1, doc.ID)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, map[string]any{"title": "Deploy guide"}, got.Metadata)
			_, ok, err = store.GetArtifact(ctx, 2, doc.ID)
			require.NoError(t, err)
			require.False(t, ok, "another tenant cannot read it")

			for _, tc := range []struct {
				query artifact.SearchQuery
				want  []string
			}{
				{artifact.SearchQuery{TenantID: 1}, []string{doc.ID, second.ID, first.ID}},
				{artifact.SearchQuery{TenantID: 1, Limit: 1}, []string{doc.ID}},
				{artifact.SearchQuery{TenantID: 1, Query: "REVISION"}, []string{second.ID, first.ID}},
				{artifact.SearchQuery{TenantID: 1, Kinds: []artifact.ArtifactKind{"document"}}, []string{doc.ID}},
				{artifact.SearchQuery{TenantID: 1, Query: "absent"}, nil},
			} {
				results, err := store.SearchArtifacts(ctx, tc.query)
				require.NoError(t, err)
				var ids []string
				for _, result := range results {
					ids = append(ids, result.Artifact.ID)
				}
				require.Equal(t, tc.want, ids, "%+v", tc.query)
			}
		})
	}
}

func TestDecisionCandidateStoresAgree(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]decision.Store{
		"memory": NewMemoryDecisionStore(), "sqlite": NewSQLiteDecisionStore(openTestSQLite(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
			older, err := store.RecordCandidate(ctx, decision.Candidate{TenantID: 1, EpisodeID: "e1", Statement: "Use SQLite", Confidence: 4, CreatedAt: at})
			require.NoError(t, err)
			require.NotEmpty(t, older.StatementHash)
			require.LessOrEqual(t, older.Confidence, 1.0)
			newer, err := store.RecordCandidate(ctx, decision.Candidate{TenantID: 1, EpisodeID: "e2", Statement: "Use Wails", CreatedAt: at.Add(time.Minute)})
			require.NoError(t, err)
			_, err = store.RecordCandidate(ctx, decision.Candidate{TenantID: 2, EpisodeID: "e1", Statement: "Use SQLite", CreatedAt: at})
			require.NoError(t, err)

			older.AcceptedDecisionID = "d1"
			_, err = store.RecordCandidate(ctx, older)
			require.NoError(t, err)
			got, ok, err := store.GetCandidate(ctx, 1, older.ID)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "d1", got.AcceptedDecisionID)
			_, ok, err = store.GetCandidate(ctx, 2, older.ID)
			require.NoError(t, err)
			require.False(t, ok, "another tenant cannot read it")

			list := func(query decision.CandidateQuery) []string {
				t.Helper()
				items, err := store.ListCandidates(ctx, query)
				require.NoError(t, err)
				var ids []string
				for _, item := range items {
					ids = append(ids, item.ID)
				}
				return ids
			}
			require.Equal(t, []string{older.ID, newer.ID}, list(decision.CandidateQuery{TenantID: 1}))
			require.Equal(t, []string{older.ID}, list(decision.CandidateQuery{TenantID: 1, Limit: 1}))
			require.Equal(t, []string{newer.ID}, list(decision.CandidateQuery{TenantID: 1, EpisodeID: "e2"}))
		})
	}
}

func TestBeliefScopeStoresAgree(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]belief.Store{
		"memory": NewMemoryBeliefStore(), "sqlite": NewSQLiteBeliefStore(openTestSQLite(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			scope, err := store.EnsureScope(ctx, belief.Scope{TenantID: 1, Kind: "project", Path: " desktop "})
			require.NoError(t, err)
			require.Equal(t, "desktop", scope.Label)
			renamed, err := store.EnsureScope(ctx, belief.Scope{TenantID: 1, Kind: "project", Path: "desktop", Label: "Desktop", ParentID: scope.ID, Metadata: map[string]any{"a": "b"}})
			require.NoError(t, err)
			require.Equal(t, scope.ID, renamed.ID)

			byPath, ok, err := store.GetScope(ctx, 1, "project", "desktop")
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "Desktop", byPath.Label)
			require.Equal(t, map[string]any{"a": "b"}, byPath.Metadata)
			byID, ok, err := store.GetScopeByID(ctx, 1, scope.ID)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, byPath.Label, byID.Label)
			_, ok, err = store.GetScopeByID(ctx, 2, scope.ID)
			require.NoError(t, err)
			require.False(t, ok, "another tenant cannot read the scope")
			_, ok, err = store.GetScope(ctx, 1, "project", "absent")
			require.NoError(t, err)
			require.False(t, ok)

			episode, err := store.UpsertEpisode(ctx, belief.Episode{TenantID: 1, ScopeID: scope.ID, SessionID: "s1"})
			require.NoError(t, err)
			require.Equal(t, "unknown", episode.Outcome)
			ended := episode.StartedAt.Add(time.Minute)
			episode.EndedAt, episode.Outcome = &ended, "success"
			_, err = store.UpsertEpisode(ctx, episode)
			require.NoError(t, err)
			stored, ok, err := store.GetEpisode(ctx, 1, episode.ID)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "success", stored.Outcome)
			require.True(t, stored.EndedAt.Equal(ended))
			_, ok, err = store.GetEpisode(ctx, 2, episode.ID)
			require.NoError(t, err)
			require.False(t, ok, "another tenant cannot read the episode")

			item, err := store.UpsertBelief(ctx, belief.Belief{TenantID: 1, ScopeID: scope.ID, Statement: "Close hides the window", StatementHash: "h1", Confidence: 0.7})
			require.NoError(t, err)
			gotBelief, ok, err := store.GetBelief(ctx, 1, item.ID)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, item.Statement, gotBelief.Statement)
			_, ok, err = store.GetBelief(ctx, 2, item.ID)
			require.NoError(t, err)
			require.False(t, ok, "another tenant cannot read the belief")
		})
	}
}

func TestSpecialistActivityDeletionStaysWithTheOwner(t *testing.T) {
	t.Parallel()
	db := openTestSQLite(t)
	sqliteChat := NewSQLiteChatStore(db)
	require.NoError(t, sqliteChat.Init(t.Context()))
	one, two := int64(1), int64(2)
	for _, session := range []struct {
		owner *int64
		id    string
	}{{&one, "mine"}, {&two, "theirs"}} {
		_, err := sqliteChat.EnsureSession(t.Context(), session.owner, session.id, session.id)
		require.NoError(t, err)
	}
	for name, store := range map[string]persistence.SpecialistActivityStore{
		"memory": NewMemorySpecialistActivityStore(), "sqlite": NewSQLiteSpecialistActivityStore(db),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
			activity := func(run string, offset time.Duration) persistence.SpecialistActivityRecord {
				return persistence.SpecialistActivityRecord{ID: run + ":call", RunID: run, CallID: "call", Agent: "writer", StartedAt: at, UpdatedAt: at.Add(offset), ThoughtSummaries: []string{run}}
			}
			require.NoError(t, store.UpsertSessionActivities(ctx, &one, "mine", []persistence.SpecialistActivityRecord{activity("r2", time.Minute), activity("r1", 0), {}}))
			require.NoError(t, store.UpsertSessionActivities(ctx, &two, "theirs", []persistence.SpecialistActivityRecord{activity("r3", 0)}))
			runs := func(owner *int64, session string) []string {
				t.Helper()
				items, err := store.ListSessionActivities(ctx, owner, session)
				require.NoError(t, err)
				var out []string
				for _, item := range items {
					out = append(out, item.RunID)
				}
				return out
			}
			require.Equal(t, []string{"r1", "r2"}, runs(&one, "mine"))
			require.Empty(t, runs(&one, "theirs"))

			// The memory store reports the refusal and SQLite matches no row.
			_ = store.DeleteSessionActivities(ctx, &one, "theirs")
			require.NoError(t, store.DeleteRunActivities(ctx, &one, "theirs", "r3"))
			require.Equal(t, []string{"r3"}, runs(&two, "theirs"))
			require.NoError(t, store.DeleteRunActivities(ctx, &one, "mine", "r1"))
			require.Equal(t, []string{"r2"}, runs(&one, "mine"))
			require.NoError(t, store.DeleteSessionActivities(ctx, &one, "mine"))
			require.Empty(t, runs(&one, "mine"))
			require.Equal(t, []string{"r3"}, runs(&two, "theirs"))
		})
	}
}

func TestLLMRequestAccessFollowsTheSession(t *testing.T) {
	t.Parallel()
	db := openTestSQLite(t)
	chat := NewSQLiteChatStore(db)
	require.NoError(t, chat.Init(t.Context()))
	owner, stranger := int64(1), int64(2)
	for _, id := range []string{"a", "b"} {
		_, err := chat.EnsureSession(t.Context(), &owner, id, id)
		require.NoError(t, err)
	}
	for name, store := range map[string]persistence.LLMRequestStore{
		"memory": NewMemoryLLMRequestStore(chat), "sqlite": NewSQLiteLLMRequestStore(db, chat),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			for _, id := range []string{"a", "b"} {
				require.NoError(t, store.AppendLLMRequest(ctx, persistence.LLMRequest{ID: "req-" + id, SessionID: id, UserID: &owner, Model: "m", Payload: json.RawMessage(`{"n":1}`), CreatedAt: time.Now().UTC()}))
			}
			got, err := store.GetLLMRequest(ctx, &owner, "req-a")
			require.NoError(t, err)
			require.JSONEq(t, `{"n":1}`, string(got.Payload))
			_, err = store.GetLLMRequest(ctx, &owner, "absent")
			require.ErrorIs(t, err, persistence.ErrNotFound)
			_, err = store.GetLLMRequest(ctx, &stranger, "req-a")
			require.ErrorIs(t, err, persistence.ErrForbidden)

			require.ErrorIs(t, store.DeleteSessionLLMRequests(ctx, &stranger, "a"), persistence.ErrForbidden)
			_, err = store.GetLLMRequest(ctx, &owner, "req-a")
			require.NoError(t, err, "a refused delete keeps the request")
			require.NoError(t, store.DeleteSessionLLMRequests(ctx, &owner, "a"))
			_, err = store.GetLLMRequest(ctx, &owner, "req-a")
			require.ErrorIs(t, err, persistence.ErrNotFound)
			_, err = store.GetLLMRequest(ctx, &owner, "req-b")
			require.NoError(t, err, "another session keeps its request")
		})
	}
}

func TestSpecialistTeamStoresAgree(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]persistence.SpecialistTeamsStore{
		"memory": NewMemorySpecialistTeamsStore(), "sqlite": NewSQLiteSpecialistTeamsStore(openTestSQLite(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			for _, team := range []struct {
				owner int64
				name  string
			}{{1, "writers"}, {1, "Builders"}, {2, "writers"}} {
				_, err := store.Upsert(ctx, team.owner, persistence.SpecialistTeam{Name: team.name, Members: []string{"ann"}})
				require.NoError(t, err)
			}
			require.NoError(t, store.AddMember(ctx, 1, "writers", "bob"))
			teams, err := store.List(ctx, 1)
			require.NoError(t, err)
			require.Len(t, teams, 2)
			require.Equal(t, "Builders", teams[0].Name)
			require.ElementsMatch(t, []string{"ann", "bob"}, teams[1].Members)

			require.NoError(t, store.Delete(ctx, 1, "writers"))
			_, ok, err := store.GetByName(ctx, 1, "writers")
			require.NoError(t, err)
			require.False(t, ok)
			memberships, err := store.ListMemberships(ctx, 1)
			require.NoError(t, err)
			require.Equal(t, map[string][]string{"ann": {"Builders"}}, memberships)
			other, ok, err := store.GetByName(ctx, 2, "writers")
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, []string{"ann"}, other.Members)

			// A team that reuses the name must not inherit the old members.
			_, err = store.Upsert(ctx, 1, persistence.SpecialistTeam{Name: "writers"})
			require.NoError(t, err)
			again, _, err := store.GetByName(ctx, 1, "writers")
			require.NoError(t, err)
			require.Empty(t, again.Members)
		})
	}
}

func TestPulseStoresAgree(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]persistence.PulseStore{
		"memory": NewMemoryPulseStore(), "sqlite": NewSQLitePulseStore(openTestSQLite(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			_, err := store.UpsertRoom(ctx, persistence.PulseRoom{RoomID: " "})
			require.ErrorIs(t, err, persistence.ErrNotFound)
			at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
			room, err := store.UpsertRoom(ctx, persistence.PulseRoom{RoomID: "r1", RouteTarget: "bot", ProjectID: "p1", Enabled: true, LastPulseCompletedAt: at, LastPulseSummary: "fine"})
			require.NoError(t, err)
			paused, err := store.UpsertRoom(ctx, persistence.PulseRoom{RoomID: "r1", RouteTarget: "bot"})
			require.NoError(t, err)
			require.False(t, paused.Enabled)
			require.Empty(t, paused.ProjectID)
			require.Equal(t, "fine", paused.LastPulseSummary, "a settings edit keeps the last result")
			require.True(t, paused.LastPulseCompletedAt.Equal(at))
			require.Greater(t, paused.Revision, room.Revision)
			_, err = store.EnsureRoom(ctx, "r0", "other")
			require.NoError(t, err)
			rooms, err := store.ListRooms(ctx, "bot")
			require.NoError(t, err)
			require.Len(t, rooms, 1)

			task, err := store.UpsertTask(ctx, persistence.PulseTask{RoomID: "r1", RouteTarget: "bot", Title: "Check", Prompt: "Check it", IntervalSeconds: 60, Enabled: true})
			require.NoError(t, err)
			require.ErrorIs(t, store.DeleteTask(ctx, "r0", "other", task.ID), persistence.ErrNotFound, "a task belongs to one room")
			require.NoError(t, store.DeleteTask(ctx, "r1", "bot", task.ID))
			require.ErrorIs(t, store.DeleteTask(ctx, "r1", "bot", task.ID), persistence.ErrNotFound)
			tasks, err := store.ListTasks(ctx, "r1", "bot")
			require.NoError(t, err)
			require.Empty(t, tasks)
		})
	}
}

func TestGraphStoresAgree(t *testing.T) {
	t.Parallel()
	for name, graph := range map[string]GraphDB{"memory": NewMemoryGraph(), "sqlite": NewSQLiteGraph(openTestSQLite(t))} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			_, ok := graph.GetNode(ctx, "a")
			require.False(t, ok)
			require.NoError(t, graph.UpsertNode(ctx, "a", []string{"Doc"}, map[string]any{"title": "old"}))
			require.NoError(t, graph.UpsertNode(ctx, "a", []string{"Doc", "Note"}, map[string]any{"title": "new"}))
			node, ok := graph.GetNode(ctx, "a")
			require.True(t, ok)
			require.Equal(t, []string{"Doc", "Note"}, node.Labels)
			require.Equal(t, "new", node.Props["title"])
			require.NoError(t, graph.UpsertEdge(ctx, "a", "links", "c", nil))
			require.NoError(t, graph.UpsertEdge(ctx, "a", "links", "b", nil))
			require.NoError(t, graph.UpsertEdge(ctx, "a", "links", "b", nil))
			require.NoError(t, graph.UpsertEdge(ctx, "a", "cites", "d", nil))
			neighbors, err := graph.Neighbors(ctx, "a", "links")
			require.NoError(t, err)
			require.ElementsMatch(t, []string{"b", "c"}, neighbors)
		})
	}
}

func TestSQLiteGraphForgetsEventsAndEdges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	graph := NewSQLiteGraph(openTestSQLite(t)).(*sqliteGraph)
	for _, id := range []string{"e1", "e2", "e3"} {
		require.NoError(t, graph.UpsertNode(ctx, id, []string{"MagmaEvent"}, map[string]any{"tenant": "1", "session": "s"}))
	}
	for _, edge := range [][2]string{{"e1", "e2"}, {"e2", "e3"}, {"e3", "e1"}} {
		require.NoError(t, graph.UpsertMagmaEdgeProps(ctx, TypedEdge{Source: edge[0], GraphType: "causal", Rel: "causes", Target: edge[1]}))
	}
	require.NoError(t, graph.DeleteMagmaEdge(ctx, "e2", "causal", "causes", "e3"))
	neighbors, err := graph.TypedNeighbors(ctx, "e2", "causal", "causes")
	require.NoError(t, err)
	require.Empty(t, neighbors)

	require.NoError(t, graph.DeleteMagmaEvent(ctx, "e1"))
	_, ok := graph.GetNode(ctx, "e1")
	require.False(t, ok)
	edges, err := graph.ListMagmaEdges(ctx)
	require.NoError(t, err)
	require.Empty(t, edges, "no edge may point at a forgotten event")
	neighbors, err = graph.TypedNeighbors(ctx, "e3", "causal", "causes")
	require.NoError(t, err)
	require.Empty(t, neighbors)
	events, err := graph.ListMagmaEvents(ctx)
	require.NoError(t, err)
	require.Len(t, events, 2)
}

func TestSearchStoresAgreeOnLookupAndRemoval(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]FullTextSearch{"memory": NewMemorySearch(), "sqlite": NewSQLiteSearch(openTestSQLite(t))} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Index(ctx, "doc", "lighthouse keeper", map[string]string{"kind": "note"}))
			require.NoError(t, store.Index(ctx, "other", "lighthouse lamp", nil))
			got, ok, err := store.GetByID(ctx, "doc")
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "lighthouse keeper", got.Text)
			require.Equal(t, map[string]string{"kind": "note"}, got.Metadata)
			require.NoError(t, store.Remove(ctx, "doc"))
			_, ok, err = store.GetByID(ctx, "doc")
			require.NoError(t, err)
			require.False(t, ok)
			hits, err := store.Search(ctx, "lighthouse", 5)
			require.NoError(t, err)
			require.Len(t, hits, 1)
			require.Equal(t, "other", hits[0].ID)
		})
	}
}

func TestSQLiteSearchRemovesADocumentsChunks(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := NewSQLiteSearch(openTestSQLite(t)).(*sqliteSearch)
	for _, id := range []string{"doc", "other"} {
		require.NoError(t, store.Index(ctx, id, "the lighthouse keeper of "+id, nil))
		require.NoError(t, store.UpsertChunk(ctx, ChunkSearchRow{ID: "chunk:" + id, DocID: id, Text: "a lighthouse lamp in " + id}))
	}
	for id, want := range map[string]string{"doc": "keeper", "chunk:doc": "lamp"} {
		snippet, ok, err := store.SnippetForID(ctx, id, "english", "lighthouse")
		require.NoError(t, err)
		require.True(t, ok)
		require.Contains(t, snippet, want)
	}
	for _, query := range []string{"harbour", "  "} {
		_, ok, err := store.SnippetForID(ctx, "doc", "", query)
		require.NoError(t, err)
		require.False(t, ok)
	}
	chunk, ok, err := store.GetByID(ctx, "chunk:doc")
	require.NoError(t, err)
	require.True(t, ok)
	require.Contains(t, chunk.Text, "lamp")

	require.NoError(t, store.Remove(ctx, "doc"))
	_, ok, err = store.GetByID(ctx, "chunk:doc")
	require.NoError(t, err)
	require.False(t, ok)
	hits, err := store.SearchChunks(ctx, "lighthouse", "", 5, nil)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "chunk:other", hits[0].ID)
}

func TestSQLiteEvolvingMemoryDeletion(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := NewSQLiteEvolvingMemoryStore(openTestSQLite(t)).(*sqliteEvolvingMemoryStore)
	now := time.Now()
	entry := func(input string, created time.Time, expires *time.Time) *memory.MemoryEntry {
		return &memory.MemoryEntry{ID: uuid.NewString(), Input: input, Scope: memory.MemoryScopeSession, CreatedAt: created, LastAccessedAt: created, ExpiresAt: expires}
	}
	// A zone ahead of UTC writes a later wall clock for the same instant.
	east := time.FixedZone("east", 10*60*60)
	gone, soon := now.Add(-time.Minute).In(east), now.Add(time.Hour).In(east)
	kept, removed := entry("kept", now.Add(-2*time.Hour), &soon), entry("removed", now.Add(-time.Hour), nil)
	require.NoError(t, store.Upsert(ctx, 1, "old", []*memory.MemoryEntry{kept, removed, entry("expired", now, &gone)}))
	recent, foreign := entry("recent", now.Add(time.Minute), nil), entry("foreign", now, nil)
	require.NoError(t, store.Upsert(ctx, 1, "new", []*memory.MemoryEntry{recent}))
	require.NoError(t, store.Upsert(ctx, 2, "theirs", []*memory.MemoryEntry{foreign}))

	sessions, err := store.ListSessions(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, []string{"new", "old"}, sessions, "most recent first, own sessions only")

	inputs := func(owner int64, session string) []string {
		t.Helper()
		entries, err := store.Load(ctx, owner, session)
		require.NoError(t, err)
		var out []string
		for _, item := range entries {
			out = append(out, item.Input)
		}
		return out
	}
	require.Equal(t, []string{"kept", "removed"}, inputs(1, "old"), "an expired memory is not loaded")

	// Versions before this one stored the Mac's local time, here an hour earlier
	// than the removed entry but with a later wall clock.
	_, err = store.db.ExecContext(ctx, `UPDATE evolving_memories SET created_at = ? WHERE id = ?`, kept.CreatedAt.In(east), kept.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"kept", "removed"}, inputs(1, "old"), "order follows the instant, not its text")
	require.NoError(t, store.Delete(ctx, 2, "old", []string{removed.ID}))
	require.NoError(t, store.Delete(ctx, 1, "new", []string{removed.ID}))
	require.Equal(t, []string{"kept", "removed"}, inputs(1, "old"), "a delete is limited to its owner and session")
	require.NoError(t, store.Delete(ctx, 1, "old", []string{removed.ID}))
	require.NoError(t, store.Delete(ctx, 1, "old", nil))
	require.Equal(t, []string{"kept"}, inputs(1, "old"))

	count, err := store.DeleteExpired(ctx, time.Time{})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	count, err = store.DeleteExpired(ctx, now.Add(2*time.Hour).In(east))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	require.Empty(t, inputs(1, "old"))
	require.Equal(t, []string{"foreign"}, inputs(2, "theirs"))
}

func TestVectorStoresAgreeOnReplacementAndRemoval(t *testing.T) {
	t.Parallel()
	sqlite, err := NewSQLiteVector(openTestSQLite(t), config.VectorConfig{Dimensions: 2}, config.SQLiteVectorConfig{})
	require.NoError(t, err)
	for name, store := range map[string]VectorStore{"memory": NewMemoryVector(), "sqlite": sqlite} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Upsert(ctx, "east", []float32{1, 0}, map[string]string{"tenant": "1"}))
			require.NoError(t, store.Upsert(ctx, "north", []float32{0, 1}, map[string]string{"tenant": "1"}))
			require.NoError(t, store.Upsert(ctx, "foreign", []float32{1, 0}, map[string]string{"tenant": "2"}))
			nearest := func() []string {
				t.Helper()
				hits, err := store.SimilaritySearch(ctx, []float32{1, 0}, 5, map[string]string{"tenant": "1"})
				require.NoError(t, err)
				var ids []string
				for _, hit := range hits {
					ids = append(ids, hit.ID)
				}
				return ids
			}
			require.Equal(t, []string{"east", "north"}, nearest())
			require.NoError(t, store.Upsert(ctx, "east", []float32{-1, 0}, map[string]string{"tenant": "1"}))
			require.Equal(t, []string{"north", "east"}, nearest(), "a replaced vector leaves no copy behind")
			require.NoError(t, store.Delete(ctx, "north"))
			require.NoError(t, store.Delete(ctx, "north"), "deleting twice is harmless")
			require.Equal(t, []string{"east"}, nearest())
		})
	}
}
