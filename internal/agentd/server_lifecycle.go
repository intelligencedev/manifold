package agentd

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/auth"
	"manifold/internal/httpapi"
	"manifold/internal/profile"
)

func (a *app) close() {
	if a == nil {
		return
	}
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
	a.zeroMemSvc.close()
	a.settingsMu.Lock()
	shadow := a.shadowWrites
	a.shadowWrites = nil
	a.shadowCtx = nil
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

func (a *app) launchStartupMCPOAuthPrompts(baseURL string) {
	if len(a.startupMCPOAuthIDs) == 0 {
		return
	}

	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	for _, serverID := range a.startupMCPOAuthIDs {
		bootstrapURL := fmt.Sprintf("%s/api/mcp/oauth/bootstrap?serverId=%d", baseURL, serverID)
		if err := openBrowser(bootstrapURL); err != nil {
			log.Warn().Err(err).Int64("server_id", serverID).Msg("mcp_startup_oauth_browser_open_failed")
			continue
		}
		log.Info().Int64("server_id", serverID).Msg("mcp_startup_oauth_browser_opened")
		time.Sleep(250 * time.Millisecond)
	}
}

func openBrowser(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	return cmd.Start()
}
func (a *app) wrapWithMiddleware(handler http.Handler) http.Handler {
	next := httpapi.Tracing(handler)
	handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setChatCORSHeaders(w, r, "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if requested := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers")); requested != "" {
			w.Header().Set("Access-Control-Allow-Headers", requested)
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
	if a.cfg.Auth.Enabled && a.authStore != nil {
		return auth.Middleware(a.authStore, a.cfg.Auth.CookieName, false)(handler)
	}
	return handler
}

func (a *app) registerFrontend(mux *http.ServeMux) error {
	var frontendProxy string
	if !profile.DesktopActive() {
		frontendProxy = os.Getenv("FRONTEND_DEV_PROXY")
	}
	opts := frontendOptions{DevProxy: frontendProxy}
	if a.cfg.Auth.Enabled {
		opts.AuthGate = func(r *http.Request) bool {
			_, ok := auth.CurrentUser(r.Context())
			return ok
		}
		opts.UnauthedRedirect = "/auth/login"
	}
	if err := registerFrontendUI(mux, opts); err != nil {
		return err
	}
	if frontendProxy != "" {
		log.Info().Str("url", frontendProxy).Msg("frontend dev proxy enabled")
	}
	return nil
}
