package agentd

import (
	chatpkg "manifold/internal/agentd/chat"
)

func (a *app) attachChatEngineRuntime(cfg chatpkg.EngineAttachConfig) {
	chatpkg.AttachEngineRuntime(chatpkg.RuntimeDeps{
		FleetBus:                 a.fleetBus,
		LLMRequestStore:          a.llmRequestStore,
		ConfigureStreamCallbacks: configureCommonStreamCallbacks,
		AttachCapture:            attachLLMRequestCapture,
	}, cfg)
}
