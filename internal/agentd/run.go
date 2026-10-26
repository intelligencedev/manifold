package agentd

import (
	"context"
	"errors"
	"flag"
	"fmt"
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

	opts, err := parseLaunchOptions(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Fatal().Err(err).Msg("invalid launch options")
	}
	server, err := Start(sigCtx, opts)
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

func parseLaunchOptions(args []string) (ServerOptions, error) {
	flags := flag.NewFlagSet("agentd", flag.ContinueOnError)
	mode := flags.String("sandbox", "", "Sandbox mode for this launch: enforced | permissive | off (overrides MANIFOLD_SANDBOX_MODE and exec.sandbox.mode; requires restart to change)")
	if err := flags.Parse(args); err != nil {
		return ServerOptions{}, err
	}
	if flags.NArg() != 0 {
		return ServerOptions{}, fmt.Errorf("unexpected launch arguments: %v", flags.Args())
	}
	if *mode != "" {
		parsed, err := config.ParseSandboxMode(*mode)
		if err != nil {
			return ServerOptions{}, err
		}
		*mode = string(parsed)
	}
	return ServerOptions{OpenBrowser: true, SandboxMode: *mode}, nil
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
