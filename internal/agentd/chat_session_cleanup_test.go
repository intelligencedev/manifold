package agentd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/auth"
	"manifold/internal/config"
	"manifold/internal/llm"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"
	"manifold/internal/projects"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
	"manifold/internal/tools"
)

func TestCleanupEphemeralChatSessionRemovesOnlyTemporaryProject(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{projects.ProjectKindTemporary, projects.ProjectKindChat, "mounted"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			owner := int64(42)
			db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "chat.db"), MaxOpenConns: 1})
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			store := databases.NewSQLiteChatStore(db)
			service := projects.NewService(t.TempDir(), "")
			var project projects.Project
			if kind == "mounted" {
				project, err = service.MountProject(ctx, owner, "Host folder", t.TempDir())
			} else {
				project, err = service.CreateProjectKind(ctx, owner, "Chat", kind)
			}
			require.NoError(t, err)
			root, err := service.ContentRoot(ctx, owner, project.ID)
			require.NoError(t, err)
			require.NoError(t, service.UploadFile(ctx, owner, project.ID, "nested", "result.txt", strings.NewReader("session output")))
			_, err = store.EnsureSession(ctx, &owner, "session", "Chat")
			require.NoError(t, err)
			_, err = store.SetSessionProject(ctx, &owner, "session", project.ID)
			require.NoError(t, err)
			policyStore := databases.NewCommandPolicyStore(nil)
			require.NoError(t, policyStore.SetSessionAllowAll(ctx, owner, "session", true))
			a := &app{chatStore: store, projectsService: service, commandPolicyStore: policyStore}
			otherOwner := int64(43)
			require.ErrorIs(t, a.deleteChatSession(ctx, &otherOwner, otherOwner, "session"), persist.ErrForbidden)
			require.DirExists(t, root)

			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			a.cleanupEphemeralChatSession(cancelled, &owner, "session")

			_, err = store.GetSession(ctx, &owner, "session")
			require.ErrorIs(t, err, persist.ErrNotFound)
			_, exists, err := policyStore.GetSessionOverride(ctx, owner, "session")
			require.NoError(t, err)
			require.False(t, exists)
			if kind == projects.ProjectKindTemporary {
				require.NoDirExists(t, root)
			} else {
				require.FileExists(t, filepath.Join(root, "nested", "result.txt"))
			}
			// Repeated cleanup after a run has already been removed is harmless.
			a.cleanupEphemeralChatSession(ctx, &owner, "session")
		})
	}
}

func TestCleanupEphemeralChatSessionUsesAuthenticatedOwner(t *testing.T) {
	t.Parallel()
	ctx := auth.WithUser(context.Background(), &auth.User{ID: 42})
	service := projects.NewService(t.TempDir(), "")
	store := newPromptHandlerChatStore()
	sess, err := store.EnsureSession(ctx, nil, "session", "Chat")
	require.NoError(t, err)
	a := &app{projectsService: service, chatStore: store}
	sess, err = a.ensureTemporaryChatProject(httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), nil, 42, sess)
	require.NoError(t, err)
	root, err := service.ContentRoot(ctx, 42, sess.ProjectID)
	require.NoError(t, err)

	a.cleanupEphemeralChatSession(ctx, nil, sess.ID)

	require.NoDirExists(t, root)
	_, err = store.GetSession(ctx, nil, sess.ID)
	require.ErrorIs(t, err, persist.ErrNotFound)
}

type failingTemporaryProjectService struct {
	projects.ProjectService
	err error
}

func (s *failingTemporaryProjectService) DeleteTemporaryProject(ctx context.Context, owner int64, projectID string) error {
	if s.err != nil {
		return s.err
	}
	return s.ProjectService.DeleteTemporaryProject(ctx, owner, projectID)
}

func TestDeleteChatSessionKeepsProjectAssociationOnCleanupFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newPromptHandlerChatStore()
	service := projects.NewService(t.TempDir(), "")
	project, err := service.CreateProjectKind(ctx, systemUserID, "Temporary Chat", projects.ProjectKindTemporary)
	require.NoError(t, err)
	root, err := service.ContentRoot(ctx, systemUserID, project.ID)
	require.NoError(t, err)
	_, err = store.EnsureSession(ctx, nil, "session", "Chat")
	require.NoError(t, err)
	_, err = store.SetSessionProject(ctx, nil, "session", project.ID)
	require.NoError(t, err)
	failing := &failingTemporaryProjectService{ProjectService: service, err: errors.New("filesystem unavailable")}
	a := &app{cfg: &config.Config{}, chatStore: store, projectsService: failing}

	recorder := httptest.NewRecorder()
	a.chatSessionDetailHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/chat/sessions/session", nil))
	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	sess, err := store.GetSession(ctx, nil, "session")
	require.NoError(t, err)
	require.Equal(t, project.ID, sess.ProjectID)
	require.DirExists(t, root)

	failing.err = nil
	recorder = httptest.NewRecorder()
	a.chatSessionDetailHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/chat/sessions/session", nil))
	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.NoDirExists(t, root)
}

func TestEnsureTemporaryChatProjectRollsBackUnattachedFolder(t *testing.T) {
	t.Parallel()
	workdir := t.TempDir()
	service := projects.NewService(workdir, "")
	a := &app{chatStore: newPromptHandlerChatStore(), projectsService: service}

	// Attachment fails because the session has already been deleted.
	_, err := a.createTemporaryChatProject(t.Context(), nil, systemUserID, persist.ChatSession{ID: "deleted"})
	require.ErrorIs(t, err, persist.ErrNotFound)
	entries, err := os.ReadDir(filepath.Join(workdir, "users", "0", "projects"))
	require.NoError(t, err)
	require.Empty(t, entries, "failed attachment must not leave a project folder")
}

func TestEphemeralChatExecutionRemovesTemporaryFolder(t *testing.T) {
	t.Parallel()
	for _, stream := range []bool{false, true} {
		for _, failed := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%t/failure=%t", stream, failed), func(t *testing.T) {
				t.Parallel()
				ctx := context.Background()
				store := newPromptHandlerChatStore()
				service := projects.NewService(t.TempDir(), "")
				project, err := service.CreateProjectKind(ctx, systemUserID, "Temporary Chat", projects.ProjectKindTemporary)
				require.NoError(t, err)
				root, err := service.ContentRoot(ctx, systemUserID, project.ID)
				require.NoError(t, err)
				_, err = store.EnsureSession(ctx, nil, "session", "Chat")
				require.NoError(t, err)
				_, err = store.SetSessionProject(ctx, nil, "session", project.ID)
				require.NoError(t, err)
				provider := &agentRunScriptedProvider{}
				if !failed {
					provider.responses = []llm.Message{{Role: "assistant", Content: "done"}}
					provider.streamResponses = []agentRunStreamResponse{{Deltas: []string{"done"}}}
				}
				engine := &agent.Engine{LLM: provider, Tools: tools.NewRegistry(), Model: "test", MaxSteps: 1}
				a := &app{cfg: &config.Config{Workdir: root}, chatStore: store, projectsService: service, runs: newRunStore()}
				records := signalstest.New(t, nil)
				a.recorder = records
				exec := chatExecutionRequest{RunID: "test-run", RunContext: ctx, Engine: engine, RunRequest: chatRunRequest{SessionID: "session", Prompt: "hello", ProjectID: project.ID, EphemeralSession: true}}
				if stream {
					a.executeStreamChat(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), exec, chatStreamOptions{Tracer: &agentStreamTracer{}})
				} else {
					_, err = a.executeInternalJSONChat(ctx, exec, chatJSONOptions{})
					if failed {
						require.Error(t, err)
					} else {
						require.NoError(t, err)
					}
				}
				require.Equal(t, []signals.Name{signals.NameRunStarted, signals.NameRunEnded}, records.Names())
				entries := records.Entries()
				require.Equal(t, "test-run", entries[0].Correlation.RunID)
				require.Equal(t, entries[0].Correlation, entries[1].Correlation)
				end := entries[1].Event.(signals.RunEnded)
				if failed {
					require.Equal(t, signals.OutcomeFailed, end.Outcome)
				} else {
					require.Equal(t, signals.OutcomeSuccess, end.Outcome)
					if stream {
						require.Equal(t, signals.ModeStreamed, end.Mode)
					} else {
						require.Equal(t, signals.ModeNonStream, end.Mode)
					}
				}
				require.NoDirExists(t, root)
				_, err = store.GetSession(ctx, nil, "session")
				require.ErrorIs(t, err, persist.ErrNotFound)
			})
		}
	}
}
