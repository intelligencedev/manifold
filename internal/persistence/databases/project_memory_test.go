package databases

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/config"
	"manifold/internal/persistence"
	sqlitep "manifold/internal/persistence/sqlite"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestProjectMemoryTransfer(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		db, err := sqlitep.Open(t.Context(), sqlitep.Config{Path: filepath.Join(t.TempDir(), "pilot.db"), MaxOpenConns: 1, WAL: true})
		require.NoError(t, err)
		defer db.Close()
		exerciseProjectTransfer(t, NewSQLiteChatStore(db), NewSQLiteEvolvingMemoryStoreWithDimensions(db, 2))
	})
}

func exerciseProjectTransfer(t *testing.T, chat persistence.ChatStore, store memory.EvolvingMemoryStore) {
	ctx := t.Context()
	require.NoError(t, chat.Init(ctx))
	require.NoError(t, store.(interface{ Init(context.Context) error }).Init(ctx))
	origin, next := uuid.NewString(), uuid.NewString()
	for _, id := range []string{origin, next} {
		_, err := chat.EnsureSessionKind(ctx, nil, id, "pilot", persistence.ChatSessionKindChat)
		require.NoError(t, err)
	}
	assistant := uuid.NewString()
	require.NoError(t, chat.AppendMessages(ctx, nil, origin, []persistence.ChatMessage{{ID: assistant, ProjectID: "p", Role: "assistant", Content: "original", CreatedAt: time.Now()}}, "", ""))
	result := &memory.MemoryEntry{ID: uuid.NewString(), Input: "build", Output: "unsourced interpretation", Summary: "build", MemoryType: memory.MemoryProcedural, Scope: memory.MemoryScopeProject, Embedding: []float32{1, 0}, CreatedAt: time.Now(), StructuredFeedback: &memory.StructuredFeedback{Type: "completed_unverified", AssessmentVersion: 1, Source: memory.OutcomeSource{ProjectID: "p", RunID: "run", AssistantID: assistant}, Checks: []memory.CheckEvidence{{Tool: "code_qa_run", Target: "build", Project: "p", Repository: "repo", Ref: "HEAD", Revision: "abc123", CallID: "call", Digest: "digest", Passed: true}}}}
	require.NoError(t, store.Save(ctx, 0, origin, []*memory.MemoryEntry{result}))
	restored, err := store.Load(ctx, 0, origin)
	require.NoError(t, err)
	require.Len(t, restored, 1)
	require.Equal(t, "p", restored[0].SourceProject())
	makeReader := func(user int64, on bool) *memory.EvolvingMemory {
		return memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{UserID: user, SessionID: next, ProjectReuse: on, Store: store, EnableRAG: true, EmbedFn: func(context.Context, config.EmbeddingConfig, []string) ([][]float32, error) {
			return [][]float32{{1, 0}}, nil
		}})
	}
	for _, tt := range []struct {
		user          int64
		project       string
		enabled, want bool
	}{{0, "p", true, true}, {0, "other", true, false}, {0, "p", false, false}, {1, "p", true, false}} {
		rows, err := makeReader(tt.user, tt.enabled).Search(memory.WithMemoryProject(ctx, tt.project), "build")
		require.NoError(t, err)
		if tt.want {
			require.Len(t, rows, 1)
			require.Contains(t, rows[0].Summary, "abc123")
			require.Empty(t, rows[0].Output)
		} else {
			require.Empty(t, rows)
		}
	}
	reader := makeReader(0, true)
	verified := result.StructuredFeedback.Checks[0]
	verified.Ref = "HEAD~1"
	verified.Revision = "previous-revision"
	result.StructuredFeedback.Checks = append([]memory.CheckEvidence{verified}, result.StructuredFeedback.Checks...)
	require.NoError(t, store.Save(ctx, 0, origin, []*memory.MemoryEntry{result}))
	ranked, err := reader.SearchWithScores(memory.WithMemoryProject(ctx, "p"), "build")
	require.NoError(t, err)
	prompt := reader.SynthesizeScored(ctx, "build", ranked)
	// Verify each revision stays paired with its own gate observation in
	// the actual agent context, including after reading persisted data.
	var observations []map[string]string
	for _, line := range strings.Split(prompt, "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var fields map[string]string
		require.NoError(t, json.Unmarshal([]byte(line), &fields))
		require.Equal(t, "p", fields["project"])
		require.Equal(t, "build", fields["gate"])
		require.Equal(t, "passed", fields["result"])
		require.Equal(t, "code_qa_run", fields["tool"])
		require.Equal(t, "repo", fields["repository"])
		require.Equal(t, "run", fields["run_id"])
		require.Equal(t, "call", fields["call_id"])
		observations = append(observations, fields)
	}
	require.Len(t, observations, 2)
	require.Equal(t, "HEAD~1", observations[0]["ref"])
	require.Equal(t, "previous-revision", observations[0]["revision"])
	require.Equal(t, "HEAD", observations[1]["ref"])
	require.Equal(t, "abc123", observations[1]["revision"])
	require.NotContains(t, prompt, result.Output)

	// A live chat that no longer holds the source reply withdraws the check.
	require.NoError(t, chat.DeleteMessage(ctx, nil, origin, assistant))
	rows, err := reader.Search(memory.WithMemoryProject(ctx, "p"), "build")
	require.NoError(t, err)
	require.Empty(t, rows)

	// Deleting the whole chat keeps its memories, within their project.
	require.NoError(t, chat.DeleteSession(ctx, nil, origin))
	rows, err = reader.Search(memory.WithMemoryProject(ctx, "p"), "build")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.True(t, reader.ProjectCheckAvailable(ctx, "p", result.ID, assistant))
	require.False(t, reader.ProjectCheckAvailable(ctx, "p", result.ID, "another-reply"))
	rows, err = reader.Search(memory.WithMemoryProject(ctx, "other"), "build")
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestLessonsCarryAcrossChats(t *testing.T) {
	ctx := t.Context()
	db := openTestSQLite(t)
	store := NewSQLiteEvolvingMemoryStoreWithDimensions(db, 2)
	require.NoError(t, NewSQLiteChatStore(db).Init(ctx))
	lesson := &memory.MemoryEntry{ID: uuid.NewString(), Input: "configure kubernetes ingress", Summary: "set the class", Scope: memory.MemoryScopeSession, Embedding: []float32{1, 0}, CreatedAt: time.Now(), StructuredFeedback: &memory.StructuredFeedback{AssessmentVersion: 1, Source: memory.OutcomeSource{ProjectID: "p"}}}
	require.NoError(t, store.Save(ctx, 0, "first-chat", []*memory.MemoryEntry{lesson}))

	for _, tt := range []struct {
		name    string
		user    int64
		project string
		want    int
	}{
		{"new chat in the same project", 0, "p", 1},
		{"new chat in another project", 0, "other", 1},
		{"new chat outside any project", 0, "", 1},
		{"another user", 1, "p", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reader := memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{UserID: tt.user, SessionID: "second-chat", Store: store, EnableRAG: true, JanitorInterval: -1, EmbedFn: func(context.Context, config.EmbeddingConfig, []string) ([][]float32, error) {
				return [][]float32{{1, 0}}, nil
			}})
			defer reader.Close()
			rows, err := reader.Search(memory.WithMemoryProject(ctx, tt.project), "kubernetes ingress")
			require.NoError(t, err)
			require.Len(t, rows, tt.want)
		})
	}
}
