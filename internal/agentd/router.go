package agentd

import (
	"net/http"

	"manifold/internal/agentd/runindex"
)

func newRouter(a *app) *http.ServeMux {
	mux := http.NewServeMux()

	a.registerLaunchRoutes(mux)
	a.registerDiagnostics(mux)
	registerPlaygroundRoutes(mux, a)
	registerCoreAPIRoutes(mux, a)
	registerAgentRoutes(mux, a)
	registerMCPRoutes(mux, a)
	registerDebugRoutes(mux, a)
	return mux
}

func registerPlaygroundRoutes(mux *http.ServeMux, a *app) {
	if a.playgroundHandler != nil {
		mux.Handle("/api/v1/playground", a.playgroundHandler)
		mux.Handle("/api/v1/playground/", a.playgroundHandler)
	}
}

func registerCoreAPIRoutes(mux *http.ServeMux, a *app) {
	mux.HandleFunc("/api/projects", a.projectsHandler())
	mux.HandleFunc("/api/browser/chrome/connection", a.chromeConnection)
	mux.HandleFunc("/api/browser/chrome/session", a.chromeSession)
	mux.HandleFunc("/api/browser/safari/session", a.safariSession)
	mux.HandleFunc("/api/browser/safari/health", a.safariHealthCheck)
	mux.HandleFunc("/api/browser/settings", a.browserSettings)
	mux.HandleFunc("/api/settings/execution", a.executionSettings)
	mux.HandleFunc("/api/settings/logging", a.loggingSettings)
	mux.HandleFunc("/api/settings/pricing", a.pricingSettings)
	mux.HandleFunc("/api/settings/connections", a.connectionSettings)
	mux.HandleFunc("/api/settings/active-project", a.localProject)
	mux.HandleFunc("/api/settings/chrome", a.chromePreferences)
	mux.HandleFunc("/api/settings/import", a.importPreferences)
	mux.HandleFunc("/api/settings/provider/disconnect", a.disconnectPrimary)
	mux.HandleFunc("/api/settings/embeddings", a.embeddingSettings)
	mux.HandleFunc("/api/settings/realtime", a.realtimeSettingsHandler)
	mux.HandleFunc("/api/settings/external-access", a.externalAccessSettingsHandler)
	mux.HandleFunc("/api/settings/external-access/tokens", a.externalAccessTokensHandler)
	mux.HandleFunc("/api/settings/external-access/tokens/", a.externalAccessTokenDetailHandler)
	mux.HandleFunc("/api/settings/external-access/audit", a.externalAccessAuditHandler)
	mux.HandleFunc("/api/settings/external-access/approvals", a.externalAccessApprovalsHandler)
	mux.HandleFunc("/api/settings/external-access/approvals/", a.externalAccessApprovalDetailHandler)
	mux.HandleFunc("/api/settings/external-access/secret-bindings", a.externalAccessSecretBindingsHandler)
	mux.HandleFunc("/api/browser/session", a.browserSession)
	mux.HandleFunc("/api/decisions/defaults", a.decisionDefaultsHandler())
	mux.HandleFunc("/api/decisions/run", a.decisionRunHandler())
	mux.HandleFunc("/api/projects/", a.projectDetailHandler())
	mux.HandleFunc("/api/pulse/tasks", a.pulseTasksHandler())
	mux.HandleFunc("/api/pulse/tasks/", a.pulseTaskDetailHandler())

	mux.HandleFunc("/api/durable/tasks", a.durableTasksHandler())
	mux.HandleFunc("/api/durable/tasks/", a.durableTaskDetailHandler())
	mux.HandleFunc("/api/durable/events", a.durableEventsHandler())
	mux.HandleFunc("/api/durable/queues", a.durableQueuesHandler())

	mux.HandleFunc("/api/runs", a.runsHandler())
	mux.HandleFunc("/api/runs/", a.runTimelineHandler())
	mux.HandleFunc(runindex.Prefix, a.runIndexHandler())
	mux.HandleFunc(runindex.ChangesPath, a.fileChangesHandler())
	mux.HandleFunc(runindex.Prefix+"/", a.runIndexHandler())
	mux.HandleFunc("/api/chat/sessions", a.chatSessionsHandler())
	mux.HandleFunc("/api/llm-requests/", a.llmRequestContextHandler())
	mux.HandleFunc("/api/chat/sessions/", a.chatSessionDetailHandler())
	mux.HandleFunc("/api/skills", a.skillsHandler())
	mux.HandleFunc("/api/chat/runs", a.chatRunsHandler())
	mux.HandleFunc("/api/chat/runs/", a.chatRunDetailHandler())
	mux.HandleFunc("/api/chat/input-requests/", a.chatInputRequestHandler())

	mux.HandleFunc("/api/status", a.statusHandler())
	mux.HandleFunc("/api/agents/defaults", a.agentDefaultsHandler())
	mux.HandleFunc("/api/agents", a.agentsHandler())
	mux.HandleFunc("/api/agents/", a.agentDetailHandler())
	mux.HandleFunc("/api/agent-trials", a.agentTrialHandler())
	// Legacy route aliases for backward compatibility with older callers.
	mux.HandleFunc("/api/specialists/defaults", a.agentDefaultsHandler())
	mux.HandleFunc("/api/specialists", a.agentsHandler())
	mux.HandleFunc("/api/specialists/", a.agentDetailHandler())
	mux.HandleFunc("/api/secrets", a.secretsHandler())
	mux.HandleFunc("/api/secrets/", a.secretDetailHandler())
	mux.HandleFunc("/api/teams", a.teamsHandler())
	mux.HandleFunc("/api/teams/", a.teamDetailHandler())

	mux.HandleFunc("/api/metrics/tokens", a.metricsTokensHandler())
	mux.HandleFunc("/api/metrics/memory", a.metricsMemoryHandler())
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

	// Speech is private to the desktop window; no other client may record,
	// speak or fetch audio through the app.
	mux.HandleFunc("/audio/", desktopSpeech(a.audioServeHandler()))
	mux.HandleFunc("/stt", desktopSpeech(a.sttHandler()))
	mux.HandleFunc("/tts", desktopSpeech(a.ttsHandler()))
	// Under /api because the UI reads it through apiClient; the UI posts to
	// /stt and /tts directly.
	mux.HandleFunc("/api/tts/settings", desktopSpeech(a.ttsSettingsHandler()))
	mux.HandleFunc("/api/stt/models", a.speechModelsHandler)
	mux.HandleFunc("/api/realtime/adapters", desktopSpeech(a.realtimeAdaptersHandler))
	mux.HandleFunc("/api/realtime/test", desktopSpeech(a.realtimeTestHandler))
	mux.HandleFunc("/api/realtime/sessions", desktopSpeech(a.realtimeSessionsHandler))
	mux.HandleFunc("/api/realtime/sessions/", desktopSpeech(a.realtimeSessionDetailHandler))
}

func registerMCPRoutes(mux *http.ServeMux, a *app) {
	mux.HandleFunc("/api/mcp/servers", a.mcpServersHandler())
	// Registered before the detail pattern so an exact match wins over the
	// trailing-slash prefix and "validate" is never read as a server name.
	mux.HandleFunc("/api/mcp/servers/validate", a.mcpValidateHandler())
	mux.HandleFunc("/api/mcp/servers/", a.mcpServerDetailHandler())
	mux.HandleFunc("/api/mcp/oauth/start", a.mcpOAuthStartHandler())
	mux.HandleFunc("/api/mcp/oauth/callback", a.mcpOAuthCallbackHandler())
}

func registerDebugRoutes(mux *http.ServeMux, a *app) {
	mux.HandleFunc("/api/debug/memory", a.debugMemoryHandler())
	mux.HandleFunc("/api/debug/memory/", a.debugMemoryHandler())
	mux.HandleFunc("/api/beliefs", a.debugBeliefsHandler())
	mux.HandleFunc("/api/beliefs/", a.debugBeliefsHandler())
}
