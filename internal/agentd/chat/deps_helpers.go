package chat

import (
	"context"
	"fmt"
	"strings"

	"manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/agents"
	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/tools/agentcatalog"
	agenttools "manifold/internal/tools/agents"
)

func (d Deps) orchestratorToolConfig() (bool, []string, bool, bool) {
	if d.Cfg == nil {
		return false, nil, false, false
	}
	enableTools := d.Cfg.EnableTools
	allowTools := append([]string(nil), d.Cfg.ToolAllowList...)
	requestInfo := config.RequestInfoEnabled(d.Cfg.RequestInfoEnabled)
	return enableTools, allowTools, enableTools, requestInfo
}

func (d Deps) newTeamDelegator(eng *agent.Engine, teamReg *agents.Registry, em *memory.EvolvingMemory) *agenttools.Delegator {
	delegator := agenttools.NewDelegator(eng.Tools, teamReg, d.WorkspaceManager, d.maxSteps())
	if d.Cfg != nil {
		delegator.SetDefaultTimeout(d.Cfg.AgentRunTimeoutSeconds)
		level, zones, currentMax := d.Cfg.LexMinify.EngineSettings()
		delegator.SetLexMinify(level, zones, currentMax)
		delegator.SetToolOutputTokenLimit(d.Cfg.ToolOutputTokenLimit)
	}
	delegator.SetMemoryRuntime(eng.Memory)
	delegator.SetEvolvingMemory(em)
	delegator.SetBeliefMemory(eng.BeliefStore)
	delegator.SetBeliefDistiller(eng.BeliefDistiller)
	delegator.SetBeliefRetriever(eng.BeliefRetriever, eng.BeliefMaxBeliefsPerPrompt, eng.BeliefPromptTokenBudget)
	delegator.SetBeliefLifecycle(eng.BeliefGraph, eng.BeliefPromotionThreshold)
	delegator.SetPolicyEnforcer(eng.PolicyEnforcer)
	delegator.SetTeamDelegator(d.TeamDelegator)
	if eng.ReMemEnabled {
		delegator.ConfigureReMem(d.EvolvingConfig.LLM, d.EvolvingConfig.Model, d.ReMemMaxInnerSteps)
	}
	return delegator
}

func newDelegator(d Deps, eng *agent.Engine, reg *agents.Registry, em *memory.EvolvingMemory) *agenttools.Delegator {
	return d.newTeamDelegator(eng, reg, em)
}

// agentLister resolves the owner's agent registry for the
// list_active_agents tool. It returns nil when the registry is
// unavailable, which leaves the run on the server-wide fallback rather than
// failing the build.
func (d Deps) agentLister(ctx context.Context, owner int64) agentcatalog.Lister {
	if d.AgentsRegistryForUser == nil {
		return nil
	}
	reg, err := d.AgentsRegistryForUser(ctx, owner)
	if err != nil || reg == nil {
		return nil
	}
	return reg
}

func (d Deps) buildTeamRegistry(ctx context.Context, owner int64, team persist.AgentTeam, excludeName string) (*agents.Registry, error) {
	if d.Cfg == nil || d.SpecStore == nil {
		return nil, fmt.Errorf("agents unavailable")
	}
	baseRegCfg := d.Cfg.LLMClient
	if orch, ok, _ := d.SpecStore.GetByName(ctx, owner, agents.OrchestratorName); ok {
		if d.ResolveAgentAPIKey != nil {
			orch = d.ResolveAgentAPIKey(ctx, owner, orch)
		}
		baseRegCfg, _ = agents.ApplyLLMClientOverride(baseRegCfg, orch)
	}
	memberSet := make(map[string]struct{}, len(team.Members))
	for _, member := range team.Members {
		key := strings.ToLower(strings.TrimSpace(member))
		if key == "" || strings.EqualFold(key, strings.TrimSpace(excludeName)) {
			continue
		}
		memberSet[key] = struct{}{}
	}
	list, err := d.SpecStore.List(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("failed to load agents: %w", err)
	}
	filtered := make([]persist.Agent, 0, len(list))
	for _, agent := range list {
		if _, ok := memberSet[strings.ToLower(strings.TrimSpace(agent.Name))]; ok {
			if d.ResolveAgentAPIKey != nil {
				agent = d.ResolveAgentAPIKey(ctx, owner, agent)
			}
			filtered = append(filtered, agent)
		}
	}
	reg := agents.NewRegistry(baseRegCfg, agents.ConfigsFromStore(filtered), d.HTTPClient, d.BaseToolRegistry)
	reg.SetAuthResolver(d.AuthResolver)
	reg.SetMaxSteps(d.maxSteps())
	reg.SetToolOutputTokenLimit(d.Cfg.ToolOutputTokenLimit)
	reg.SetPromptOverrides(promptInstructionOverrides(d.Cfg))
	reg.SetRequestInfoEnabled(config.RequestInfoEnabled(d.Cfg.RequestInfoEnabled))
	reg.SetToolDiscovery(d.ToolIndex, true, d.Cfg.MaxDiscoveredTools)
	return reg, nil
}

// Team and agent runs need a live registry. The optional catalog in
// ordinary chat may still be unavailable during startup.
func (d Deps) requiredRegistry(ctx context.Context, owner int64) (*agents.Registry, error) {
	reg, err := d.AgentsRegistryForUser(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("agent registry unavailable: %w", err)
	}
	if reg == nil {
		return nil, fmt.Errorf("agent registry unavailable")
	}
	return reg, nil
}
