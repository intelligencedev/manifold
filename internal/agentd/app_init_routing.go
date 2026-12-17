package agentd

import (
	"context"
	"net/http"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	"manifold/internal/mcpclient"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/skills"
	"manifold/internal/specialists"
	"manifold/internal/tools"
	agenttools "manifold/internal/tools/agents"
	tooldiscovery "manifold/internal/tools/discovery"
	"manifold/internal/tools/specialistcatalog"
	"manifold/internal/workspaces"
)

type appRouting struct {
	local            *localDelegation
	toolRegistry     tools.Registry
	toolIndex        *tooldiscovery.ToolIndex
	specRegistry     *specialists.Registry
	workspaceManager workspaces.WorkspaceManager
	mcpManager       *mcpclient.Manager
	mcpPool          *mcpclient.MCPServerPool
	agentCallTool    *agenttools.AgentCallTool
}

func initAppRouting(ctx context.Context, cfg *config.Config, httpClient *http.Client, mgr databases.Manager, tooling appTooling) appRouting {
	mcpPool := mcpclient.NewMCPServerPool(cfg)
	wsMgr := newRuntimeWorkspaceManager(ctx, cfg, mcpPool, skills.InvalidateCacheForProject)
	log.Info().Str("mode", wsMgr.Mode()).Msg("workspace_manager_initialized")

	specReg := specialists.NewRegistryWithWorkdir(cfg.LLMClient, cfg.Specialists, httpClient, tooling.registry, cfg.Workdir)
	specReg.SetMaxSteps(cfg.MaxSteps)
	specReg.SetToolOutputTokenLimit(cfg.ToolOutputTokenLimit)
	specReg.SetPromptOverrides(promptInstructionOverrides(cfg))
	specReg.SetRequestInfoEnabled(config.RequestInfoEnabled(cfg.RequestInfoEnabled))
	specReg.SetSandboxMode(cfg.Exec.Sandbox.EffectiveMode())
	local := &localDelegation{}
	agentCallTool := registerSpecialistTools(cfg, local, tooling.registry, specReg, wsMgr)

	mcpMgr := registerSharedMCPServers(ctx, cfg, mgr, tooling.baseRegistry)
	initMCPPool(ctx, mcpPool, tooling.baseRegistry)
	toolRegistry, toolIndex := applyToolDiscoveryPolicy(cfg, tooling.baseRegistry, specReg)

	return appRouting{
		toolRegistry:     toolRegistry,
		toolIndex:        toolIndex,
		specRegistry:     specReg,
		workspaceManager: wsMgr,
		mcpManager:       mcpMgr,
		mcpPool:          mcpPool,
		local:            local,
		agentCallTool:    agentCallTool,
	}
}

func registerSpecialistTools(cfg *config.Config, local *localDelegation, toolRegistry tools.Registry, specReg *specialists.Registry, wsMgr workspaces.WorkspaceManager) *agenttools.AgentCallTool {
	agentCallTool := agenttools.NewAgentCallTool(toolRegistry, specReg, wsMgr)
	agentCallTool.SetDefaultMaxSteps(cfg.MaxSteps)
	agentCallTool.SetDefaultTimeoutSeconds(cfg.AgentRunTimeoutSeconds)
	level, zones, currentMax := cfg.LexMinify.EngineSettings()
	agentCallTool.SetLexMinify(level, zones, currentMax)
	agentCallTool.SetToolOutputTokenLimit(cfg.ToolOutputTokenLimit)
	toolRegistry.Register(agentCallTool)

	local.register(toolRegistry)

	// The server-wide registry is the fallback lister. Per-user and per-team
	// runs overlay a scoped instance of the same tool, which wins on dispatch.
	toolRegistry.Register(specialistcatalog.New(specReg))
	return agentCallTool
}

func registerSharedMCPServers(ctx context.Context, cfg *config.Config, mgr databases.Manager, baseToolRegistry tools.Registry) *mcpclient.Manager {
	mcpMgr := mcpclient.NewManager()
	ctxInit, cancelInit := context.WithTimeout(ctx, 30*time.Second)
	defer cancelInit()
	if mgr.MCP == nil {
		return mcpMgr
	}
	servers, err := mgr.MCP.List(ctxInit, systemUserID)
	if err != nil {
		log.Warn().Err(err).Msg("failed to load mcp servers from db")
		return mcpMgr
	}
	registerPersistedMCPServers(ctxInit, mcpMgr, baseToolRegistry, servers)
	return mcpMgr
}

func registerPersistedMCPServers(ctx context.Context, mcpMgr *mcpclient.Manager, baseToolRegistry tools.Registry, servers []persistence.MCPServer) {
	for _, s := range servers {
		if s.Disabled || s.URL != "" {
			if s.URL != "" {
				log.Debug().Str("server", s.Name).Msg("skipping_remote_db_mcp_server_during_init")
			}
			continue
		}
		if err := mcpMgr.RegisterOne(ctx, baseToolRegistry, convertToConfig(s)); err != nil {
			log.Warn().Str("event", "mcp.register.failed").Msg("MCP server registration failed.")
		}
	}
}

// newRuntimeWorkspaceManager binds checkout and skill invalidation to one
// runtime. Checkouts reach only this runtime's pool, which ignores them once
// closed, and invalidation stops when the runtime context ends.
func newRuntimeWorkspaceManager(ctx context.Context, cfg *config.Config, pool *mcpclient.MCPServerPool, invalidate workspaces.SkillsInvalidationFunc) workspaces.WorkspaceManager {
	return workspaces.NewManager(cfg, workspaces.Callbacks{
		Checkout: pool.OnWorkspaceCheckout,
		InvalidateSkills: func(key string) {
			if ctx.Err() == nil {
				invalidate(key)
			}
		},
	})
}

func initMCPPool(ctx context.Context, mcpPool *mcpclient.MCPServerPool, baseToolRegistry tools.Registry) {
	mcpPool.SetToolRegistry(baseToolRegistry)
	ctxPool, cancelPool := context.WithTimeout(ctx, 30*time.Second)
	defer cancelPool()
	if err := mcpPool.RegisterFromConfig(ctxPool, baseToolRegistry); err != nil {
		log.Warn().Err(err).Msg("mcp_pool_registration_failed")
	}
	if mcpPool.RequiresPerUserMCP() {
		mcpPool.RegisterPathDependentToolsForDiscovery(ctxPool, baseToolRegistry)
		mcpPool.StartReaper(ctx, baseToolRegistry, 15*time.Minute, 1*time.Hour)
	}
}

func applyToolDiscoveryPolicy(cfg *config.Config, baseToolRegistry tools.Registry, specReg *specialists.Registry) (tools.Registry, *tooldiscovery.ToolIndex) {
	toolIndex := tooldiscovery.NewToolIndex(baseToolRegistry.Schemas())
	toolRegistry := agentToolRegistry(baseToolRegistry, toolIndex, cfg.EnableTools, cfg.ToolAllowList, cfg.MaxDiscoveredTools, config.RequestInfoEnabled(cfg.RequestInfoEnabled))
	specReg.SetToolDiscovery(toolIndex, cfg.EnableTools, cfg.MaxDiscoveredTools)
	specReg.SetRequestInfoEnabled(config.RequestInfoEnabled(cfg.RequestInfoEnabled))
	log.Info().Bool("enableTools", cfg.EnableTools).Bool("autoDiscover", cfg.AutoDiscover).Strs("allowList", cfg.ToolAllowList).Strs("tools", tools.SchemaNames(toolRegistry)).Msg("tool_registry_contents")
	return toolRegistry, toolIndex
}
