package agentd

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/agent/skillstate"
	"manifold/internal/workspaces"
)

// stateSkillProjectDir writes a project containing one state-mode skill and
// returns the project directory.
func stateSkillProjectDir(t *testing.T, name, body string) string {
	t.Helper()
	projectDir := t.TempDir()
	skillPath := filepath.Join(projectDir, "skills", name, "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(skillPath), 0o755))
	require.NoError(t, os.WriteFile(skillPath, []byte(body), 0o644))
	return projectDir
}

const warehouseStateSkill = `---
name: warehouse
description: Track shelf occupancy over a long horizon.
execution:
  mode: state
  max_steps: 150
  state_schema:
    inventory:
      type: object
      required: true
    processed: integer
  initial_state:
    inventory: {}
    processed: 0
---
# warehouse

Keep every shelf accounted for. Record each change in the execution state.
`

func TestBuildOrchestratorEnablesStateModeForStateSkill(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.SkillState.Enabled = true
	app.cfg.SkillState.MaxSteps = 20
	projectDir := stateSkillProjectDir(t, "warehouse", warehouseStateSkill)

	req := buildOrchestratorTestRequest("sess-state", "", 7, &workspaces.Workspace{BaseDir: projectDir})
	req.SkillID = "project:warehouse"

	result := app.chatDeps().BuildOrchestrator(context.Background(), req)
	require.NoError(t, result.Err)
	require.NotNil(t, result.Engine)

	eng := result.Engine
	require.True(t, eng.SkillStateEnabled)
	require.Equal(t, "project:warehouse", eng.SkillStateSpec.SkillID)
	require.Contains(t, eng.SkillStateSpec.Instructions, "Keep every shelf accounted for.")
	require.NotContains(t, eng.SkillStateSpec.Instructions, "mode: state", "frontmatter is metadata, not instructions")

	require.Contains(t, eng.SkillStateSpec.Schema, "inventory")
	require.True(t, eng.SkillStateSpec.Schema["inventory"].Required)
	require.Equal(t, map[string]any{"inventory": map[string]any{}, "processed": float64(0)}, eng.SkillStateSpec.InitialState)

	require.Equal(t, 150, eng.SkillStateConfig.MaxSteps, "the skill's horizon overrides the config default")
}

func TestBuildOrchestratorLeavesStateModeOffWhenNotSelected(t *testing.T) {
	t.Parallel()

	projectDir := stateSkillProjectDir(t, "warehouse", warehouseStateSkill)

	tests := []struct {
		name    string
		enabled bool
		skillID string
	}{
		{name: "no skill requested", enabled: true, skillID: ""},
		{name: "feature disabled in config", enabled: false, skillID: "project:warehouse"},
		{name: "unknown skill id", enabled: true, skillID: "project:nonexistent"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			app := newChatEngineBuilderTestApp(t)
			app.cfg.SkillState.Enabled = tt.enabled

			req := buildOrchestratorTestRequest("sess-off", "", 7, &workspaces.Workspace{BaseDir: projectDir})
			req.SkillID = tt.skillID

			result := app.chatDeps().BuildOrchestrator(context.Background(), req)
			require.NoError(t, result.Err)
			require.False(t, result.Engine.SkillStateEnabled, "the run must stay on the transcript loop")
		})
	}
}

// A skill without an execution block must keep running as a normal skill even
// when it is explicitly selected.
func TestBuildOrchestratorIgnoresStateModeForPlainSkill(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.SkillState.Enabled = true
	projectDir := skillProjectDir(t, "deploy-runbook", "Deploy the application safely.")

	req := buildOrchestratorTestRequest("sess-plain", "", 7, &workspaces.Workspace{BaseDir: projectDir})
	req.SkillID = "project:deploy-runbook"

	result := app.chatDeps().BuildOrchestrator(context.Background(), req)
	require.NoError(t, result.Err)
	require.False(t, result.Engine.SkillStateEnabled)
}

// A malformed execution block fails the skill at load, so it never reaches the
// catalog and cannot silently run as a transcript skill under a state name.
func TestMalformedStateSkillDoesNotLoad(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.SkillState.Enabled = true
	projectDir := stateSkillProjectDir(t, "broken", `---
name: broken
description: A skill with an invalid execution block.
execution:
  mode: state
  state_schema:
    inventory: widget
---
# broken
`)

	req := buildOrchestratorTestRequest("sess-broken", "", 7, &workspaces.Workspace{BaseDir: projectDir})
	req.SkillID = "project:broken"

	result := app.chatDeps().BuildOrchestrator(context.Background(), req)
	require.NoError(t, result.Err)
	require.False(t, result.Engine.SkillStateEnabled)
	require.NotContains(t, result.Engine.System, "broken", "a skill that fails to load is not advertised")
}

func TestSkillStateSSEPayload(t *testing.T) {
	t.Parallel()

	payload := buildChatSkillStatePayload(agentSkillStateTransition())

	require.Equal(t, "skill_state", payload.Type)
	require.Equal(t, 3, payload.Step)
	require.Equal(t, 4, payload.Version)
	require.Equal(t, map[string]any{"processed": 2.0}, payload.State)
	require.Equal(t, map[string]any{"processed": 2.0}, payload.Patch)
	require.Equal(t, "shelf_op", payload.Action)
	require.Equal(t, 2, payload.Attempts)

	require.Len(t, payload.Diagnostics, 1)
	require.Equal(t, string(skillstate.SeverityWarning), payload.Diagnostics[0].Severity)
	require.Equal(t, skillstate.CodeFullStateResend, payload.Diagnostics[0].Code)
	require.Equal(t, "state_patch", payload.Diagnostics[0].Path)
}

func agentSkillStateTransition() agent.SkillStateTransition {
	return agent.SkillStateTransition{
		Step:      3,
		Version:   4,
		State:     map[string]any{"processed": 2.0},
		Patch:     map[string]any{"processed": 2.0},
		Action:    "shelf_op",
		Reasoning: "reasoning is streamed as deltas, not repeated in this payload",
		Attempts:  2,
		Diagnostics: []skillstate.Diagnostic{{
			Severity: skillstate.SeverityWarning,
			Code:     skillstate.CodeFullStateResend,
			Path:     "state_patch",
			Message:  "resend detected",
		}},
	}
}
