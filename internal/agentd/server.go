package agentd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	"manifold/internal/credentials"
	"manifold/internal/desktopauth"
	"manifold/internal/llm"
	"manifold/internal/observability"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/profile"
	"manifold/internal/providerauth"
	"manifold/internal/sandbox"
	"manifold/internal/secrets"
	"manifold/internal/signals"
)

// ServerOptions controls how a reusable Manifold HTTP server is started.
type ServerOptions struct {
	LaunchStartedAt        time.Time
	PreferredPort          int
	OpenBrowser            bool
	LoopbackOnly           bool
	RandomPort             bool
	AccessToken            string
	PrimaryCredentialStore PrimaryCredentialStore
	ChooseLegacySettings   func() (string, error)
	SingleUser             bool
	// LegacyDiscovery is set only by a host still publishing a compatibility record.
	LegacyDiscovery      bool
	DesktopChrome        bool
	DefaultDesktopChrome bool
	MCPOAuthCompleted    func(serverID int64)
	// SandboxMode is an explicit launch override for the execution sandbox
	// mode (enforced | permissive | off). Empty means "not supplied": the
	// process then uses MANIFOLD_SANDBOX_MODE or exec.sandbox.mode. Like every
	// other launch input it is resolved once at startup and cannot change for
	// the process lifetime.
	SandboxMode string
}

// PrimaryCredentialStore persists the active primary-provider credential for
// desktop hosts without coupling the shared server to a storage implementation.
type PrimaryCredentialStore interface {
	Load(provider string) (credential string, found bool, err error)
	Save(provider, credential string) error
	LoadCredential(provider string) (credentials.Credential, bool, error)
	SaveCredential(provider string, cred credentials.Credential) error
	DeleteCredential(provider string) error
}

// Server owns a running Manifold HTTP server and its application resources.
type Server struct {
	admission        sync.Mutex
	draining         bool
	requests         sync.WaitGroup
	app              *app
	httpServer       *http.Server
	listener         net.Listener
	baseURL          string
	done             chan error
	serveStopped     chan struct{}
	cancel           context.CancelFunc
	stopDiagnostics  func(context.Context) error
	shutdownOnce     sync.Once
	shutdownComplete chan struct{}
	shutdownErr      error
}

// Start initializes Manifold and begins serving its HTTP API. The returned URL
// reflects the actual bound port, including the free-port fallback.
func Start(ctx context.Context, opts ServerOptions) (*Server, error) {
	return startServer(ctx, opts, listenForServer)
}

func startServer(ctx context.Context, opts ServerOptions, listen func(ServerOptions) (net.Listener, string, error)) (*Server, error) {
	if ctx == nil {
		return nil, fmt.Errorf("agentd: start context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("agentd: start: %w", err)
	}

	serverCtx, cancel := context.WithCancel(ctx)
	a, launch, stopDiagnostics, err := initializeServerApp(serverCtx, opts)
	if err != nil {
		cancel()
		return nil, err
	}

	if launch != nil {
		a.expectFrame(launch)
	}
	mux := newRouter(a)
	if err := a.registerFrontend(mux); err != nil {
		log.Error().Err(err).Msg("frontend registration failed")
	}

	listener, bindAddr, err := listen(opts)
	// The socket is still ours until serve starts. A canceled launch must not
	// hand the caller a server that is already shutting down.
	if err == nil {
		err = serverCtx.Err()
	}
	if err != nil {
		if listener != nil {
			err = errors.Join(err, listener.Close())
		}
		if serverCtx.Err() != nil {
			a.frame.abort(signals.ErrInterrupted)
		} else {
			a.frame.abort(signals.ErrInternal)
		}
		cancel()
		a.close()
		stopDiagnosticsOnError(stopDiagnostics)
		return nil, fmt.Errorf("agentd: bind HTTP listener: %w", err)
	}

	baseURL := publicBaseURL(bindAddr)
	a.listenAddr = bindAddr
	a.publicURL = baseURL
	server := &Server{
		app:             a,
		httpServer:      &http.Server{Handler: desktopAccessHandler(opts.AccessToken, !opts.SingleUser, a.wrapWithMiddleware(mux))},
		listener:        listener,
		baseURL:         baseURL,
		done:            make(chan error, 1),
		serveStopped:    make(chan struct{}),
		cancel:          cancel,
		stopDiagnostics: stopDiagnostics,
	}
	server.serve(serverCtx)

	// A protected desktop server cannot safely place its process token in a
	// browser URL. Pending MCP OAuth flows remain available from the desktop UI,
	// where the private proxy adds the token before starting the redirect.
	if len(a.startupMCPOAuthIDs) > 0 && opts.AccessToken == "" {
		oauthBase := computeBaseOrigin(a.cfg.Auth.RedirectURL)
		if oauthBase == "" || oauthBase == a.cfg.Auth.RedirectURL {
			oauthBase = baseURL
		}
		go a.launchStartupMCPOAuthPrompts(oauthBase)
	}
	if opts.OpenBrowser {
		go a.openOnboardingBrowser(baseURL)
	}

	return server, nil
}

func desktopAccessHandler(token string, allowUserAuthCallback bool, next http.Handler) http.Handler {
	protected := desktopauth.Middleware(token, next)
	if token == "" {
		return protected
	}
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/mcp/oauth/callback":
			next.ServeHTTP(response, request)
		case "/auth/callback":
			if allowUserAuthCallback {
				next.ServeHTTP(response, request)
				return
			}
			protected.ServeHTTP(response, request)
		default:
			protected.ServeHTTP(response, request)
		}
	})
}

// URL returns the localhost URL of the running server.
func (s *Server) URL() string {
	if s == nil {
		return ""
	}
	return s.baseURL
}

// Done reports the serving and cleanup result after all owners have stopped.
func (s *Server) Done() <-chan error {
	if s == nil {
		return nil
	}
	return s.done
}

// Shutdown initiates cleanup once. Each caller bounds its own wait. A timed
// out caller can wait again without interrupting the shared cleanup.
func (s *Server) Shutdown(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		return fmt.Errorf("agentd: shutdown context is nil")
	}
	s.shutdownOnce.Do(func() {
		s.shutdownComplete = make(chan struct{})
		s.admission.Lock()
		s.draining = true
		s.admission.Unlock()
		if s.cancel != nil {
			s.cancel()
		}
		go func() {
			defer close(s.shutdownComplete)
			s.shutdownErr = s.drain()
		}()
	})
	select {
	case <-s.shutdownComplete:
		return s.shutdownErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) drain() error {
	var drainErr error
	if s.httpServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := s.httpServer.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			drainErr = errors.Join(err, s.httpServer.Close())
		}
		cancel()
	}
	// net/http stops tracking hijacked connections and can return early
	// on timeout. Either way, handlers still own their store references.
	s.requests.Wait()
	if s.app != nil {
		s.app.close()
	}
	if s.stopDiagnostics != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		drainErr = errors.Join(drainErr, s.stopDiagnostics(ctx))
	}
	return drainErr
}

func (s *Server) serve(ctx context.Context) {
	// In-flight SSE readers must observe parent cancellation. Shutdown alone
	// closes listeners but waits for each active request to finish.
	next := s.httpServer.Handler
	s.httpServer.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.admission.Lock()
		if s.draining {
			s.admission.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		s.requests.Add(1)
		s.admission.Unlock()
		defer s.requests.Done()
		next.ServeHTTP(w, r)
	})
	s.httpServer.BaseContext = func(net.Listener) context.Context { return ctx }
	go func() {
		log.Info().Str("addr", s.listener.Addr().String()).Str("url", s.baseURL).Msg("agentd listening")
		err := s.httpServer.Serve(s.listener)
		close(s.serveStopped)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		s.done <- errors.Join(err, s.Shutdown(context.Background()))
		close(s.done)
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Shutdown(context.Background())
		case <-s.serveStopped:
		}
	}()
}

// Legacy collectors can carry credentials and are never desktop destinations.
// Apply the policy to the runtime copy and every post-save disk projection.
func localDiagnostics(cfg *config.Config) {
	cfg.Obs.OTLP = ""
	cfg.Obs.ClickHouse = config.ClickHouseConfig{}
}

func applyDesktopDefaults(cfg *config.Config, opts ServerOptions) {
	if opts.SingleUser {
		localDiagnostics(cfg)
		// Desktop is local and single-user. Keep a shared/web configuration
		// intact on disk while disabling account authentication in this process.
		cfg.Auth.Enabled = false
		b := &cfg.Browser
		b.DesktopChrome = (opts.DesktopChrome || opts.DefaultDesktopChrome) && !b.ChromeExplicitlyDisabled && opts.LoopbackOnly && opts.AccessToken != ""
		// Do not fall back to the shared route when desktop pairing is off.
		b.Chrome.Enabled = false
	}
}

func initializeServerApp(ctx context.Context, opts ServerOptions) (*app, *signals.Launch, func(context.Context) error, error) {
	var recorder *observability.LogRecorder
	home, homeErr := config.EnsureManifoldHome()
	var launch *signals.Launch
	if opts.SingleUser && opts.AccessToken != "" {
		observability.InitLogger(config.DefaultLogPath(), "info")
		recorder = observability.NewDesktopRecorder(home)
		launch = signals.NewLaunch(recorder, opts.LaunchStartedAt)
		ctx = launch.Context(ctx)
	} else {
		recorder = observability.NewLogRecorder()
	}
	var stop func(context.Context) error
	shutdown := func(ctx context.Context) error {
		err := recorder.Shutdown(ctx)
		if stop != nil {
			return errors.Join(err, stop(ctx))
		}
		if launch != nil {
			observability.CloseLogger()
		}
		return err
	}
	failed := func(err error) (*app, *signals.Launch, func(context.Context) error, error) {
		if launch != nil {
			launch.End(signals.ErrUnknown)
		}
		stopDiagnosticsOnError(shutdown)
		return nil, nil, nil, err
	}
	settings := signals.StartLaunchPhase(ctx, signals.PhaseSettings)
	if err := loadEnv(); err != nil {
		log.Debug().Err(err).Msg("no .env loaded")
	}

	cfg, err := config.LoadWithSandboxMode(opts.SandboxMode)
	if err != nil {
		settings(signals.ErrSettingsInvalid)
		return failed(fmt.Errorf("agentd: load config: %w", err))
	}
	if opts.SingleUser {
		if err := databases.CheckDesktopStorage(cfg.Databases); err != nil {
			settings(signals.ErrStorageUnavailable)
			return failed(err)
		}
		if err := sqlite.CheckLocalOwners(ctx, cfg.Databases.SQLite.Path); err != nil {
			settings(signals.ErrStorageUnavailable)
			return failed(fmt.Errorf("check database ownership: %w", err))
		}
	}
	if homeErr != nil {
		log.Debug().Err(homeErr).Msg("unable to create ~/.manifold")
	} else {
		installBundledSkills(home, !opts.SingleUser || opts.LegacyDiscovery)
	}

	if keyPath := config.DefaultSecretsKeyPath(); keyPath != "" {
		if created, err := secrets.EnsurePersistentKey(keyPath); err != nil {
			if profile.DesktopActive() {
				settings(signals.ErrCredentialStore)
				return failed(errors.New("cannot unlock local storage. The original key is required"))
			}
			log.Warn().Err(err).Str("path", keyPath).Msg("unable to provision secrets key")
		} else if created {
			log.Info().Str("path", keyPath).Msg("generated persistent secrets key")
		}
	}

	settings("")
	credentials := signals.StartLaunchPhase(ctx, signals.PhaseCredentialStore)
	var profile *desktopSettings
	if opts.SingleUser && opts.PrimaryCredentialStore != nil {
		if homeErr != nil {
			credentials(signals.ErrStorageUnavailable)
			return failed(errors.New("cannot open the desktop settings directory"))
		}
		profile = &desktopSettings{dir: home, chooseLegacy: opts.ChooseLegacySettings, keys: opts.PrimaryCredentialStore, write: writeSettingsFile}
		if err := profile.restoreForStartup(&cfg); err != nil {
			credentials(signals.ErrSettingsInvalid)
			return failed(fmt.Errorf("cannot restore desktop settings: %w", err))
		}
	}
	if opts.PrimaryCredentialStore != nil && (profile == nil || !profile.managed.Load()) {
		if err := hydratePrimaryCredential(&cfg, opts.PrimaryCredentialStore); err != nil {
			credentials(signals.ErrCredentialStore)
			return failed(fmt.Errorf("agentd: load primary credential: %w", err))
		}
	}
	// Resolve and freeze the sandbox mode once, before anything constructs
	// tools, registries, or background workers. An invalid launch value fails
	// startup here rather than warning and continuing in a different mode.
	sandboxRes := cfg.Exec.Sandbox.Resolution
	if err := sandbox.SetProcessSandboxMode(sandboxRes.Mode); err != nil {
		credentials(signals.ErrSettingsInvalid)
		return failed(fmt.Errorf("agentd: sandbox mode: %w", err))
	}
	sandbox.LogLaunch(sandboxRes)
	ctx = sandbox.WithSandboxMode(ctx, sandboxRes.Mode)
	credentials("")
	applyDesktopDefaults(&cfg, opts)
	profile.applyChrome(&cfg, opts)
	profile.prepareImport(&cfg)
	if profile != nil {
		prices, err := observability.CompilePrices(profile.current.Prices)
		if err != nil {
			return failed(errSetupInvalid)
		}
		recorder.SetPrices(prices)
	}
	// Publish configured model metadata before anything budgets context: a model
	// missing from the built-in table otherwise falls back to a conservative 32k
	// window, which truncates tool results and can strand agents in retry loops.
	llm.SetContextWindowOverrides(cfg.Models.ContextWindows, cfg.Models.DefaultContextWindowTokens)

	cfg.LogPath = resolveServerLogPath(cfg.LogPath, opts.SingleUser)
	stop = startDiagnostics(ctx, &cfg)

	var providerAuth *providerauth.Manager
	if opts.PrimaryCredentialStore != nil {
		providerAuth = providerauth.NewManager(opts.PrimaryCredentialStore)
	}
	a, err := newApp(signals.WithRecorder(ctx, recorder), &cfg, providerAuth, opts.AccessToken, profile)
	if err != nil {
		return failed(fmt.Errorf("agentd: initialize application: %w", err))
	}
	a.primaryCredentialStore = opts.PrimaryCredentialStore
	a.providerAuth = providerAuth
	a.singleUser = opts.SingleUser
	if opts.SingleUser {
		a.chatTerminals = newChatTerminals(a)
	}
	a.mcpOAuthCompleted = opts.MCPOAuthCompleted
	return a, launch, shutdown, nil

}

// Desktop startup, rotation and native log reveal must agree on one
// profile-owned file. A legacy path can point outside the profile.
func resolveServerLogPath(configured string, singleUser bool) string {
	if !singleUser {
		return configured
	}
	return config.DefaultLogPath()
}

func hydratePrimaryCredential(cfg *config.Config, store PrimaryCredentialStore) error {
	if cfg == nil || store == nil {
		return nil
	}
	provider := config.NormalizeProvider(cfg.LLMClient.Provider)
	if provider == "" {
		provider = "openai"
	}
	if credential := cfg.LLMClient.ActiveAPIKey(); credential != "" {
		if err := store.Save(provider, credential); err != nil {
			return fmt.Errorf("save %s credential: %w", provider, err)
		}
		return nil
	}
	credential, found, err := store.Load(provider)
	if err != nil {
		return fmt.Errorf("load %s credential: %w", provider, err)
	}
	if found {
		cfg.LLMClient.SetActiveAPIKey(credential)
		// Setup seeds a matching summary client but persists no duplicate key.
		summary := &cfg.Summary.LLMClient
		if cfg.Summary.APIKeySecret == "" && summary.ActiveAPIKey() == "" &&
			config.NormalizeProvider(summary.Provider) == provider &&
			summary.ActiveBaseURL() != "" && summary.ActiveBaseURL() == cfg.LLMClient.ActiveBaseURL() {
			summary.SetActiveAPIKey(credential)
		}
	}
	return nil
}

// The runtime owns the file even when no exporter is configured. Keep it
// open until exporter shutdown has finished, including on a failed start.
func startDiagnostics(ctx context.Context, cfg *config.Config) func(context.Context) error {
	observability.InitLogger(cfg.LogPath, cfg.LogLevel)
	var shutdown func(context.Context) error
	if cfg.Obs.OTLP != "" {
		stop, err := observability.InitOTel(ctx, cfg.Obs)
		if err != nil {
			log.Warn().Str("event", "runtime.export.failed").Msg("Telemetry export is unavailable")
		} else {
			shutdown = stop
			observability.EnableOTelLogging(cfg.Obs.ServiceName)
		}
	}
	return func(ctx context.Context) error {
		defer observability.CloseLogger()
		if shutdown != nil {
			return shutdown(ctx)
		}
		return nil
	}
}

func stopDiagnosticsOnError(shutdown func(context.Context) error) {
	log.Error().Str("event", "app.start.failed").Msg("Runtime startup failed")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		log.Warn().Err(err).Msg("otel shutdown failed")
	}
}
