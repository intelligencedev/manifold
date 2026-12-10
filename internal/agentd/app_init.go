package agentd

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	"manifold/internal/providerauth"
)

func newApp(ctx context.Context, cfg *config.Config, providerAuth *providerauth.Manager, accessToken string) (*app, error) {
	startup, err := buildAppStartup(ctx, cfg, providerAuth, accessToken)
	if err != nil {
		return nil, err
	}
	app := newAppShell(startup.shellDeps(cfg))
	app.publishSummaryInstructions(cfg.Summary.Instructions)
	app.accessToken = accessToken
	app.providerAuth = providerAuth
	// Only when non-nil: assigning a nil *Manager would leave the registry
	// holding a non-nil interface over a nil pointer, defeating every downstream
	// nil check.
	if providerAuth != nil {
		app.specRegistry.SetAuthResolver(providerAuth)
	}
	if err := app.initPersistentServices(ctx, cfg); err != nil {
		return nil, err
	}
	// Specialists must load before memory LLM binding so memory jobs can resolve
	// assigned specialists for provider/model/system instructions.
	if err := app.initSpecialists(ctx); err != nil {
		return nil, err
	}
	app.rebindMagmaMemorySpecialist(cfg, startup.llm, startup.httpClient)
	app.initEvolvingSessionJanitor(ctx, cfg)
	if err := app.initAgentRuntime(startup.agentRuntimeDeps(ctx, cfg)); err != nil {
		return nil, err
	}
	// The orchestrator overlay mutates the live engine, so it binds only after
	// the agent runtime exists.
	app.bindSpecialistsToEngine(ctx)

	if err := app.initChatMemory(cfg, startup.mgr, startup.summaryLLM, startup.summaryModel); err != nil {
		return nil, err
	}
	if err := app.initPlaygroundServices(cfg, startup.mgr, startup.llm); err != nil {
		return nil, err
	}
	app.initProjectServices(cfg)

	if err := app.initAuth(ctx); err != nil {
		return nil, err
	}

	app.initMetrics(ctx, cfg)

	_ = startup.routing.mcpManager // ensure lifetime; manager currently long-lived

	if startup.mgr.MCP != nil {
		ctxRefresh, cancelRefresh := context.WithTimeout(ctx, 30*time.Second)
		pendingAuthIDs, err := app.RefreshMCPServersOnStartup(ctxRefresh, systemUserID)
		if err != nil {
			log.Warn().Err(err).Msg("mcp_oauth_refresh_on_startup_failed")
		} else if !cfg.Auth.Enabled {
			app.startupMCPOAuthIDs = pendingAuthIDs
		}
		cancelRefresh()
	}
	app.registerWarppAgentTools()
	app.seedExampleWarppWorkflow(context.Background())
	app.syncPublishedWorkflowTools(context.Background())

	app.pulseRuntime = newPulseRuntime(app, startup.mgr.Pulse)
	if err := app.pulseRuntime.Start(ctx); err != nil {
		return nil, fmt.Errorf("start pulse runtime: %w", err)
	}
	app.shadowCtx = ctx
	if err := app.configureShadowWrites(cfg.EvolvingMemory); err != nil {
		app.close()
		return nil, fmt.Errorf("start shadow memory classification: %w", err)
	}
	app.durableWorker.Start(ctx)
	app.startDurableTaskJanitor(ctx, defaultDurableTaskJanitorInterval, defaultDurableTaskRetention)

	return app, nil
}
