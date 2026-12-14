package agentd

import (
	chatpkg "manifold/internal/agentd/chat"
)

type chatEngineAttachConfig = chatpkg.EngineAttachConfig

func (a *app) attachChatEngineRuntime(cfg chatEngineAttachConfig) {
	chatpkg.AttachEngineRuntime(chatpkg.RuntimeDeps{
		FleetBus:                 a.fleetBus,
		LLMRequestStore:          a.llmRequestStore,
		ConfigureStreamCallbacks: configureCommonStreamCallbacks,
		AttachCapture:            attachLLMRequestCapture,
	}, cfg)
}
