package agentd

import (
	"net/http"

	"github.com/rs/zerolog/log"

	"manifold/internal/httpapi"
	"manifold/internal/signals"
)

func (a *app) close() {
	if a == nil {
		return
	}
	// Drain external HTTP/MCP listeners before closing shared workers and stores.
	a.closeExternalAccess()
	a.frame.abort(signals.ErrInterrupted)
	if a.stopRuntime != nil {
		a.stopRuntime()
	}
	// Stop producers before the stores and tool clients they use.
	a.localWorkflows.close()
	if a.playgroundService != nil {
		a.playgroundService.Close()
	}
	a.janitors.Wait()
	if a.pulseRuntime != nil {
		if err := a.pulseRuntime.Close(); err != nil {
			log.Warn().Err(err).Msg("close pulse runtime")
		}
	}
	if a.durableWorker != nil {
		if err := a.durableWorker.Close(); err != nil {
			log.Warn().Err(err).Msg("close durable worker")
		}
	}
	a.awake.close()
	if a.engine != nil && a.engine.EvolvingMemory != nil {
		a.engine.EvolvingMemory.Close()
	}
	a.closeBeliefChanges()
	a.zeroMemSvc.close()
	a.settingsMu.Lock()
	shadow := a.shadowWrites
	a.shadowWrites = nil
	a.settingsMu.Unlock()
	if shadow != nil {
		shadow.stop()
	}
	a.chromeBrowser.Close()
	a.safariSessions.Close()
	a.browserChat.Close()
	a.chatTerminals.shutdown()
	a.closeRealtime()
	a.moonshineSTT.close()
	if a.mcpPool != nil {
		a.mcpPool.Close()
	}
	if a.mcpManager != nil {
		a.mcpManager.Close()
	}
	if a.ragService != nil {
		a.ragService.Close()
	}
	if a.terminalManager != nil {
		if err := a.terminalManager.Close(); err != nil {
			log.Warn().Err(err).Msg("close terminal manager")
		}
	}
	if a.mgr != nil {
		a.mgr.Close()
	}
}

func (a *app) wrapWithMiddleware(handler http.Handler) http.Handler {
	return httpapi.Tracing(handler)
}
