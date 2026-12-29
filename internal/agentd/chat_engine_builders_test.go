package agentd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"manifold/internal/agent"
	"manifold/internal/agent/harness"
	"manifold/internal/agent/memory"
	chatpkg "manifold/internal/agentd/chat"
	"manifold/internal/agents"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/sandbox"
	"manifold/internal/testhelpers"
	"manifold/internal/tools"
	"manifold/internal/tools/agentcatalog"
	tooldiscovery "manifold/internal/tools/discovery"
	"manifold/internal/workspaces"
)

func buildAgentTestRequest(name, systemPromptOverride, sessionID string, owner int64) chatpkg.BuildRequest {
	return chatpkg.BuildRequest{
		Name:                 name,
		SystemPromptOverride: systemPromptOverride,
		SessionID:            sessionID,
		Owner:                owner,
		MemorySettings:       defaultChatMemoryRunSettings(),
	}
}

func buildTeamTestRequest(name, sessionID string, owner int64) chatpkg.BuildRequest {
	return chatpkg.BuildRequest{
		Name:           name,
		SessionID:      sessionID,
		Owner:          owner,
		MemorySettings: defaultChatMemoryRunSettings(),
	}
}

func buildOrchestratorTestRequest(sessionID, systemPromptOverride string, owner int64, workspace *workspaces.Workspace) chatpkg.BuildRequest {
	return chatpkg.BuildRequest{
		SystemPromptOverride: systemPromptOverride,
		SessionID:            sessionID,
		Owner:                owner,
		CheckedOutWorkspace:  workspace,
		MemorySettings:       defaultChatMemoryRunSettings(),
	}
}

func enabledChatMemoryRunSettings() chatMemoryRunSettings {
	return chatMemoryRunSettings{
		MemoryEnabled:         true,
		EvolvingMemoryEnabled: true,
		BeliefMemoryEnabled:   true,
	}
}

func TestBuildAgentChatEngineUsesOverrideAndSkills(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	ctx := sandbox.WithBaseDir(context.Background(), t.TempDir())

	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:        "alpha",
		Provider:    "openai",
		Model:       "gpt-4.1-mini",
		System:      "agent system",
		EnableTools: false,
	})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	app.invalidateAgentsCache(ctx)

	req := buildAgentTestRequest("alpha", "override system", "sess-1", systemUserID)
	req.MemorySettings = enabledChatMemoryRunSettings()
	result := app.chatDeps().BuildAgent(ctx, req)
	if result.Err != nil {
		t.Fatalf("buildAgentChatEngine: %v", result.Err)
	}
	if result.ModelLabel != "alpha:gpt-4.1-mini" {
		t.Fatalf("unexpected model label: %q", result.ModelLabel)
	}
	if got := result.Engine.System; !strings.Contains(got, "override system") {
		t.Fatalf("expected override system prompt, got %q", got)
	}
	if !strings.Contains(result.Engine.System, "[memory]") {
		t.Fatalf("expected memory instructions in system prompt, got %q", result.Engine.System)
	}
	if result.Engine.Tools == nil {
		t.Fatal("expected tool registry to be set")
	}
	if result.Engine.Model != "gpt-4.1-mini" {
		t.Fatalf("unexpected model: %q", result.Engine.Model)
	}
}

func TestChatToolRegistryExposesInputRequestWhenAllowListIsNarrow(t *testing.T) {
	t.Parallel()

	base := tools.NewRegistry()
	app := &app{
		cfg:              &config.Config{EnableTools: true},
		baseToolRegistry: base,
	}

	reg := app.chatToolRegistry(true, []string{"run_cli"}, nil)
	names := tools.SchemaNames(reg)
	if !containsString(names, "request_info") {
		t.Fatalf("expected request_info to be exposed, got %v", names)
	}

	disabled := app.chatToolRegistry(false, []string{"request_info"}, nil)
	if containsString(tools.SchemaNames(disabled), "request_info") {
		t.Fatal("did not expect request_info when tools are disabled")
	}

	requestInfoOff := false
	withoutRequestInfo := app.chatToolRegistry(true, []string{"run_cli"}, &requestInfoOff)
	if containsString(tools.SchemaNames(withoutRequestInfo), "request_info") {
		t.Fatal("did not expect request_info when requestInfoEnabled is false")
	}
}

func TestBuildTeamChatEngineBuildsDelegatorAndDefaultPrompt(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	ctx := context.Background()

	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:        "lead",
		Provider:    "openai",
		Model:       "gpt-4.1",
		System:      agents.DefaultOrchestratorPrompt,
		EnableTools: true,
		AllowTools:  []string{"shell"},
	})
	if err != nil {
		t.Fatalf("upsert lead agent: %v", err)
	}
	_, err = app.specStore.Upsert(ctx, systemUserID, persistence.Agent{Name: "member-a", Provider: "openai", Model: "gpt-4.1-mini", Description: "worker member"})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	_, err = app.teamStore.Upsert(ctx, systemUserID, persistence.AgentTeam{
		Name:             "ops",
		OrchestratorName: "lead",
		Members:          []string{"lead", "member-a"},
	})
	if err != nil {
		t.Fatalf("upsert team: %v", err)
	}

	app.invalidateAgentsCache(ctx)
	result := app.chatDeps().BuildTeam(ctx, buildTeamTestRequest("ops", "sess-team", systemUserID))
	if result.Err != nil {
		t.Fatalf("buildTeamChatEngine: %v", result.Err)
	}
	if result.Engine == nil || result.Engine.Delegator == nil {
		t.Fatal("expected team engine delegator to be configured")
	}
	if result.ModelLabel != "lead:gpt-4.1" {
		t.Fatalf("unexpected model label: %q", result.ModelLabel)
	}
	if !strings.Contains(result.Engine.System, agents.DefaultOrchestratorPrompt) {
		t.Fatalf("expected default orchestrator prompt, got %q", result.Engine.System)
	}
	if result.Engine.Tools == nil {
		t.Fatal("expected team tool registry")
	}
	if result.Engine.ContextWindowTokens <= 0 {
		t.Fatalf("expected context window tokens, got %d", result.Engine.ContextWindowTokens)
	}
	if strings.Contains(result.Engine.UserPromptContext, "member-a") {
		t.Fatalf("did not expect the team roster in the user turn, got %q", result.Engine.UserPromptContext)
	}
	// The roster is reachable only through the tool, and it is scoped to the
	// team: members yes, the orchestrator itself no.
	want := []agentcatalog.Agent{{Name: "member-a", Description: "worker member"}}
	if got := dispatchAgentCatalog(t, ctx, result.Engine.Tools); !slices.Equal(got, want) {
		t.Fatalf("unexpected team roster: %#v", got)
	}
}

// dispatchAgentCatalog calls list_active_agents through a registry the
// way the engine would, so the test exercises overlay precedence rather than the
// lister it was built from.
func dispatchAgentCatalog(t *testing.T, ctx context.Context, reg tools.Registry) []agentcatalog.Agent {
	t.Helper()
	raw, err := reg.Dispatch(ctx, agentcatalog.ToolName, []byte(`{}`))
	if err != nil {
		t.Fatalf("dispatch %s: %v", agentcatalog.ToolName, err)
	}
	var payload struct {
		OK     bool                 `json:"ok"`
		Agents []agentcatalog.Agent `json:"agents"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode %s payload %s: %v", agentcatalog.ToolName, raw, err)
	}
	if !payload.OK {
		t.Fatalf("%s reported failure: %s", agentcatalog.ToolName, raw)
	}
	return payload.Agents
}

func TestBuildTeamChatEngineUsesSelectedOrchestratorAgentConfig(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	ctx := context.Background()

	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:                       "lead",
		Provider:                   "openai",
		Model:                      "gpt-4.1-mini",
		System:                     "You are the OPS TEAM ORCHESTRATOR. Always answer with the ops runbook.",
		EnableTools:                true,
		AllowTools:                 []string{"shell"},
		SummaryContextWindowTokens: 12345,
	})
	if err != nil {
		t.Fatalf("upsert lead agent: %v", err)
	}
	_, err = app.teamStore.Upsert(ctx, systemUserID, persistence.AgentTeam{
		Name:             "ops",
		OrchestratorName: "lead",
		Members:          []string{"lead"},
	})
	if err != nil {
		t.Fatalf("upsert team: %v", err)
	}

	app.invalidateAgentsCache(ctx)
	result := app.chatDeps().BuildTeam(ctx, buildTeamTestRequest("ops", "sess-team", systemUserID))
	if result.Err != nil {
		t.Fatalf("buildTeamChatEngine: %v", result.Err)
	}
	if result.Engine == nil {
		t.Fatal("expected team engine")
	}
	if !strings.Contains(result.Engine.System, "OPS TEAM ORCHESTRATOR") {
		t.Fatalf("expected team orchestrator system prompt, got %q", result.Engine.System)
	}
	if result.Engine.Model != "gpt-4.1-mini" {
		t.Fatalf("expected team orchestrator model, got %q", result.Engine.Model)
	}
	if result.ModelLabel != "lead:gpt-4.1-mini" {
		t.Fatalf("unexpected model label: %q", result.ModelLabel)
	}
	if result.Engine.ContextWindowTokens != 12345 {
		t.Fatalf("expected team context window 12345, got %d", result.Engine.ContextWindowTokens)
	}
}

func TestBuildOrchestratorChatEngineUsesOverride(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	result := app.chatDeps().BuildOrchestrator(context.Background(), buildOrchestratorTestRequest("sess-1", "override system", systemUserID, nil))
	if result.Err != nil {
		t.Fatalf("buildOrchestratorChatEngine: %v", result.Err)
	}
	if result.Engine == nil {
		t.Fatal("expected orchestrator engine")
	}
	if result.ModelLabel != "orchestrator-model" {
		t.Fatalf("unexpected model label: %q", result.ModelLabel)
	}
	if got := result.Engine.System; !strings.Contains(got, "override system") {
		t.Fatalf("expected override in system prompt, got %q", got)
	}
}

// The orchestrator learns about agents by calling the tool, which lists
// the profile's agents without putting them in the prompt.
func TestBuildOrchestratorChatEngineListsAgentsThroughTheCatalog(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	ctx := context.Background()

	if _, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{Name: "mine", Provider: "openai", Model: "gpt-4.1-mini", Description: "owned locally"}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	app.invalidateAgentsCache(ctx)

	result := app.chatDeps().BuildOrchestrator(ctx, buildOrchestratorTestRequest("sess-1", "", systemUserID, nil))
	if result.Err != nil {
		t.Fatalf("buildOrchestratorChatEngine: %v", result.Err)
	}
	if strings.Contains(result.Engine.System, "owned by") || strings.Contains(result.Engine.UserPromptContext, "owned by") {
		t.Fatalf("agent catalog leaked into the prompt: %q / %q", result.Engine.System, result.Engine.UserPromptContext)
	}
	want := []agentcatalog.Agent{{Name: "mine", Description: "owned locally"}}
	if got := dispatchAgentCatalog(t, ctx, result.Engine.Tools); !slices.Equal(got, want) {
		t.Fatalf("expected the local agents, got %#v", got)
	}
}

func TestBuildOrchestratorChatEnginePreservesZeroMaxSteps(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.MaxSteps = 0
	app.engine.MaxSteps = 0

	result := app.chatDeps().BuildOrchestrator(context.Background(), buildOrchestratorTestRequest("sess-1", "", systemUserID, nil))
	if result.Err != nil {
		t.Fatalf("buildOrchestratorChatEngine: %v", result.Err)
	}
	if result.Engine.MaxSteps != 0 {
		t.Fatalf("expected unbounded max steps, got %d", result.Engine.MaxSteps)
	}
}

func TestBuildChatEnginesCarryHarnessConfig(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.Harness = config.HarnessConfig{
		Enabled:           true,
		Mode:              "workflow",
		RescueEnabled:     true,
		MaxRetriesPerStep: 5,
		MaxToolErrors:     4,
		TerminalTools:     []string{"agent_response"},
		RequiredSteps:     []string{"search"},
		Compact: config.HarnessCompactConfig{
			Enabled:         true,
			KeepRecentSteps: 6,
			PhaseThresholds: []float64{0.5, 0.8},
		},
	}
	app.engine.HarnessEnabled = app.cfg.Harness.Enabled
	app.engine.HarnessConfig = chatpkg.HarnessRunConfig(app.cfg.Harness)

	ctx := context.Background()
	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:        "alpha",
		Provider:    "openai",
		Model:       "gpt-4.1-mini",
		System:      "agent system",
		EnableTools: true,
	})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	_, err = app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:        "lead",
		Provider:    "openai",
		Model:       "gpt-4.1-mini",
		EnableTools: true,
	})
	if err != nil {
		t.Fatalf("upsert team orchestrator: %v", err)
	}
	_, err = app.teamStore.Upsert(ctx, systemUserID, persistence.AgentTeam{
		Name:             "ops",
		OrchestratorName: "lead",
		Members:          []string{"lead"},
	})
	if err != nil {
		t.Fatalf("upsert team: %v", err)
	}

	app.cfg.MaxToolParallelism = 3
	app.invalidateAgentsCache(ctx)
	orchestrator := app.chatDeps().BuildOrchestrator(ctx, buildOrchestratorTestRequest("sess-1", "", systemUserID, nil))
	agent := app.chatDeps().BuildAgent(ctx, buildAgentTestRequest("alpha", "", "sess-2", systemUserID))
	team := app.chatDeps().BuildTeam(ctx, buildTeamTestRequest("ops", "sess-3", systemUserID))

	for name, result := range map[string]chatpkg.BuildResult{
		"orchestrator": orchestrator,
		"agent":        agent,
		"team":         team,
	} {
		if result.Err != nil {
			t.Fatalf("%s build error: %v", name, result.Err)
		}
		if result.Engine == nil || result.Engine.MaxToolParallelism != 3 {
			t.Fatalf("%s did not inherit the configured parallel tool limit", name)
		}
		if result.Engine == nil || !result.Engine.HarnessEnabled {
			t.Fatalf("%s expected harness enabled, got %+v", name, result.Engine)
		}
		if result.Engine.HarnessConfig.Mode != harness.ModeWorkflow || result.Engine.HarnessConfig.MaxRetriesPerStep != 5 || result.Engine.HarnessConfig.MaxToolErrors != 4 {
			t.Fatalf("%s unexpected harness config: %+v", name, result.Engine.HarnessConfig)
		}
		if !result.Engine.HarnessConfig.RescueEnabled {
			t.Fatalf("%s expected rescue enabled", name)
		}
		if !reflect.DeepEqual(result.Engine.HarnessConfig.Workflow.RequiredSteps, []string{"search"}) {
			t.Fatalf("%s unexpected required steps: %+v", name, result.Engine.HarnessConfig.Workflow.RequiredSteps)
		}
		if !result.Engine.HarnessConfig.Compact.Enabled || result.Engine.HarnessConfig.Compact.KeepRecentSteps != 6 || !reflect.DeepEqual(result.Engine.HarnessConfig.Compact.PhaseThresholds, []float64{0.5, 0.8}) {
			t.Fatalf("%s unexpected compact config: %+v", name, result.Engine.HarnessConfig.Compact)
		}
	}
}

func TestBuildChatEnginesApplyPerTargetHarnessOverrides(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.Harness = config.HarnessConfig{
		Enabled:       false,
		Mode:          "guarded_chat",
		TerminalTools: []string{"agent_response"},
	}
	app.engine.HarnessEnabled = app.cfg.Harness.Enabled
	app.engine.HarnessConfig = chatpkg.HarnessRunConfig(app.cfg.Harness)

	ctx := context.Background()
	override := &persistence.AgentHarness{
		Enabled:           true,
		Mode:              "workflow",
		MaxRetriesPerStep: 6,
		TerminalTools:     []string{"agent_response"},
		RequiredSteps:     []string{"search"},
	}
	// The orchestrator's stored harness reaches the base engine when it is
	// saved (applyOrchestratorUpdate); agents and teams apply theirs
	// per run.
	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:        "alpha",
		Provider:    "openai",
		Model:       "gpt-4.1-mini",
		EnableTools: true,
		Harness:     override,
	})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	app.invalidateAgentsCache(ctx)
	_, err = app.specStore.Upsert(ctx, systemUserID, persistence.Agent{Name: "lead", Provider: "openai", Model: "gpt-4.1-mini", EnableTools: true, Harness: override})
	if err != nil {
		t.Fatalf("upsert team orchestrator: %v", err)
	}
	_, err = app.specStore.Upsert(ctx, systemUserID, persistence.Agent{Name: "member-a", Provider: "openai", Model: "gpt-4.1-mini"})
	if err != nil {
		t.Fatalf("upsert team member: %v", err)
	}
	_, err = app.teamStore.Upsert(ctx, systemUserID, persistence.AgentTeam{
		Name:             "ops",
		OrchestratorName: "lead",
		Members:          []string{"lead", "member-a"},
	})
	if err != nil {
		t.Fatalf("upsert team: %v", err)
	}

	app.invalidateAgentsCache(ctx)
	agent := app.chatDeps().BuildAgent(ctx, buildAgentTestRequest("alpha", "", "sess-2", systemUserID))
	team := app.chatDeps().BuildTeam(ctx, buildTeamTestRequest("ops", "sess-3", systemUserID))

	for name, result := range map[string]chatpkg.BuildResult{
		"agent": agent,
		"team":  team,
	} {
		if result.Err != nil {
			t.Fatalf("%s build error: %v", name, result.Err)
		}
		if result.Engine == nil || !result.Engine.HarnessEnabled {
			t.Fatalf("%s expected harness override enabled, got %+v", name, result.Engine)
		}
		if result.Engine.HarnessConfig.Mode != harness.ModeWorkflow || result.Engine.HarnessConfig.MaxRetriesPerStep != 6 {
			t.Fatalf("%s unexpected harness override: %+v", name, result.Engine.HarnessConfig)
		}
		if !reflect.DeepEqual(result.Engine.HarnessConfig.Workflow.RequiredSteps, []string{"search"}) {
			t.Fatalf("%s unexpected required steps: %+v", name, result.Engine.HarnessConfig.Workflow.RequiredSteps)
		}
	}
}

func TestBuildAgentChatEngineUsesSkillSearchWhenAutoDiscoverEnabled(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.AutoDiscover = true
	app.baseToolRegistry.Register(staticTool{name: "read_file", description: "Read files from disk"})
	app.setToolViews(tooldiscovery.NewToolIndex(app.baseToolRegistry.Schemas()), nil)
	ctx := sandbox.WithBaseDir(context.Background(), skillProjectDir(t, "pdf-context-builder", "Extract text and structure from PDF files."))

	autoDiscover := true
	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:         "alpha",
		Provider:     "openai",
		Model:        "gpt-4.1-mini",
		System:       "agent system",
		EnableTools:  true,
		AutoDiscover: &autoDiscover,
	})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	app.invalidateAgentsCache(ctx)

	result := app.chatDeps().BuildAgent(ctx, buildAgentTestRequest("alpha", "", "sess-1", systemUserID))
	if result.Err != nil {
		t.Fatalf("buildAgentChatEngine: %v", result.Err)
	}
	if strings.Contains(result.Engine.System, "## Skills") {
		t.Fatalf("expected skill catalog to be deferred, got %q", result.Engine.System)
	}
	if !strings.Contains(result.Engine.System, "[skill_discovery]") {
		t.Fatalf("expected skill discovery instructions, got %q", result.Engine.System)
	}
	if !containsTool(result.Engine.Tools, "skill_search") {
		t.Fatalf("expected skill_search tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
	if !containsTool(result.Engine.Tools, "skill_read") {
		t.Fatalf("expected skill_read tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
}

func TestRefreshToolDiscoveryIndexMakesDynamicMCPToolSearchable(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.AutoDiscover = true
	app.cfg.EnableTools = true
	app.setToolViews(tooldiscovery.NewToolIndex(app.baseToolRegistry.Schemas()), nil)
	app.refreshOrchestratorToolRegistry()

	ctx := context.Background()
	autoDiscover := true
	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:         "alpha",
		Provider:     "openai",
		Model:        "gpt-4.1-mini",
		System:       "agent system",
		EnableTools:  true,
		AutoDiscover: &autoDiscover,
	})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	app.invalidateAgentsCache(ctx)

	const dynamicTool = "oauth_mcp_lookup"
	app.baseToolRegistry.Register(mcpStaticTool{staticTool: staticTool{name: dynamicTool, description: "Lookup remote OAuth MCP resources"}})
	if _, ok := app.currentTools().index.Lookup(dynamicTool); ok {
		t.Fatalf("expected initial tool index to be stale before refresh")
	}

	app.refreshToolDiscoveryIndex()

	orchestrator := app.chatDeps().BuildOrchestrator(ctx, buildOrchestratorTestRequest("sess-1", "", systemUserID, nil))
	if orchestrator.Err != nil {
		t.Fatalf("buildOrchestratorChatEngine: %v", orchestrator.Err)
	}
	assertToolSearchPromotes(t, orchestrator.Engine.Tools, dynamicTool)

	agent := app.chatDeps().BuildAgent(ctx, buildAgentTestRequest("alpha", "", "sess-2", systemUserID))
	if agent.Err != nil {
		t.Fatalf("buildAgentChatEngine: %v", agent.Err)
	}
	assertToolSearchPromotes(t, agent.Engine.Tools, dynamicTool)
}

func TestBuildOrchestratorChatEngineKeepsSkillMetadataAmbientWhenToolsDisabled(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.AutoDiscover = true
	app.cfg.EnableTools = false
	projectDir := skillProjectDir(t, "deploy-runbook", "Deploy the application safely.")
	result := app.chatDeps().BuildOrchestrator(context.Background(), buildOrchestratorTestRequest("sess-1", "", systemUserID, &workspaces.Workspace{BaseDir: projectDir}))
	if result.Err != nil {
		t.Fatalf("buildOrchestratorChatEngine: %v", result.Err)
	}
	// The metadata is the trigger surface and rides the cached system prompt in
	// every mode; the user turn no longer re-pays for it on each message.
	if !strings.Contains(result.Engine.System, "[available_skills]") {
		t.Fatalf("expected skill catalog in system prompt, got %q", result.Engine.System)
	}
	if !strings.Contains(result.Engine.System, "deploy-runbook") {
		t.Fatalf("expected skill entry in system prompt, got %q", result.Engine.System)
	}
	if strings.Contains(result.Engine.UserPromptContext, "deploy-runbook") {
		t.Fatalf("skills metadata should not ride the user turn, got %q", result.Engine.UserPromptContext)
	}
	// Without tools there is no read path, so no skill tools and no discovery
	// instructions that would reference them.
	if containsTool(result.Engine.Tools, "skill_search") {
		t.Fatalf("did not expect skill_search tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
	if containsTool(result.Engine.Tools, "skill_read") {
		t.Fatalf("did not expect skill_read tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
	if strings.Contains(result.Engine.System, "[skill_discovery]") {
		t.Fatalf("discovery instructions reference tools that are not available, got %q", result.Engine.System)
	}
}

func TestBuildOrchestratorChatEngineUsesSkillSearchWhenAutoDiscoverEnabled(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.AutoDiscover = true
	app.cfg.EnableTools = true
	app.baseToolRegistry.Register(staticTool{name: "read_file", description: "Read files from disk"})
	app.setToolViews(tooldiscovery.NewToolIndex(app.baseToolRegistry.Schemas()), nil)
	projectDir := skillProjectDir(t, "incident-response", "Handle production incidents with a runbook.")

	result := app.chatDeps().BuildOrchestrator(context.Background(), buildOrchestratorTestRequest("sess-1", "", systemUserID, &workspaces.Workspace{BaseDir: projectDir}))
	if result.Err != nil {
		t.Fatalf("buildOrchestratorChatEngine: %v", result.Err)
	}
	// Discovery mode used to hide the metadata entirely behind skill_search —
	// but a skill triggers when the model recognizes the task in its
	// description, and it cannot recognize what it cannot see.
	if !strings.Contains(result.Engine.System, "[available_skills]") {
		t.Fatalf("expected ambient skill catalog in system prompt, got %q", result.Engine.System)
	}
	if !strings.Contains(result.Engine.System, "incident-response") {
		t.Fatalf("expected skill entry in system prompt, got %q", result.Engine.System)
	}
	if !strings.Contains(result.Engine.System, "[skill_discovery]") {
		t.Fatalf("expected skill discovery instructions, got %q", result.Engine.System)
	}
	// The skill catalog is session-stable; the MCP tool catalog is not. The
	// stable block must come first or the cache splitter loses it.
	if skillsIdx, toolsIdx := strings.Index(result.Engine.System, "[available_skills]"), strings.Index(result.Engine.System, "[/available_tools]"); toolsIdx >= 0 && skillsIdx > toolsIdx {
		t.Fatalf("skill catalog landed after the volatile tool catalog:\n%s", result.Engine.System)
	}
	if !containsTool(result.Engine.Tools, "skill_search") {
		t.Fatalf("expected skill_search tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
	if !containsTool(result.Engine.Tools, "skill_read") {
		t.Fatalf("expected skill_read tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
}

func TestBuildOrchestratorChatEngineUsesSkillSearchWhenLegacyAutoDiscoverIsDisabled(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.AutoDiscover = false
	app.cfg.EnableTools = true
	projectDir := skillProjectDir(t, "release-checklist", "Coordinate a production release checklist.")

	result := app.chatDeps().BuildOrchestrator(context.Background(), buildOrchestratorTestRequest("sess-1", "", systemUserID, &workspaces.Workspace{BaseDir: projectDir}))
	if result.Err != nil {
		t.Fatalf("buildOrchestratorChatEngine: %v", result.Err)
	}
	if strings.Contains(result.Engine.UserPromptContext, "## Skills") {
		t.Fatalf("expected deferred skills, got %q", result.Engine.UserPromptContext)
	}
	if !containsTool(result.Engine.Tools, "skill_search") {
		t.Fatalf("expected skill_search tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
	if !containsTool(result.Engine.Tools, "skill_read") {
		t.Fatalf("expected skill_read tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
}

func TestBuildTeamChatEngineUsesSkillSearchWhenAutoDiscoverEnabled(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.cfg.AutoDiscover = true
	app.baseToolRegistry.Register(staticTool{name: "read_file", description: "Read files from disk"})
	app.setToolViews(tooldiscovery.NewToolIndex(app.baseToolRegistry.Schemas()), nil)
	ctx := sandbox.WithBaseDir(context.Background(), skillProjectDir(t, "release-checklist", "Coordinate a production release checklist."))

	autoDiscover := true
	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:         "lead",
		Provider:     "openai",
		Model:        "gpt-4.1-mini",
		EnableTools:  true,
		AutoDiscover: &autoDiscover,
		AllowTools:   []string{"read_file"},
	})
	if err != nil {
		t.Fatalf("upsert team orchestrator: %v", err)
	}
	_, err = app.specStore.Upsert(ctx, systemUserID, persistence.Agent{Name: "member-a", Provider: "openai", Model: "gpt-4.1-mini"})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	_, err = app.teamStore.Upsert(ctx, systemUserID, persistence.AgentTeam{
		Name:             "ops",
		OrchestratorName: "lead",
		Members:          []string{"lead", "member-a"},
	})
	if err != nil {
		t.Fatalf("upsert team: %v", err)
	}

	app.invalidateAgentsCache(ctx)
	result := app.chatDeps().BuildTeam(ctx, buildTeamTestRequest("ops", "sess-team", systemUserID))
	if result.Err != nil {
		t.Fatalf("buildTeamChatEngine: %v", result.Err)
	}
	if strings.Contains(result.Engine.System, "## Skills") {
		t.Fatalf("expected deferred skills in team prompt, got %q", result.Engine.System)
	}
	if !strings.Contains(result.Engine.System, "[skill_discovery]") {
		t.Fatalf("expected skill discovery instructions, got %q", result.Engine.System)
	}
	if !containsTool(result.Engine.Tools, "skill_search") {
		t.Fatalf("expected skill_search tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
	if !containsTool(result.Engine.Tools, "skill_read") {
		t.Fatalf("expected skill_read tool, got %v", tools.SchemaNames(result.Engine.Tools))
	}
}

func TestBuildAgentChatEngineAttachesSessionEvolvingMemory(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.evolvingCfg = memory.EvolvingMemoryConfig{LLM: app.llm}
	ctx := sandbox.WithBaseDir(context.Background(), t.TempDir())

	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:        "alpha",
		Provider:    "openai",
		Model:       "gpt-4.1-mini",
		System:      "agent system",
		EnableTools: true,
	})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	app.invalidateAgentsCache(ctx)

	req := buildAgentTestRequest("alpha", "", "sess-42", systemUserID)
	req.MemorySettings = enabledChatMemoryRunSettings()
	result := app.chatDeps().BuildAgent(ctx, req)
	if result.Err != nil {
		t.Fatalf("buildAgentChatEngine: %v", result.Err)
	}
	if result.Engine.EvolvingMemory == nil {
		t.Fatal("expected agent engine evolving memory")
	}
	if result.Engine.SessionID != "sess-42" {
		t.Fatalf("expected session id sess-42, got %q", result.Engine.SessionID)
	}
	if result.Engine.Delegator == nil {
		t.Fatal("expected agent delegator")
	}
}

func TestBuildAgentChatEngineCanDisableSessionEvolvingMemory(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.evolvingCfg = memory.EvolvingMemoryConfig{LLM: app.llm}
	app.engine.ReMemEnabled = true
	ctx := sandbox.WithBaseDir(context.Background(), t.TempDir())

	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:        "alpha",
		Provider:    "openai",
		Model:       "gpt-4.1-mini",
		System:      "agent system",
		EnableTools: true,
	})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	app.invalidateAgentsCache(ctx)

	result := app.chatDeps().BuildAgent(ctx, chatpkg.BuildRequest{
		Name:      "alpha",
		SessionID: "sess-42",
		Owner:     systemUserID,
		MemorySettings: chatMemoryRunSettings{
			EvolvingMemoryEnabled: false,
			BeliefMemoryEnabled:   true,
		},
	})
	if result.Err != nil {
		t.Fatalf("buildAgentChatEngine: %v", result.Err)
	}
	if result.Engine.EvolvingMemory != nil || result.Engine.ReMemEnabled || result.Engine.ReMemController != nil {
		t.Fatalf("expected evolving memory and ReMem disabled, got memory=%v remem=%v controller=%v", result.Engine.EvolvingMemory, result.Engine.ReMemEnabled, result.Engine.ReMemController)
	}
	if !result.Engine.DisableEvolvingMemory {
		t.Fatal("expected DisableEvolvingMemory flag")
	}
	if strings.Contains(result.Engine.System, "[memory]") {
		t.Fatalf("did not expect memory instructions when evolving memory is disabled: %q", result.Engine.System)
	}
}

func TestApplyChatMemorySettingsCanDisableBeliefMemory(t *testing.T) {
	t.Parallel()

	eng := &agent.Engine{
		BeliefMaxBeliefsPerPrompt: 4,
		BeliefPromptTokenBudget:   700,
		BeliefPromotionThreshold:  0.8,
	}
	applyChatMemorySettingsToEngine(eng, chatMemoryRunSettings{
		EvolvingMemoryEnabled: true,
		BeliefMemoryEnabled:   false,
	})

	if !eng.DisableBeliefMemory {
		t.Fatal("expected DisableBeliefMemory flag")
	}
	if eng.BeliefMaxBeliefsPerPrompt != 0 || eng.BeliefPromptTokenBudget != 0 || eng.BeliefPromotionThreshold != 0 {
		t.Fatalf("expected belief runtime settings cleared, got %+v", eng)
	}
}

func TestBuildTeamChatEngineAttachesSessionEvolvingMemory(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	app.evolvingCfg = memory.EvolvingMemoryConfig{LLM: app.llm}
	ctx := context.Background()

	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{Name: "lead", Provider: "openai", Model: "gpt-4.1-mini", EnableTools: true})
	if err != nil {
		t.Fatalf("upsert team orchestrator: %v", err)
	}
	_, err = app.specStore.Upsert(ctx, systemUserID, persistence.Agent{Name: "member-a", Provider: "openai", Model: "gpt-4.1-mini"})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	_, err = app.teamStore.Upsert(ctx, systemUserID, persistence.AgentTeam{
		Name:             "ops",
		OrchestratorName: "lead",
		Members:          []string{"lead", "member-a"},
	})
	if err != nil {
		t.Fatalf("upsert team: %v", err)
	}

	app.invalidateAgentsCache(ctx)
	req := buildTeamTestRequest("ops", "sess-team", systemUserID)
	req.MemorySettings = enabledChatMemoryRunSettings()
	app.invalidateAgentsCache(ctx)
	result := app.chatDeps().BuildTeam(ctx, req)
	if result.Err != nil {
		t.Fatalf("buildTeamChatEngine: %v", result.Err)
	}
	if result.Engine.EvolvingMemory == nil {
		t.Fatal("expected team engine evolving memory")
	}
	if result.Engine.SessionID != "sess-team" {
		t.Fatalf("expected session id sess-team, got %q", result.Engine.SessionID)
	}
	if result.Engine.Delegator == nil {
		t.Fatal("expected team delegator")
	}
}

func TestChatBuildersRebindSystemPromptToMountedProject(t *testing.T) {
	t.Parallel()

	app := newChatEngineBuilderTestApp(t)
	configuredWorkdir := t.TempDir()
	mountedDir := t.TempDir()
	app.cfg.Workdir = configuredWorkdir
	app.engine.System = app.composeSystemPrompt()

	ctx := context.Background()
	_, err := app.specStore.Upsert(ctx, systemUserID, persistence.Agent{
		Name:        "researcher",
		Provider:    "openai",
		Model:       "gpt-4.1-mini",
		EnableTools: true,
	})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	_, err = app.teamStore.Upsert(ctx, systemUserID, persistence.AgentTeam{
		Name:             "ops",
		OrchestratorName: "researcher",
		Members:          []string{"researcher"},
	})
	if err != nil {
		t.Fatalf("upsert team: %v", err)
	}
	app.invalidateAgentsCache(ctx)

	runCtx := sandbox.WithAuthorizedRoot(ctx, mountedDir)
	ws := &workspaces.Workspace{ProjectID: "mounted-proj", BaseDir: mountedDir, Mode: "mounted"}

	orch := app.chatDeps().BuildOrchestrator(runCtx, buildOrchestratorTestRequest("sess-orch", "", systemUserID, ws))
	if orch.Err != nil {
		t.Fatalf("BuildOrchestrator: %v", orch.Err)
	}
	if !strings.Contains(orch.Engine.System, mountedDir) || strings.Contains(orch.Engine.System, configuredWorkdir) {
		t.Fatalf("orchestrator system prompt kept configured workdir %q instead of mounted %q:\n%s", configuredWorkdir, mountedDir, orch.Engine.System)
	}

	agentReq := buildAgentTestRequest("researcher", "", "sess-agent", systemUserID)
	agentReq.CheckedOutWorkspace = ws
	agentBuild := app.chatDeps().BuildAgent(runCtx, agentReq)
	if agentBuild.Err != nil {
		t.Fatalf("BuildAgent: %v", agentBuild.Err)
	}
	if !strings.Contains(agentBuild.Engine.System, mountedDir) || strings.Contains(agentBuild.Engine.System, configuredWorkdir) {
		t.Fatalf("agent system prompt kept configured workdir %q instead of mounted %q:\n%s", configuredWorkdir, mountedDir, agentBuild.Engine.System)
	}

	teamReq := buildTeamTestRequest("ops", "sess-team", systemUserID)
	teamReq.CheckedOutWorkspace = ws
	teamBuild := app.chatDeps().BuildTeam(runCtx, teamReq)
	if teamBuild.Err != nil {
		t.Fatalf("BuildTeam: %v", teamBuild.Err)
	}
	if !strings.Contains(teamBuild.Engine.System, mountedDir) || strings.Contains(teamBuild.Engine.System, configuredWorkdir) {
		t.Fatalf("team system prompt kept configured workdir %q instead of mounted %q:\n%s", configuredWorkdir, mountedDir, teamBuild.Engine.System)
	}
}

type staticTool struct {
	name        string
	description string
}

type mcpStaticTool struct{ staticTool }

func (mcpStaticTool) ToolOrigin() tools.ToolOrigin { return tools.ToolOriginMCP }

func (t staticTool) Name() string { return t.name }

func (t staticTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.name,
		"description": t.description,
		"parameters": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t staticTool) Call(context.Context, json.RawMessage) (any, error) {
	return map[string]any{"ok": true}, nil
}

func containsTool(reg tools.Registry, name string) bool {
	return slices.Contains(tools.SchemaNames(reg), name)
}

func assertToolSearchPromotes(t *testing.T, reg tools.Registry, name string) {
	t.Helper()
	if reg == nil {
		t.Fatal("expected tool registry")
	}
	if containsTool(reg, name) {
		t.Fatalf("expected %s to be hidden before search, got %v", name, tools.SchemaNames(reg))
	}
	raw, err := json.Marshal(map[string]any{"names": []string{name}})
	if err != nil {
		t.Fatalf("marshal tool_search args: %v", err)
	}
	payload, err := reg.Dispatch(context.Background(), "tool_search", raw)
	if err != nil {
		t.Fatalf("tool_search dispatch: %v", err)
	}
	if !containsTool(reg, name) {
		t.Fatalf("expected %s to be promoted after tool_search; payload=%s tools=%v", name, payload, tools.SchemaNames(reg))
	}
}

func skillProjectDir(t *testing.T, name, description string) string {
	t.Helper()
	projectDir := t.TempDir()
	skillPath := filepath.Join(projectDir, "skills", name, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		t.Fatalf("mkdir skills dir: %v", err)
	}
	content := strings.Join([]string{
		"---",
		"name: " + name,
		"description: " + description,
		"metadata:",
		"  short-description: " + description,
		"---",
		"# " + name,
	}, "\n")
	if err := os.WriteFile(skillPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	return projectDir
}

func newChatEngineBuilderTestApp(t *testing.T) *app {
	t.Helper()

	baseTools := tools.NewRegistry()
	baseProvider := &testhelpers.FakeProvider{Resp: llm.Message{Role: "assistant", Content: "ok"}}
	return &app{
		cfg: &config.Config{
			Workdir:        ".",
			EnableTools:    true,
			SystemPrompt:   "base system",
			MaxSteps:       8,
			LLMClient:      config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{Model: "gpt-4.1", BaseURL: "https://api.example.com", APIKey: "secret"}},
			SummaryEnabled: true,
		},
		httpClient:       nil,
		llm:              baseProvider,
		baseToolRegistry: baseTools,
		specStore:        databases.NewMemoryAgentsStore(),
		teamStore:        databases.NewMemoryAgentTeamsStore(),
		specRegistry:     agents.NewRegistry(config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{Model: "gpt-4.1"}}, nil, nil, baseTools),
		engine: &agent.Engine{
			LLM:    baseProvider,
			Tools:  baseTools,
			Model:  "orchestrator-model",
			System: "base orchestrator system",
		},
	}
}

func containsString(values []string, want string) bool {
	return slices.Contains(values, want)
}
