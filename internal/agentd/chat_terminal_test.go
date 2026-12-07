package agentd

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/projects"
)

func TestChatTerminalFollowsSelectedProject(t *testing.T) {
	ctx := t.Context()
	store := newPromptHandlerChatStore()
	service := projects.NewService(t.TempDir(), "")
	a := &app{cfg: &config.Config{}, chatStore: store, projectsService: service}
	terminals := newChatTerminals(a)
	a.chatTerminals = terminals
	t.Cleanup(terminals.shutdown)
	const chat = "terminal-chat"
	_, err := store.EnsureSession(ctx, nil, chat, "Terminal chat")
	require.NoError(t, err)
	first, err := terminals.Open(chat, 80, 24)
	require.NoError(t, err)
	temps, err := service.ListProjectsByKind(ctx, systemUserID, projects.ProjectKindTemporary)
	require.NoError(t, err)
	require.Len(t, temps, 1)
	root, err := service.ContentRoot(ctx, systemUserID, temps[0].ID)
	require.NoError(t, err)
	require.Equal(t, root, first.Directory)
	require.Error(t, terminals.Write("another-chat", first.ID, "x"))
	patch := func(id string) {
		req := httptest.NewRequest(http.MethodPatch, "/api/chat/sessions/"+chat, strings.NewReader(`{"projectId":"`+id+`"}`))
		rr := httptest.NewRecorder()
		a.chatSessionDetailHandler().ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	}
	mounted := t.TempDir()
	project, err := service.MountProject(ctx, systemUserID, "Mounted", mounted)
	require.NoError(t, err)
	patch(project.ID)
	next, err := terminals.Open(chat, 100, 35)
	require.NoError(t, err)
	canonical, err := filepath.EvalSymlinks(mounted)
	require.NoError(t, err)
	require.Equal(t, canonical, next.Directory)
	require.NotEqual(t, first.ID, next.ID)
	require.Error(t, terminals.Resize(chat, first.ID, 80, 24))
	require.NoDirExists(t, first.Directory)
	patch("")
	fallback, err := terminals.Open(chat, 80, 24)
	require.NoError(t, err)
	require.NotEqual(t, next.Directory, fallback.Directory)
	require.DirExists(t, fallback.Directory)
	patch(project.ID)
	resumed, err := terminals.Open(chat, 80, 24)
	require.NoError(t, err)
	require.Equal(t, next.ID, resumed.ID)
	terminals.End(chat, resumed.ID)
	require.Error(t, terminals.Write(chat, resumed.ID, "x"))
}
