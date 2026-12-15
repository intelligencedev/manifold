package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"manifold/internal/agentd"
	"manifold/internal/config"
	"manifold/internal/credentials"
	"manifold/internal/desktop"
	"manifold/internal/desktop/ui"
	"manifold/internal/desktopauth"
	"manifold/internal/desktopdiscovery"
	"manifold/internal/egress"
	"manifold/internal/profile"
	"manifold/internal/signals"
)

const (
	appName         = "Manifold"
	shutdownTimeout = 10 * time.Second
)

func main() {
	// On Linux the command sandbox re-executes this binary as its egress
	// supervisor. That child never starts the app.
	if handled, code := egress.RunSupervisorCommand(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled {
		os.Exit(code)
	}
	if err := run(); err != nil {
		zlog.Error().Str("event", startupFailureEvent(err)).Msg("Desktop startup failed")
		os.Exit(1)
	}
}

func startupFailureEvent(err error) string {
	if errors.Is(err, profile.ErrBusy) {
		return "app.profile.busy"
	}
	return "app.start.failed"
}

func run() error {
	started := time.Now()
	sandboxMode := flag.String("sandbox", "", "Sandbox mode for this launch: enforced | permissive | off (overrides MANIFOLD_SANDBOX_MODE and exec.sandbox.mode; immutable for the process)")
	chrome := flag.Bool("connected-chrome", false, "Enable the local Chrome pairing panel for this launch")
	flag.Parse()
	chromeDefault := true
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "connected-chrome" {
			chromeDefault = false
		}
	})
	if err := prepareProfile(); err != nil {
		return err
	}
	configDir, err := config.DefaultConfigDir()
	if err != nil {
		return err
	}
	return launcher{
		lockDir: filepath.Join(configDir, "run"),
		serve: func(lock *profile.Lock) error {
			return serve(lock, serveOptions{
				started:       started,
				sandboxMode:   strings.TrimSpace(*sandboxMode),
				chrome:        *chrome,
				chromeDefault: chromeDefault,
			})
		},
		handOff: handOff,
	}.launch(context.Background(), flag.Args())
}

type serveOptions struct {
	started       time.Time
	sandboxMode   string
	chrome        bool
	chromeDefault bool
}

// serve runs the app until the user quits. The caller owns lock and releases
// it after serve returns, once every writer has stopped. On macOS Quit ends the
// process inside serve, which releases the lock too.
func serve(lock *profile.Lock, opts serveOptions) error {
	if err := lock.ActivateDesktop(); err != nil {
		return err
	}
	if profile.Isolated() {
		opts.chrome, opts.chromeDefault = false, false
		opts.sandboxMode = ""
	}
	if err := configureDesktopRuntime(); err != nil {
		return err
	}
	backendURL := ""
	if legacyDiscovery && !profile.Isolated() {
		backendURL = desktopdiscovery.EnvOverride()
	}
	if backendURL != "" && opts.sandboxMode != "" {
		return errors.New("--sandbox cannot change the sandbox mode of a remote backend at MANIFOLD_DESKTOP_BACKEND_URL; launch that backend with --sandbox instead")
	}

	h := &host{lock: lock, shell: newNativeShell(loadWindowState())}
	h.navigation = desktop.NewDesktopNavigation(h.emit)
	defer h.stop()
	// The app comes before the backend: creating it ends this process if an
	// older Manifold without the profile lock is still running.
	h.app = application.New(h.options())

	accessToken := ""
	if backendURL == "" {
		var err error
		if accessToken, err = h.startBackend(opts); err != nil {
			return h.recoverFrom(err)
		}
		backendURL = h.backend.URL()
	}
	if err := h.connect(backendURL, accessToken); err != nil {
		return err
	}

	if backend := h.backend; backend != nil {
		if recorder := backend.LocalDiagnostics(); recorder != nil {
			h.shell.setRecorder(recorder)
		}
		h.app.Event.RegisterApplicationEventHook(events.Common.SystemWillSleep, powerHook(true, backend.SetSystemSleeping, h.emit))
		h.app.Event.RegisterApplicationEventHook(events.Common.SystemDidWake, powerHook(false, backend.SetSystemSleeping, h.emit))
	}
	h.shell.installTray(h.app, runtime.GOOS)
	h.app.Menu.SetApplicationMenu(applicationMenu(h.emit, h.shell.activate, h.app.Quit))
	if runtime.GOOS == "darwin" {
		h.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { h.shell.activate() })
	}
	h.app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(event *application.ApplicationEvent) {
		if h.navigation.OpenURL(event.Context().URL()) {
			h.shell.activate()
		}
	})
	h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		window := h.shell.open(h.app, runtime.GOOS)
		desktop.MountDroppedFolders(h.app.Context(), window, h.mounts)
		// The window exists and Wails holds its single-instance lock, so later
		// launches can hand over from here on.
		if err := lock.MarkReady(); err != nil {
			log.Printf("accept later launches: %v", err)
		}
	})
	return h.app.Run()
}

// recoverFrom runs the app without its backend or window, so that the user
// learns why it could not start and can check the database. It returns cause
// once they quit.
func (h *host) recoverFrom(cause error) error {
	backups := desktop.NewBackups(h.app)
	r := recovery{
		restore:   backups.Restore,
		rollback:  backups.Rollback,
		workspace: backups.ChooseWorkspace,
		ask: func(title, message string, buttons ...string) string {
			return desktop.Ask(h.app.Context(), h.app, title, message, buttons...)
		},
		storage: desktop.NewStorageCheck(h.app, agentd.DatabasePath),
		showLog: desktop.NewDiagnostics(h.app, nil).RevealLog,
	}
	if !profile.Isolated() {
		r.createLocal = h.lock.CreateLocal
	}
	h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		// Later launches hand over to this one instead of waiting for it.
		if err := h.lock.MarkReady(); err != nil {
			log.Printf("accept later launches: %v", err)
		}
		go func() {
			r.run(h.app.Context(), cause)
			h.app.Quit()
		}()
	})
	return errors.Join(cause, h.app.Run())
}

// showLog reveals the log file in the system's file manager.
func loadWindowState() (*desktop.WindowStateStore, desktop.WindowState) {
	store, err := desktop.NewWindowStateStore()
	if err != nil {
		log.Printf("configure desktop window state: %v", err)
		return nil, desktop.DefaultWindowState()
	}
	state, err := store.Load()
	if err != nil {
		log.Printf("load desktop window state: %v", err)
	}
	return store, state
}

// host holds what the running app owns and has to stop.
type host struct {
	revoke     context.CancelFunc
	lock       *profile.Lock
	app        *application.App
	shell      *nativeShell
	navigation *desktop.DesktopNavigation
	mounts     *desktop.ProjectMounts
	backend    *agentd.Server
	handler    http.Handler // set by connect, before Run serves any request
	stopOnce   sync.Once
}

// emit sends an event to the UI. The UI connects only once the app is running.
func (h *host) emit(name string, data ...any) bool {
	return h.app.Event.Emit(name, data...)
}

func (h *host) options() application.Options {
	return application.Options{
		Name:        appName,
		Description: "Agent workspace",
		Assets: application.AssetOptions{
			Handler: http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				h.handler.ServeHTTP(response, request)
			}),
			Middleware: ui.RequireOrigin(ui.AppOrigin(runtime.GOOS)),
		},
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: instanceID,
			OnSecondInstanceLaunch: func(launch application.SecondInstanceData) {
				h.shell.record(signals.LaunchForwarded{})
				for _, argument := range launch.Args {
					if h.navigation.OpenURL(argument) {
						break
					}
				}
				h.shell.activate()
			},
		},
		ShouldQuit: func() bool { h.shell.quitting.Store(true); return true },
		OnShutdown: h.stop,
		// Release builds of Wails drop these unless the app handles them.
		ErrorHandler:   func(err error) { h.shell.hostWarning(err.Error()) },
		WarningHandler: h.shell.hostWarning,
		PanicHandler: func(*application.PanicDetails) {
			zlog.Error().Str("event", "app.host.panic").Msg("Desktop host stopped unexpectedly")
			os.Exit(1)
		},
	}
}

// startBackend starts the private backend and returns its access token.
func (h *host) startBackend(opts serveOptions) (string, error) {
	credentialStore, err := credentials.NewFileStore(config.DefaultCredentialsPath(), config.DefaultSecretsKeyPath())
	if err != nil {
		return "", err
	}
	accessToken, err := desktopauth.GenerateToken()
	if err != nil {
		return "", err
	}
	h.backend, err = agentd.Start(context.Background(), agentd.ServerOptions{
		LaunchStartedAt:        opts.started,
		LoopbackOnly:           true,
		RandomPort:             true,
		AccessToken:            accessToken,
		PrimaryCredentialStore: credentialStore,
		ChooseLegacySettings:   func() (string, error) { return desktop.ChooseLegacySettings(h.app) },
		SingleUser:             true,
		LegacyDiscovery:        legacyDiscovery && !profile.Isolated(),
		DesktopChrome:          opts.chrome,
		DefaultDesktopChrome:   opts.chromeDefault,
		SandboxMode:            opts.sandboxMode,
		MCPOAuthCompleted: func(serverID int64) {
			h.emit(mcpOAuthCompletedEvent, serverID)
		},
	})
	if err != nil {
		return "", err
	}
	// The desktop engine never consumes discovery. Retain publication only
	// for legacy clients until the installed cutover has been exercised.
	if legacyDiscovery && !profile.Isolated() {
		if err := desktopdiscovery.Write(h.backend.URL(), accessToken); err != nil {
			log.Printf("desktop discovery write failed: %v", err)
		}
	}
	return accessToken, nil
}

// connect serves the UI and registers the native services it calls. Every
// exported method of a registered service is callable from the UI.
func (h *host) connect(backendURL, accessToken string) error {
	var err error
	lifetime, revoke := context.WithCancel(h.app.Context())
	h.revoke = revoke
	h.handler, err = ui.NewHandler(ui.Options{Stopped: lifetime.Done(),
		BackendURL:  backendURL,
		AccessToken: accessToken,
	})
	if err != nil {
		return err
	}
	h.mounts, err = desktop.NewProjectMounts(h.app, lifetime.Done(), backendURL, accessToken)
	if err != nil {
		return err
	}
	streams, err := desktop.NewStreams(lifetime.Done(), backendURL, accessToken)
	if err != nil {
		return err
	}
	for _, service := range []application.Service{
		application.NewService(h.mounts),
		application.NewService(h.navigation),
		application.NewService(streams),
		application.NewService(desktop.NewChatAttachments(h.app)),
		application.NewService(desktop.NewMicrophonePermissions()),
		application.NewService(desktop.NewMCPPrograms(h.app)),
		application.NewService(desktop.NewDesktopNotifications(h.navigation, h.shell.activate)),
		application.NewService(desktop.NewBrowser(h.app)),
		application.NewService(desktop.NewStorageCheck(h.app, agentd.DatabasePath)),
		application.NewService(desktop.NewPlaygroundExports(h.app)),
		application.NewService(desktop.NewFlowTemplates(h.app)),
		application.NewService(desktop.NewBackups(h.app)),
	} {
		h.app.RegisterService(service)
	}
	if h.backend != nil {
		h.app.RegisterService(application.NewService(h.backend.ChatTerminals()))
		h.app.RegisterService(application.NewService(desktop.NewDiagnostics(h.app, h.backend.LocalDiagnostics())))
	}
	return nil
}

// stop ends everything that writes to the profile. Wails calls it when the app
// quits, and serve calls it for a startup that failed before that.
func (h *host) stop() {
	h.stopOnce.Do(func() {
		if h.revoke != nil {
			h.revoke()
		}
		if err := h.lock.MarkClosing(); err != nil {
			log.Printf("stop accepting later launches: %v", err)
		}
		h.shell.close()
		if h.backend == nil {
			return
		}
		if legacyDiscovery && !profile.Isolated() {
			if err := desktopdiscovery.Remove(); err != nil {
				log.Printf("remove desktop discovery: %v", err)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := h.backend.Shutdown(ctx); err != nil {
			log.Printf("shutdown Manifold backend: %v", err)
		}
	})
}
