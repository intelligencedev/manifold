package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"manifold/internal/agentd"
	"manifold/internal/config"
	"manifold/internal/credentials"
	"manifold/internal/desktop"
	"manifold/internal/desktop/ui"
	"manifold/internal/desktopauth"
	"manifold/internal/desktopdiscovery"
	"manifold/internal/profile"
)

const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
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
				sandboxMode:   strings.TrimSpace(*sandboxMode),
				chrome:        *chrome,
				chromeDefault: chromeDefault,
			})
		},
		handOff: handOff,
	}.launch(context.Background(), flag.Args())
}

type serveOptions struct {
	sandboxMode   string
	chrome        bool
	chromeDefault bool
}

// serve runs the app until the user quits. The caller owns lock and releases
// it after serve returns, once every writer has stopped.
func serve(lock *profile.Lock, opts serveOptions) error {
	if err := configureDesktopRuntime(); err != nil {
		return err
	}

	windowStore, err := desktop.NewWindowStateStore()
	if err != nil {
		log.Printf("configure desktop window state: %v", err)
	}
	windowState := desktop.DefaultWindowState()
	if windowStore != nil {
		loadedState, loadErr := windowStore.Load()
		if loadErr != nil {
			log.Printf("load desktop window state: %v", loadErr)
		} else {
			windowState = loadedState
		}
	}
	nativeShell := newNativeShell(windowStore, windowState)
	desktopNavigation := desktop.NewDesktopNavigation()
	desktopNotifications := desktop.NewDesktopNotifications(nativeShell.activate)
	desktopBrowser := desktop.NewBrowser()

	backendURL := strings.TrimSpace(os.Getenv("MANIFOLD_DESKTOP_BACKEND_URL"))
	if backendURL != "" && opts.sandboxMode != "" {
		return errors.New("--sandbox cannot change the sandbox mode of a remote backend at MANIFOLD_DESKTOP_BACKEND_URL; launch that backend with --sandbox instead")
	}
	accessToken := ""
	var backend *agentd.Server
	if backendURL == "" {
		credentialStore, err := credentials.NewFileStore(config.DefaultCredentialsPath(), config.DefaultSecretsKeyPath())
		if err != nil {
			return err
		}
		accessToken, err = desktopauth.GenerateToken()
		if err != nil {
			return err
		}
		backend, err = agentd.Start(context.Background(), agentd.ServerOptions{
			LoopbackOnly:           true,
			RandomPort:             true,
			AccessToken:            accessToken,
			PrimaryCredentialStore: credentialStore,
			SingleUser:             true,
			DesktopChrome:          opts.chrome,
			DefaultDesktopChrome:   opts.chromeDefault,
			SandboxMode:            opts.sandboxMode,
			MCPOAuthCompleted: func(serverID int64) {
				nativeShell.emit(mcpOAuthCompletedEvent, serverID)
			},
		})
		if err != nil {
			return err
		}
		defer shutdownBackend(backend)
		backendURL = backend.URL()
		// Publish the live endpoint + token atomically so external agents and
		// internal self-call tools can authenticate. Overwrites any stale file
		// from a crashed earlier run.
		if err := desktopdiscovery.Write(backendURL, accessToken); err != nil {
			log.Printf("desktop discovery write failed: %v", err)
		}
		defer func() {
			if err := desktopdiscovery.Remove(); err != nil {
				log.Printf("remove desktop discovery: %v", err)
			}
		}()
	}

	handler, err := ui.NewHandler(ui.Options{
		BackendURL:  backendURL,
		AccessToken: accessToken,
	})
	if err != nil {
		return err
	}
	projectMounts, err := desktop.NewProjectMounts(backendURL, accessToken)
	if err != nil {
		return err
	}
	chatAttachments := desktop.NewChatAttachments()
	streams, err := desktop.NewStreams(backendURL, accessToken)
	if err != nil {
		return err
	}
	microphonePermissions := desktop.NewMicrophonePermissions()

	bindings := []interface{}{projectMounts, chatAttachments, microphonePermissions, desktopNavigation, desktopNotifications, desktopBrowser, streams}
	if backend != nil {
		bindings = append(bindings, backend.ChatTerminals())
	}
	return wails.Run(&options.App{
		Title:       "Manifold",
		Width:       windowState.Width,
		Height:      windowState.Height,
		MinWidth:    900,
		MinHeight:   640,
		AssetServer: &assetserver.Options{Handler: handler},
		Menu:        nativeShell.applicationMenu(),
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop:     true,
			DisableWebViewDrop: true,
		},
		BackgroundColour: &options.RGBA{
			R: 9,
			G: 13,
			B: 18,
			A: 255,
		},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: instanceID,
			OnSecondInstanceLaunch: func(instance options.SecondInstanceData) {
				for _, argument := range instance.Args {
					if desktopNavigation.OpenURL(argument) {
						break
					}
				}
				nativeShell.activate()
			},
		},
		OnStartup: func(ctx context.Context) {
			// Must run before the frontend calls getUserMedia: without it the
			// webview denies capture on its own and both chat dictation and
			// Realtime fail even with microphone access granted.
			if !desktop.EnableWebViewMediaCapture() {
				log.Printf("microphone capture unavailable: webview media permission handler not installed")
			}
			nativeShell.startup(ctx)
			desktopNavigation.Startup(ctx)
			desktopBrowser.Startup(ctx)
			if err := desktopNotifications.Startup(ctx); err != nil {
				log.Printf("initialize desktop notifications: %v", err)
			}
			projectMounts.Startup(ctx)
			chatAttachments.Startup(ctx)
			// The window exists and Wails holds its single-instance lock, so
			// later launches can hand over from here on.
			if err := lock.MarkReady(); err != nil {
				log.Printf("accept later launches: %v", err)
			}
		},
		OnBeforeClose: nativeShell.beforeClose,
		OnShutdown: func(context.Context) {
			if err := lock.MarkClosing(); err != nil {
				log.Printf("stop accepting later launches: %v", err)
			}
			desktopNotifications.Shutdown()
			shutdownBackend(backend)
		},
		Mac: &mac.Options{
			TitleBar:             mac.TitleBarDefault(),
			Appearance:           mac.NSAppearanceNameDarkAqua,
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			OnUrlOpen: func(rawURL string) {
				if desktopNavigation.OpenURL(rawURL) {
					nativeShell.activate()
				}
			},
		},
		Windows: &windows.Options{
			Theme:                windows.SystemDefault,
			DisablePinchZoom:     true,
			IsZoomControlEnabled: false,
		},
		Bind: bindings,
	})
}

func shutdownBackend(backend *agentd.Server) {
	if backend == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := backend.Shutdown(ctx); err != nil {
		log.Printf("shutdown Manifold backend: %v", err)
	}
}
