package agents

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"manifold/internal/agent"
	agentpkg "manifold/internal/agents"
	"manifold/internal/config"
	"manifold/internal/sandbox"
	"manifold/internal/workspaces"
)

type recordingWorkspaceManager struct {
	userID    int64
	projectID string
	calls     int
}

func (m *recordingWorkspaceManager) Checkout(_ context.Context, userID int64, projectID, _ string) (workspaces.Workspace, error) {
	m.calls++
	m.userID, m.projectID = userID, projectID
	return workspaces.Workspace{UserID: userID, ProjectID: projectID}, nil
}
func (m *recordingWorkspaceManager) Commit(context.Context, workspaces.Workspace) error  { return nil }
func (m *recordingWorkspaceManager) Cleanup(context.Context, workspaces.Workspace) error { return nil }
func (m *recordingWorkspaceManager) Mode() string                                        { return "legacy" }

func TestAgentCallTakesUserFromContext(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		ctxProject  string
		args        string
		wantCalls   int
		wantProject string
		wantErr     string
	}{
		{name: "model user_id is ignored", args: `{"prompt":"go","project_id":"picked","user_id":7}`, wantCalls: 1, wantProject: "picked"},
		{name: "current project may be named", ctxProject: "mine", args: `{"prompt":"go","project_id":"mine","user_id":7}`, wantCalls: 1, wantProject: "mine"},
		{name: "another project is rejected", ctxProject: "mine", args: `{"prompt":"go","project_id":"theirs"}`, wantErr: "does not match the current project"},
		{name: "omitted project inherits the caller sandbox", ctxProject: "mine", args: `{"prompt":"go"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ws := &recordingWorkspaceManager{}
			tool := NewAgentCallTool(nil, nil, ws)
			ctx := sandbox.WithUserID(context.Background(), 5)
			if tt.ctxProject != "" {
				ctx = sandbox.WithProjectID(ctx, tt.ctxProject)
			}
			var args agentCallArgs
			if err := json.Unmarshal([]byte(tt.args), &args); err != nil {
				t.Fatal(err)
			}
			_, response, err := tool.dispatchContext(ctx, args)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" {
				payload, _ := json.Marshal(response)
				if !strings.Contains(string(payload), tt.wantErr) || ws.calls != 0 {
					t.Fatalf("expected rejection without checkout, got %s (checkouts=%d)", payload, ws.calls)
				}
				return
			}
			if response != nil {
				t.Fatalf("unexpected response %v", response)
			}
			if ws.calls != tt.wantCalls {
				t.Fatalf("checkouts = %d, want %d", ws.calls, tt.wantCalls)
			}
			if tt.wantCalls > 0 && (ws.userID != 5 || ws.projectID != tt.wantProject) {
				t.Fatalf("checked out user=%d project=%q, want user=5 project=%q", ws.userID, ws.projectID, tt.wantProject)
			}
		})
	}
}

func TestDelegatorRebindsSystemPromptToMountedWorkspace(t *testing.T) {
	t.Parallel()

	configuredWorkdir := t.TempDir()
	mountedDir := t.TempDir()
	reg := agentpkg.NewRegistryWithWorkdir(
		config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "test", Model: "gpt-4.1-mini"}},
		[]config.AgentConfig{{Name: "coder", Model: "gpt-4.1-mini", EnableTools: true}},
		nil,
		nil,
		configuredWorkdir,
	)
	ws := &recordingWorkspaceManager{}
	delegator := NewDelegator(nil, reg, ws, 4)

	ctx := sandbox.WithAuthorizedRoot(context.Background(), mountedDir)
	cfg, err := delegator.runConfig(ctx, agent.DelegateRequest{AgentName: "coder"})
	if err != nil {
		t.Fatalf("runConfig: %v", err)
	}
	if !strings.Contains(cfg.system, mountedDir) || strings.Contains(cfg.system, configuredWorkdir) {
		t.Fatalf("delegated agent system prompt kept configured workdir %q instead of mounted %q:\n%s", configuredWorkdir, mountedDir, cfg.system)
	}
}
