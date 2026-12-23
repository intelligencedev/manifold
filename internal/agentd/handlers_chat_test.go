package agentd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/projects"
)

func TestClearPulseHistoryOnlyClearsReservedTranscript(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	ctx := t.Context()
	pulseID := pulseAgentSessionID()
	if _, err := a.chatStore.EnsureSessionKind(ctx, nil, pulseID, "Pulse Agent", persist.ChatSessionKindPulse); err != nil {
		t.Fatal(err)
	}
	regular, err := a.chatStore.CreateSession(ctx, nil, "Regular")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{pulseID, regular.ID} {
		if err := a.chatStore.AppendMessages(ctx, nil, id, []persist.ChatMessage{{Role: "assistant", Content: "Saved result"}}, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		method, id string
		status     int
	}{
		{http.MethodGet, pulseID, http.StatusMethodNotAllowed},
		{http.MethodPost, regular.ID, http.StatusNotFound},
		{http.MethodPost, pulseID, http.StatusNoContent},
		{http.MethodPost, pulseID, http.StatusNoContent},
	} {
		response := httptest.NewRecorder()
		a.chatSessionDetailHandler().ServeHTTP(response, httptest.NewRequest(tc.method, "/api/chat/sessions/"+tc.id+"/clear-pulse", nil))
		if response.Code != tc.status {
			t.Fatalf("%s %s status = %d, want %d", tc.method, tc.id, response.Code, tc.status)
		}
	}
	list := httptest.NewRecorder()
	a.chatSessionsHandler().ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/chat/sessions", nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list sessions: %s", list.Body.String())
	}
	for id, want := range map[string]int{pulseID: 0, regular.ID: 1} {
		messages, err := a.chatStore.ListMessages(ctx, nil, id, 0)
		if err != nil || len(messages) != want {
			t.Fatalf("session %s: got %d messages, want %d (error %v)", id, len(messages), want, err)
		}
	}
}

func TestHydrateChatMessages_ToolMetadata(t *testing.T) {
	now := time.Now().UTC()
	raw := []persist.ChatMessage{
		{
			ID:        "a1",
			SessionID: "s",
			Role:      "assistant",
			Content:   `{"content":"Working","tool_calls":[{"name":"search_docs","id":"call-1","args":{"q":"foo"}}]}`,
			CreatedAt: now,
		},
		{
			ID:        "t1",
			SessionID: "s",
			Role:      "tool",
			Content:   `{"content":"result text","tool_id":"call-1"}`,
			CreatedAt: now,
		},
	}

	hydrated := hydrateChatMessages(raw)
	if len(hydrated) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(hydrated))
	}

	if hydrated[0].Content != "Working" {
		t.Fatalf("assistant content not stripped: %q", hydrated[0].Content)
	}

	tool := hydrated[1]
	if tool.Title != "search_docs" {
		t.Fatalf("expected tool title 'search_docs', got %q", tool.Title)
	}
	if tool.ToolArgs != `{"q":"foo"}` {
		t.Fatalf("expected tool args JSON, got %q", tool.ToolArgs)
	}
	if tool.ToolID != "call-1" {
		t.Fatalf("expected tool ID propagated, got %q", tool.ToolID)
	}
	if tool.Content != "result text" {
		t.Fatalf("expected tool content, got %q", tool.Content)
	}
}

func TestPulseAgentConversationIsVisibleAndProtected(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	store := a.chatStore
	ctx := t.Context()
	if _, err := store.CreateSession(ctx, nil, "Regular chat"); err != nil {
		t.Fatalf("create regular chat: %v", err)
	}
	list := httptest.NewRecorder()
	a.chatSessionsHandler().ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/chat/sessions", nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", list.Code, list.Body.String())
	}
	var sessions []persist.ChatSession
	if err := json.NewDecoder(list.Body).Decode(&sessions); err != nil {
		t.Fatalf("decode sessions: %v", err)
	}
	if len(sessions) != 2 || sessions[0].ID != pulseAgentSessionID() || sessions[0].Name != "Pulse Agent" || sessions[0].Kind != persist.ChatSessionKindPulse || !sessions[0].Pinned {
		t.Fatalf("reserved conversation not first: %#v", sessions)
	}

	id := pulseAgentSessionID()
	for _, test := range []struct{ method, body string }{
		{http.MethodDelete, ""},
		{http.MethodPatch, `{"name":"Renamed"}`},
		{http.MethodPatch, `{"pinned":false}`},
	} {
		req := httptest.NewRequest(test.method, "/api/chat/sessions/"+id, strings.NewReader(test.body))
		response := httptest.NewRecorder()
		a.chatSessionDetailHandler().ServeHTTP(response, req)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s %q status = %d: %s", test.method, test.body, response.Code, response.Body.String())
		}
	}
	sess, err := store.GetSession(ctx, nil, id)
	if err != nil || sess.Name != "Pulse Agent" || !sess.Pinned {
		t.Fatalf("reserved conversation changed: %#v, %v", sess, err)
	}
	runRequest := httptest.NewRequest(http.MethodPost, "/agent/run", nil)
	if _, ok := a.prepareChatSession(httptest.NewRecorder(), runRequest, chatRunRequest{SessionID: id}, nil, systemUserID); !ok {
		t.Fatal("reserved conversation did not accept a normal chat session request")
	}
}

func TestHydrateChatMessages_SkipsToolCallOnlyAssistant(t *testing.T) {
	now := time.Now().UTC()
	raw := []persist.ChatMessage{
		{
			ID:        "a1",
			SessionID: "s",
			Role:      "assistant",
			Content:   `{"content":"","tool_calls":[{"name":"search","id":"call-1","args":{"q":"x"}}]}`,
			CreatedAt: now,
		},
		{
			ID:        "t1",
			SessionID: "s",
			Role:      "tool",
			Content:   `{"content":"ok","tool_id":"call-1"}`,
			CreatedAt: now,
		},
	}

	hydrated := hydrateChatMessages(raw)
	if len(hydrated) != 1 {
		t.Fatalf("expected only tool message to remain, got %d", len(hydrated))
	}
	if hydrated[0].Role != "tool" {
		t.Fatalf("expected remaining message to be tool, got %s", hydrated[0].Role)
	}
}

func TestHydrateChatMessages_IgnoresPlainMessages(t *testing.T) {
	now := time.Now().UTC()
	raw := []persist.ChatMessage{{
		ID:        "u1",
		SessionID: "s",
		Role:      "user",
		Content:   "hello",
		CreatedAt: now,
	}}

	hydrated := hydrateChatMessages(raw)
	if len(hydrated) != 1 {
		t.Fatalf("expected 1 message, got %d", len(hydrated))
	}
	if hydrated[0].Content != "hello" {
		t.Fatalf("unexpected content: %q", hydrated[0].Content)
	}
	if hydrated[0].Title != "" || hydrated[0].ToolArgs != "" || hydrated[0].ToolID != "" {
		t.Fatalf("expected no tool metadata on plain message")
	}
}

func TestRelatedToolMessageIDs(t *testing.T) {
	now := time.Now().UTC()
	msgs := []persist.ChatMessage{
		{
			ID:        "assistant-1",
			SessionID: "s",
			Role:      "assistant",
			Content:   `{"content":"Working","tool_calls":[{"name":"search_docs","id":"call-1","args":{"q":"foo"}},{"name":"lookup","id":"call-2","args":{"q":"bar"}}]}`,
			CreatedAt: now,
		},
		{
			ID:        "tool-1",
			SessionID: "s",
			Role:      "tool",
			Content:   `{"content":"result 1","tool_id":"call-1"}`,
			CreatedAt: now.Add(time.Second),
		},
		{
			ID:        "tool-2",
			SessionID: "s",
			Role:      "tool",
			Content:   `{"content":"result 2","tool_id":"call-2"}`,
			CreatedAt: now.Add(2 * time.Second),
		},
		{
			ID:        "tool-3",
			SessionID: "s",
			Role:      "tool",
			Content:   `{"content":"ignored","tool_id":"call-3"}`,
			CreatedAt: now.Add(3 * time.Second),
		},
	}

	related := relatedToolMessageIDs(msgs, msgs[0])
	if len(related) != 2 {
		t.Fatalf("expected 2 related tool messages, got %d", len(related))
	}
	if related[0] != "tool-1" || related[1] != "tool-2" {
		t.Fatalf("unexpected related tool messages: %#v", related)
	}
}

func TestDeleteChatSessionDeletesTemporaryProject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	projectService := projects.NewService(t.TempDir(), "")
	project, err := projectService.CreateProjectKind(ctx, systemUserID, "Temporary Chat", projects.ProjectKindTemporary)
	if err != nil {
		t.Fatalf("CreateProjectKind: %v", err)
	}
	root, err := projectService.ContentRoot(ctx, systemUserID, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := projectService.UploadFile(ctx, systemUserID, project.ID, "nested", "output.txt", strings.NewReader("session output")); err != nil {
		t.Fatal(err)
	}
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-temp", "Chat"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	if _, err := chatStore.SetSessionProject(ctx, nil, "sess-temp", project.ID); err != nil {
		t.Fatalf("SetSessionProject: %v", err)
	}
	a := &app{cfg: &config.Config{}, chatStore: chatStore, projectsService: projectService}
	req := httptest.NewRequest(http.MethodDelete, "/api/chat/sessions/sess-temp", nil)
	rr := httptest.NewRecorder()

	a.chatSessionDetailHandler().ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d: %s", rr.Code, rr.Body.String())
	}
	temporaryProjects, err := projectService.ListProjectsByKind(ctx, systemUserID, projects.ProjectKindTemporary)
	if err != nil {
		t.Fatalf("ListProjectsByKind: %v", err)
	}
	if len(temporaryProjects) != 0 {
		t.Fatalf("expected temporary project to be deleted, got %#v", temporaryProjects)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("expected temporary project folder to be removed, got %v", err)
	}
}

func TestDeleteChatSessionPreservesUserProject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	projectService := projects.NewService(t.TempDir(), "")
	project, err := projectService.CreateProject(ctx, systemUserID, "Persistent Project")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-user-project", "Chat"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	if _, err := chatStore.SetSessionProject(ctx, nil, "sess-user-project", project.ID); err != nil {
		t.Fatalf("SetSessionProject: %v", err)
	}
	a := &app{cfg: &config.Config{}, chatStore: chatStore, projectsService: projectService}
	req := httptest.NewRequest(http.MethodDelete, "/api/chat/sessions/sess-user-project", nil)
	rr := httptest.NewRecorder()

	a.chatSessionDetailHandler().ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d: %s", rr.Code, rr.Body.String())
	}
	userProjects, err := projectService.ListProjects(ctx, systemUserID)
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(userProjects) != 1 || userProjects[0].ID != project.ID {
		t.Fatalf("expected user project to remain, got %#v", userProjects)
	}
}

func TestDeleteChatSessionDeletesCommandPolicyOverride(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-policy-delete", "Chat"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	commandPolicyStore := databases.NewMemoryCommandPolicyStore()
	if err := commandPolicyStore.Init(ctx); err != nil {
		t.Fatalf("init command policy store: %v", err)
	}
	if err := commandPolicyStore.SetSessionAllowAll(ctx, systemUserID, "sess-policy-delete", true); err != nil {
		t.Fatalf("SetSessionAllowAll: %v", err)
	}
	a := &app{cfg: &config.Config{}, chatStore: chatStore, commandPolicyStore: commandPolicyStore}
	req := httptest.NewRequest(http.MethodDelete, "/api/chat/sessions/sess-policy-delete", nil)
	rr := httptest.NewRecorder()

	a.chatSessionDetailHandler().ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d: %s", rr.Code, rr.Body.String())
	}
	if _, ok, err := commandPolicyStore.GetSessionOverride(ctx, systemUserID, "sess-policy-delete"); err != nil {
		t.Fatalf("GetSessionOverride: %v", err)
	} else if ok {
		t.Fatal("expected command policy session override to be deleted")
	}
}

func TestPatchChatSessionCommandPolicyAllowAll(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-policy-patch", "Chat"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	commandPolicyStore := databases.NewMemoryCommandPolicyStore()
	if err := commandPolicyStore.Init(ctx); err != nil {
		t.Fatalf("init command policy store: %v", err)
	}
	a := &app{cfg: &config.Config{}, chatStore: chatStore, commandPolicyStore: commandPolicyStore}

	enableReq := httptest.NewRequest(http.MethodPatch, "/api/chat/sessions/sess-policy-patch", strings.NewReader(`{"commandPolicyAllowAll":true}`))
	enableRR := httptest.NewRecorder()
	a.chatSessionDetailHandler().ServeHTTP(enableRR, enableReq)
	if enableRR.Code != http.StatusOK {
		t.Fatalf("expected enable status 200, got %d: %s", enableRR.Code, enableRR.Body.String())
	}
	enabled := decodeChatSessionResponse(t, enableRR)
	if !enabled.CommandPolicyAllowAll {
		t.Fatalf("expected commandPolicyAllowAll=true in response, got %+v", enabled)
	}
	if override, ok, err := commandPolicyStore.GetSessionOverride(ctx, systemUserID, "sess-policy-patch"); err != nil {
		t.Fatalf("GetSessionOverride enabled: %v", err)
	} else if !ok || !override.AllowAllCommands {
		t.Fatalf("expected stored allow-all override, ok=%v override=%+v", ok, override)
	}

	disableReq := httptest.NewRequest(http.MethodPatch, "/api/chat/sessions/sess-policy-patch", strings.NewReader(`{"commandPolicyAllowAll":false}`))
	disableRR := httptest.NewRecorder()
	a.chatSessionDetailHandler().ServeHTTP(disableRR, disableReq)
	if disableRR.Code != http.StatusOK {
		t.Fatalf("expected disable status 200, got %d: %s", disableRR.Code, disableRR.Body.String())
	}
	disabled := decodeChatSessionResponse(t, disableRR)
	if disabled.CommandPolicyAllowAll {
		t.Fatalf("expected commandPolicyAllowAll=false in response, got %+v", disabled)
	}
	if _, ok, err := commandPolicyStore.GetSessionOverride(ctx, systemUserID, "sess-policy-patch"); err != nil {
		t.Fatalf("GetSessionOverride disabled: %v", err)
	} else if ok {
		t.Fatal("expected command policy session override to be cleared")
	}
}

func TestPatchChatSessionPinned(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-pin-patch", "Chat"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	a := &app{cfg: &config.Config{}, chatStore: chatStore}

	pinReq := httptest.NewRequest(http.MethodPatch, "/api/chat/sessions/sess-pin-patch", strings.NewReader(`{"pinned":true}`))
	pinRR := httptest.NewRecorder()
	a.chatSessionDetailHandler().ServeHTTP(pinRR, pinReq)
	if pinRR.Code != http.StatusOK {
		t.Fatalf("expected pin status 200, got %d: %s", pinRR.Code, pinRR.Body.String())
	}
	pinned := decodeChatSessionResponse(t, pinRR)
	if !pinned.Pinned {
		t.Fatalf("expected pinned=true in response, got %+v", pinned)
	}

	unpinReq := httptest.NewRequest(http.MethodPatch, "/api/chat/sessions/sess-pin-patch", strings.NewReader(`{"pinned":false}`))
	unpinRR := httptest.NewRecorder()
	a.chatSessionDetailHandler().ServeHTTP(unpinRR, unpinReq)
	if unpinRR.Code != http.StatusOK {
		t.Fatalf("expected unpin status 200, got %d: %s", unpinRR.Code, unpinRR.Body.String())
	}
	unpinned := decodeChatSessionResponse(t, unpinRR)
	if unpinned.Pinned {
		t.Fatalf("expected pinned=false in response, got %+v", unpinned)
	}
}

func TestPatchChatSessionActiveTarget(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-target-patch", "Chat"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	a := &app{cfg: &config.Config{}, chatStore: chatStore}

	req := httptest.NewRequest(http.MethodPatch, "/api/chat/sessions/sess-target-patch", strings.NewReader(`{"activeAgent":" planner ","activeTeam":" ops "}`))
	rr := httptest.NewRecorder()
	a.chatSessionDetailHandler().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rr.Code, rr.Body.String())
	}
	updated := decodeChatSessionResponse(t, rr)
	if updated.ActiveAgent != "planner" || updated.ActiveTeam != "ops" {
		t.Fatalf("expected trimmed active target in response, got agent=%q team=%q", updated.ActiveAgent, updated.ActiveTeam)
	}

	session, err := chatStore.GetSession(ctx, nil, "sess-target-patch")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if session.ActiveAgent != "planner" || session.ActiveTeam != "ops" {
		t.Fatalf("expected active target to persist, got agent=%q team=%q", session.ActiveAgent, session.ActiveTeam)
	}
}

func decodeChatSessionResponse(t *testing.T, rr *httptest.ResponseRecorder) persist.ChatSession {
	t.Helper()
	var session persist.ChatSession
	if err := json.Unmarshal(rr.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode chat session response: %v\n%s", err, rr.Body.String())
	}
	return session
}

func TestPatchChatSessionProjectDeletesPreviousTemporaryProject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	projectService := projects.NewService(t.TempDir(), "")
	temporaryProject, err := projectService.CreateProjectKind(ctx, systemUserID, "Temporary Chat", projects.ProjectKindTemporary)
	if err != nil {
		t.Fatalf("CreateProjectKind: %v", err)
	}
	persistentProject, err := projectService.CreateProject(ctx, systemUserID, "Persistent Project")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-switch-temp", "Chat"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	if _, err := chatStore.SetSessionProject(ctx, nil, "sess-switch-temp", temporaryProject.ID); err != nil {
		t.Fatalf("SetSessionProject: %v", err)
	}
	a := &app{cfg: &config.Config{}, chatStore: chatStore, projectsService: projectService}
	req := httptest.NewRequest(
		http.MethodPatch,
		"/api/chat/sessions/sess-switch-temp",
		strings.NewReader(`{"projectId":"`+persistentProject.ID+`"}`),
	)
	rr := httptest.NewRecorder()

	a.chatSessionDetailHandler().ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rr.Code, rr.Body.String())
	}
	session, err := chatStore.GetSession(ctx, nil, "sess-switch-temp")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if session.ProjectID != persistentProject.ID {
		t.Fatalf("expected session project %q, got %q", persistentProject.ID, session.ProjectID)
	}
	temporaryProjects, err := projectService.ListProjectsByKind(ctx, systemUserID, projects.ProjectKindTemporary)
	if err != nil {
		t.Fatalf("ListProjectsByKind: %v", err)
	}
	if len(temporaryProjects) != 0 {
		t.Fatalf("expected temporary project to be deleted, got %#v", temporaryProjects)
	}
	userProjects, err := projectService.ListProjects(ctx, systemUserID)
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(userProjects) != 1 || userProjects[0].ID != persistentProject.ID {
		t.Fatalf("expected persistent project to remain, got %#v", userProjects)
	}
}

func TestPatchChatSessionProjectPreservesPreviousUserProject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	projectService := projects.NewService(t.TempDir(), "")
	previousProject, err := projectService.CreateProject(ctx, systemUserID, "Previous Project")
	if err != nil {
		t.Fatalf("CreateProject previous: %v", err)
	}
	nextProject, err := projectService.CreateProject(ctx, systemUserID, "Next Project")
	if err != nil {
		t.Fatalf("CreateProject next: %v", err)
	}
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-switch-user", "Chat"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	if _, err := chatStore.SetSessionProject(ctx, nil, "sess-switch-user", previousProject.ID); err != nil {
		t.Fatalf("SetSessionProject: %v", err)
	}
	a := &app{cfg: &config.Config{}, chatStore: chatStore, projectsService: projectService}
	req := httptest.NewRequest(
		http.MethodPatch,
		"/api/chat/sessions/sess-switch-user",
		strings.NewReader(`{"projectId":"`+nextProject.ID+`"}`),
	)
	rr := httptest.NewRecorder()

	a.chatSessionDetailHandler().ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rr.Code, rr.Body.String())
	}
	userProjects, err := projectService.ListProjects(ctx, systemUserID)
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	seen := make(map[string]bool, len(userProjects))
	for _, project := range userProjects {
		seen[project.ID] = true
	}
	if !seen[previousProject.ID] || !seen[nextProject.ID] {
		t.Fatalf("expected both user projects to remain, got %#v", userProjects)
	}
}

func TestClearChatContextKeepsTranscriptAndDropsPriorSummary(t *testing.T) {
	t.Parallel()
	a := newAgentTestApp(t, "http://example.test", nil)
	ctx := t.Context()
	session, err := a.chatStore.CreateSession(ctx, nil, "Regular")
	if err != nil {
		t.Fatal(err)
	}
	appendUser := func(text string) {
		t.Helper()
		if err := a.chatStore.AppendMessages(ctx, nil, session.ID, []persist.ChatMessage{{Role: "user", Content: text, CreatedAt: time.Now().UTC()}}, text, ""); err != nil {
			t.Fatal(err)
		}
	}
	appendUser("before")
	if err := a.chatStore.UpdateSummary(ctx, nil, session.ID, "old summary", 1); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	a.chatSessionDetailHandler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/chat/sessions/"+session.ID+"/clear-context", nil))
	if response.Code != http.StatusNoContent {
		t.Fatal(response.Code, response.Body.String())
	}
	appendUser("after")
	manager := memory.NewManager(a.chatStore, nil, memory.Config{})
	history, _, err := manager.BuildContextForProvider(ctx, nil, session.ID, nil, "", memory.SummaryPolicy{})
	if err != nil || len(history) != 1 || history[0].Content != "after" {
		t.Fatalf("history %v, err %v", history, err)
	}
	messages, err := a.chatStore.ListMessages(ctx, nil, session.ID, 0)
	if err != nil || len(messages) != 3 || messages[0].Content != "before" {
		t.Fatalf("transcript %v, err %v", messages, err)
	}
}
