package agentd

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/assets"
	"manifold/internal/config"
	"manifold/internal/skills"
)

// installBundledSkills copies skills embedded in the binary into
// <manifoldHome>/skills, overwriting any that changed since the last release.
func installBundledSkills(home string) {
	sub, err := fs.Sub(assets.Skills, "skills")
	if err != nil {
		log.Warn().Err(err).Msg("bundled_skills_fs_unavailable")
		return
	}
	names, err := skills.InstallBundledSkills(sub, filepath.Join(home, "skills"))
	if err != nil {
		log.Warn().Err(err).Msg("bundled_skills_install_failed")
		return
	}
	log.Info().Strs("skills", names).Msg("bundled_skills_installed")
}

func Run() {
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	server, err := Start(sigCtx, ServerOptions{OpenBrowser: true})
	if err != nil {
		log.Fatal().Err(err).Msg("initialization failed")
	}

	var runErr error
	select {
	case runErr = <-server.Done():
	case <-sigCtx.Done():
		log.Info().Msg("agentd shutdown requested")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Warn().Err(err).Msg("http server shutdown failed")
	}
	if runErr != nil {
		log.Fatal().Err(runErr).Msg("server failed")
	}
}

func (a *app) openOnboardingBrowser(baseURL string) {
	if a == nil || baseURL == "" {
		return
	}
	// Skip browser open when HEADLESS/CI is set.
	if strings.TrimSpace(os.Getenv("MANIFOLD_NO_BROWSER")) != "" || strings.TrimSpace(os.Getenv("CI")) != "" {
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
	target := baseURL + "/"
	if a.cfg != nil && !config.HasPrimaryLLMCredentials(a.cfg) {
		target = baseURL + "/setup"
	}
	if err := openBrowser(target); err != nil {
		log.Debug().Err(err).Str("url", target).Msg("browser open skipped")
		return
	}
	log.Info().Str("url", target).Msg("opened browser")
}
