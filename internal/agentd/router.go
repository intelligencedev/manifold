package agentd

import (
	"fmt"
	"net/http"
)

func newRouter(a *app) *http.ServeMux {
	mux := http.NewServeMux()

	a.registerLaunchRoutes(mux)
	a.registerDiagnostics(mux)
	registerDocsRoutes(mux, a)
	if !a.singleUser {
		registerAuthRoutes(mux, a)
	}
	registerCoreAPIRoutes(mux, a)
	registerAgentRoutes(mux, a)
	registerMCPRoutes(mux, a)
	registerDebugRoutes(mux, a)
	return mux
}

func registerDocsRoutes(mux *http.ServeMux, a *app) {
	mux.HandleFunc("/openapi.json", a.openapiSpecHandler())
	mux.HandleFunc("/api/openapi.json", a.openapiSpecHandler())
	mux.HandleFunc("/api-docs", a.openapiDocsHandler())
	mux.HandleFunc("/api-docs/", a.openapiDocsHandler())
	mux.HandleFunc("/api/docs", a.openapiDocsHandler())
	mux.HandleFunc("/api/docs/", a.openapiDocsHandler())

	if a.playgroundHandler != nil {
		mux.Handle("/api/v1/playground", a.playgroundHandler)
		mux.Handle("/api/v1/playground/", a.playgroundHandler)
	}
}

func registerAuthRoutes(mux *http.ServeMux, a *app) {
	mux.HandleFunc("/api/me", a.meHandler())
	if a.cfg.Auth.Enabled && a.authProvider != nil {
		mux.HandleFunc("/auth/login", a.authLoginHandler())
		mux.HandleFunc("/auth/callback", a.authCallbackHandler())
		mux.HandleFunc("/auth/logout", a.authLogoutHandler())
	}

	// User preferences endpoints (available with or without auth)
	mux.HandleFunc("/api/me/preferences", a.userPreferencesHandler())
	mux.HandleFunc("/api/me/preferences/project", a.setActiveProjectHandler())
	if a.cfg.Auth.Enabled && a.authStore != nil {
		mux.HandleFunc("/api/users", a.usersHandler())
		mux.HandleFunc("/api/users/", a.userDetailHandler())
	}
}

func registerCoreAPIRoutes(mux *http.ServeMux, a *app) {
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ready")
	})

	mux.HandleFunc("/api/projects", a.projectsHandler())
	mux.HandleFunc("/api/browser/chrome/connection", a.chromeConnection)
	mux.HandleFunc("/api/browser/chrome/session", a.chromeSession)
	mux.HandleFunc("/api/browser/safari/session", a.safariSession)
	mux.HandleFunc("/api/browser/safari/health", a.safariHealthCheck)
	mux.HandleFunc("/api/browser/settings", a.browserSettings)
	mux.HandleFunc("/api/settings/execution", a.executionSettings)
	mux.HandleFunc("/api/settings/logging", a.loggingSettings)
	mux.HandleFunc("/api/settings/pricing", a.pricingSettings)
	mux.HandleFunc("/api/settings/active-project", a.localProject)
	mux.HandleFunc("/api/settings/chrome", a.chromePreferences)
	mux.HandleFunc("/api/settings/import", a.importPreferences)
	mux.HandleFunc("/api/settings/provider/disconnect", a.disconnectPrimary)
	mux.HandleFunc("/api/settings/embeddings", a.embeddingSettings)
	mux.HandleFunc("/api/browser/session", a.browserSession)
	mux.HandleFunc("/api/decisions/defaults", a.decisionDefaultsHandler())
	mux.HandleFunc("/api/decisions/run", a.decisionRunHandler())
	mux.HandleFunc("/api/projects/", a.projectDetailHandler())
	mux.HandleFunc("/api/pulse/tasks", a.pulseTasksHandler())
	mux.HandleFunc("/api/pulse/tasks/", a.pulseTaskDetailHandler())
	mux.HandleFunc("/api/codeqa/runs", a.codeQARunsHandler())
	mux.HandleFunc("/api/codeqa/runs/", a.codeQARunDetailHandler())
	mux.HandleFunc("/api/mass/defaults", a.massDefaultsHandler())
	mux.HandleFunc("/api/mass/studies", a.massStudiesHandler())
	mux.HandleFunc("/api/mass/studies/", a.massStudyDetailHandler())

	mux.HandleFunc("/api/durable/tasks", a.durableTasksHandler())
	mux.HandleFunc("/api/durable/tasks/", a.durableTaskDetailHandler())
	mux.HandleFunc("/api/durable/events", a.durableEventsHandler())
	mux.HandleFunc("/api/durable/queues", a.durableQueuesHandler())

	mux.HandleFunc("/api/runs", a.runsHandler())
	mux.HandleFunc("/api/runs/", a.runTimelineHandler())
	mux.HandleFunc("/api/chat/sessions", a.chatSessionsHandler())
	mux.HandleFunc("/api/llm-requests/", a.llmRequestContextHandler())
	mux.HandleFunc("/api/chat/sessions/", a.chatSessionDetailHandler())
	mux.HandleFunc("/api/skills", a.skillsHandler())
	mux.HandleFunc("/api/chat/runs", a.chatRunsHandler())
	mux.HandleFunc("/api/chat/runs/", a.chatRunDetailHandler())
	mux.HandleFunc("/api/chat/input-requests/", a.chatInputRequestHandler())
	mux.HandleFunc("/api/fleet/state", a.fleetStateHandler())
	mux.HandleFunc("/api/fleet/events", a.fleetEventsHandler())
	mux.HandleFunc("/api/trust/budgets", a.trustBudgetsHandler())
	mux.HandleFunc("/api/trust/budgets/", a.trustBudgetActionHandler())
	mux.HandleFunc("/api/constitution/versions", a.constitutionVersionsHandler())
	mux.HandleFunc("/api/constitution/versions/", a.constitutionVersionActionHandler())
	if a.cfg.Transit.Enabled {
		mux.HandleFunc("/api/transit/memories", a.transitMemoriesHandler())
		mux.HandleFunc("/api/transit/memories/", a.transitMemoryDetailHandler())
		mux.HandleFunc("/api/transit/keys", a.transitKeysHandler())
		mux.HandleFunc("/api/transit/recent", a.transitRecentHandler())
		mux.HandleFunc("/api/transit/search", a.transitSearchHandler())
		mux.HandleFunc("/api/transit/discover", a.transitDiscoverHandler())
	}

	mux.HandleFunc("/api/status", a.statusHandler())
	mux.HandleFunc("/api/specialists/defaults", a.specialistDefaultsHandler())
	mux.HandleFunc("/api/specialists", a.specialistsHandler())
	mux.HandleFunc("/api/specialists/", a.specialistDetailHandler())
	mux.HandleFunc("/api/secrets", a.secretsHandler())
	mux.HandleFunc("/api/secrets/", a.secretDetailHandler())
	mux.HandleFunc("/api/teams", a.teamsHandler())
	mux.HandleFunc("/api/teams/", a.teamDetailHandler())

	mux.HandleFunc("/api/metrics/tokens", a.metricsTokensHandler())
	mux.HandleFunc("/api/metrics/memory", a.metricsMemoryHandler())
	mux.HandleFunc("/api/metrics/traces", a.metricsTracesHandler())
	mux.HandleFunc("/api/metrics/logs", a.metricsLogsHandler())
	mux.HandleFunc("/api/metrics/logs/detail", a.metricsLogDetailHandler())
	mux.HandleFunc("/api/observability/memory", a.memoryObservabilityHandler())
	mux.HandleFunc("/api/observability/memory/", a.memoryObservabilityHandler())
	// Agentd configuration (GET + POST/PUT/PATCH)
	mux.HandleFunc("/api/config/agentd", a.agentdConfigHandler())
	mux.HandleFunc("/api/config/prompt-preview", a.promptPreviewHandler())
	mux.HandleFunc("/api/setup/models", a.setupModelsHandler())
	mux.HandleFunc("/api/setup/status", a.setupStatusHandler())
	mux.HandleFunc("/api/setup/complete", a.setupCompleteHandler())
	mux.HandleFunc("/api/provider-oauth/start", a.providerOAuthStartHandler())
	mux.HandleFunc("/api/provider-oauth/status", a.providerOAuthStatusHandler())
	mux.HandleFunc("/api/provider-oauth/cancel", a.providerOAuthCancelHandler())
	mux.HandleFunc("/api/provider-oauth/accounts", a.providerOAuthAccountsHandler())
	mux.HandleFunc("/api/provider-oauth/signout", a.providerOAuthSignoutHandler())
	mux.HandleFunc("/api/warpp/workflows", a.warppWorkflowsHandler())
	mux.HandleFunc("/api/warpp/workflows/", a.warppWorkflowDetailHandler())
	mux.HandleFunc("/api/warpp/validate", a.warppValidateHandler())
	mux.HandleFunc("/api/warpp/runs", a.warppRunsHandler())
	mux.HandleFunc("/api/warpp/runs/", a.warppRunEventsHandler())
	mux.HandleFunc("/api/warpp/catalog", a.warppCatalogHandler())
	mux.HandleFunc("/api/tools/catalog", a.toolsCatalogHandler())
}

func registerAgentRoutes(mux *http.ServeMux, a *app) {
	mux.HandleFunc("/agent/run", a.agentRunHandler())
	mux.HandleFunc("/agent/vision", a.agentVisionHandler())
	mux.HandleFunc("/api/prompt", a.promptHandler())
	mux.HandleFunc("/v1/chat/completions", a.openAIChatCompletionsProxyHandler())

	mux.HandleFunc("/audio/", a.audioServeHandler())
	mux.HandleFunc("/stt", a.sttHandler())
	mux.HandleFunc("/tts", a.ttsHandler())
	// Under /api because the UI reads it through apiClient; /tts itself stays
	// unprefixed for the external speech clients (the Reachy Mini bot).
	mux.HandleFunc("/api/tts/settings", a.ttsSettingsHandler())
	mux.HandleFunc("/api/tts/born/prepare", a.bornPrepareHandler)
	mux.HandleFunc("/api/tts/born", a.ttsBornHandler())
}

func registerMCPRoutes(mux *http.ServeMux, a *app) {
	mux.HandleFunc("/api/mcp/servers", a.mcpServersHandler())
	// Registered before the detail pattern so an exact match wins over the
	// trailing-slash prefix and "validate" is never read as a server name.
	mux.HandleFunc("/api/mcp/servers/validate", a.mcpValidateHandler())
	mux.HandleFunc("/api/mcp/servers/", a.mcpServerDetailHandler())
	mux.HandleFunc("/api/mcp/oauth/start", a.mcpOAuthStartHandler())
	mux.HandleFunc("/api/mcp/oauth/bootstrap", a.mcpOAuthBootstrapHandler())
	mux.HandleFunc("/api/mcp/oauth/callback", a.mcpOAuthCallbackHandler())
}

func registerDebugRoutes(mux *http.ServeMux, a *app) {
	mux.HandleFunc("/debug/memory", a.debugMemoryHandler())
	mux.HandleFunc("/debug/memory/", a.debugMemoryHandler())
	mux.HandleFunc("/api/debug/memory", a.debugMemoryHandler())
	mux.HandleFunc("/api/debug/memory/", a.debugMemoryHandler())
	mux.HandleFunc("/debug/beliefs", a.debugBeliefsHandler())
	mux.HandleFunc("/debug/beliefs/", a.debugBeliefsHandler())
	mux.HandleFunc("/api/debug/beliefs", a.debugBeliefsHandler())
	mux.HandleFunc("/api/debug/beliefs/", a.debugBeliefsHandler())
	mux.HandleFunc("/api/beliefs", a.debugBeliefsHandler())
	mux.HandleFunc("/api/beliefs/", a.debugBeliefsHandler())
}
