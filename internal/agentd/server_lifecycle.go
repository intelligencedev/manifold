package agentd

import (
	"net/http"

	"github.com/rs/zerolog/log"

	"manifold/internal/auth"
	"manifold/internal/httpapi"
	"manifold/internal/signals"
)

func (a *app) close() {
	if a == nil {
		return
	}
	a.frame.abort(signals.ErrInterrupted)
	if a.stopRuntime != nil {
		a.stopRuntime()
	}
	// Stop producers before the stores and tool clients they use.
	a.codeQARuntime.close()
	a.localWorkflows.close()
	a.massRuntime.close()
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
	a.bornInstaller.close()
	a.bornTTS.close()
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
	if a.authPool != nil {
		a.authPool.Close()
	}
}

func (a *app) wrapWithMiddleware(handler http.Handler) http.Handler {
	handler = httpapi.Tracing(handler)
	if a.cfg.Auth.Enabled && a.authStore != nil {
		return auth.Middleware(a.authStore, a.cfg.Auth.CookieName, false)(handler)
	}
	return handler
}
