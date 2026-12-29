package agentd

import (
	"context"
	"strings"

	"manifold/internal/agent/prompts"
	"manifold/internal/agents"
	"manifold/internal/config"
	"manifold/internal/sandbox"
)

func promptInstructionOverrides(cfg *config.Config) prompts.InstructionOverrides {
	if cfg == nil {
		return prompts.InstructionOverrides{}
	}
	return prompts.InstructionOverrides{
		BaseSystem:                 cfg.PromptOverrides.BaseSystem,
		MemoryInstructions:         cfg.PromptOverrides.MemoryInstructions,
		ToolDiscoveryInstructions:  cfg.PromptOverrides.ToolDiscoveryInstructions,
		SkillDiscoveryInstructions: cfg.PromptOverrides.SkillDiscoveryInstructions,
		ToolDiscoveryDirective:     cfg.PromptOverrides.ToolDiscoveryDirective,
	}
}

// composeSystemPrompt builds the stable base system prompt (including AGENTS.md,
// if present). Dynamic agent catalogs are inserted after the static prompt
// boundary so provider system-prompt caches remain effective.
func (a *app) composeSystemPrompt() string {
	systemPrompt := prompts.DefaultSystemPromptForMode(a.cfg.Workdir, a.cfg.Exec.Sandbox.EffectiveMode(), a.orchestratorSystemPrompt(), promptInstructionOverrides(a.cfg))
	if a.cfg.EnableTools && config.RequestInfoEnabled(a.cfg.RequestInfoEnabled) {
		systemPrompt = prompts.EnsureRequestInfoInstructions(systemPrompt)
	}
	return systemPrompt
}

// composeSystemPromptForUserWithOverride builds the stable base system prompt
// (including AGENTS.md) around systemPrompt. Agents are not named in any
// prompt; agents discover them through the list_active_agents tool.
func (a *app) composeSystemPromptForUserWithOverride(ctx context.Context, userID int64, systemPrompt string) string {
	workdir := sandbox.ResolveBaseDir(ctx, a.cfg.Workdir)
	return prompts.DefaultSystemPromptForMode(workdir, a.cfg.Exec.Sandbox.EffectiveMode(), systemPrompt, promptInstructionOverrides(a.cfg))
}

func (a *app) orchestratorSystemPrompt() string {
	if a == nil || a.cfg == nil {
		return agents.DefaultOrchestratorPrompt
	}
	if prompt := strings.TrimSpace(a.cfg.SystemPrompt); prompt != "" {
		return prompt
	}
	return agents.DefaultOrchestratorPrompt
}

// refreshEngineSystemPrompt recomputes and assigns the system prompt on the live engine.
func (a *app) refreshEngineSystemPrompt() {
	if a.engine == nil {
		return
	}
	a.engine.System = a.composeSystemPrompt()
}
