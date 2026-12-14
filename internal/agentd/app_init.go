package agentd

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	"manifold/internal/providerauth"
	"manifold/internal/signals"
)

func newApp(ctx context.Context, cfg *config.Config, providerAuth *providerauth.Manager, accessToken string, profile *desktopSettings) (*app, error) {
	ctx, cancel := context.WithCancel(ctx)
	startup, err := buildAppStartup(ctx, cfg, providerAuth, accessToken)
	if err != nil {
		cancel()
		return nil, err
	}
	app := newAppShell(startup.shellDeps(cfg))
	app.runtimeStarted = time.Now().UTC()
	app.desktopSettings = profile
	app.primaryConnection = startup.connection
	startup.tooling.speech.app.Store(app)
	app.stopRuntime = cancel
	app.recorder = signals.RecorderFrom(ctx)
	app.publishSummaryInstructions(cfg.Summary.Instructions)
	app.accessToken = accessToken
	app.providerAuth = providerAuth
	if err := app.init(ctx, cfg, startup); err != nil {
		app.close()
		return nil, err
	}
	return app, nil
}

// init builds everything on top of the shell. The caller closes the app when it
// fails.
func (a *app) init(ctx context.Context, cfg *config.Config, startup appStartupDeps) error {
	// Only when non-nil: assigning a nil *Manager would leave the registry
	// holding a non-nil interface over a nil pointer, defeating every downstream
	// nil check.
	if a.providerAuth != nil {
		a.specRegistry.SetAuthResolver(a.providerAuth)
	}
	if err := a.initPersistentServices(ctx); err != nil {
		return err
	}
	// Specialists must load before memory LLM binding so memory jobs can resolve
	// assigned specialists for provider/model/system instructions.
	if err := a.initSpecialists(ctx); err != nil {
		return err
	}
	a.rebindMagmaMemorySpecialist(cfg, startup.llm, startup.httpClient)
	a.initEvolvingSessionJanitor(ctx, cfg)
	if err := a.initAgentRuntime(startup.agentRuntimeDeps(ctx, cfg)); err != nil {
		return err
	}
	// The orchestrator overlay mutates the live engine, so it binds only after
	// the agent runtime exists.
	a.bindSpecialistsToEngine(ctx)

	if err := a.initChatMemory(cfg, startup.mgr, startup.summaryLLM, startup.summaryModel); err != nil {
		return err
	}
	if err := a.initPlaygroundServices(cfg, startup.mgr, startup.llm); err != nil {
		return err
	}
	a.initProjectServices(cfg)

	if err := a.initAuth(ctx); err != nil {
		return err
	}

	a.initMetrics(ctx, cfg)

	if startup.mgr.MCP != nil {
		ctxRefresh, cancelRefresh := context.WithTimeout(ctx, 30*time.Second)
		pendingAuthIDs, err := a.RefreshMCPServersOnStartup(ctxRefresh, systemUserID)
		if err != nil {
			log.Warn().Err(err).Msg("mcp_oauth_refresh_on_startup_failed")
		} else if !cfg.Auth.Enabled {
			a.startupMCPOAuthIDs = pendingAuthIDs
		}
		cancelRefresh()
	}
	a.registerWarppAgentTools()
	a.seedExampleWarppWorkflow(ctx)
	a.syncPublishedWorkflowTools(ctx)

	a.pulseRuntime = newPulseRuntime(a, startup.mgr.Pulse)
	if err := a.pulseRuntime.Start(ctx); err != nil {
		return fmt.Errorf("start pulse runtime: %w", err)
	}
	a.runtimeCtx = ctx
	if err := a.configureShadowWrites(cfg.EvolvingMemory); err != nil {
		return fmt.Errorf("start shadow memory classification: %w", err)
	}
	a.durableWorker.Start(ctx)
	a.startDurableTaskJanitor(ctx, defaultDurableTaskJanitorInterval, defaultDurableTaskRetention)

	return nil
}
