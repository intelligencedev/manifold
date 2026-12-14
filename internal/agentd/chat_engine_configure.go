package agentd

import (
	"manifold/internal/agent"
	chatpkg "manifold/internal/agentd/chat"
)

type chatEngineAttachConfig = chatpkg.EngineAttachConfig

func (a *app) attachChatEngineRuntime(cfg chatEngineAttachConfig) {
	chatpkg.AttachEngineRuntime(chatpkg.RuntimeDeps{
		FleetBus:        a.fleetBus,
		LLMRequestStore: a.llmRequestStore,
		ConfigureStreamCallbacks: func(eng *agent.Engine, writer chatpkg.StreamWriter, thoughtSummary, summaryEvents bool) {
			stream, ok := writer.(chatEventWriter)
			if !ok {
				return
			}
			configureCommonStreamCallbacks(eng, stream, thoughtSummary, summaryEvents)
		},
		AttachCapture: attachLLMRequestCapture,
	}, cfg)
}
