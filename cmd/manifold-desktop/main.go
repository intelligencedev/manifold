package main

import (
	"context"
	"log"
	"os"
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
	"manifold/internal/desktopauth"
)

func main() {
	executable, err := os.Executable()
	if err != nil {
		log.Fatalf("resolve desktop executable: %v", err)
	}
	if err := configureDesktopRuntime(executable); err != nil {
		log.Fatal(err)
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
	accessToken := ""
	var backend *agentd.Server
	if backendURL == "" {
		credentialStore, err := credentials.NewFileStore(config.DefaultCredentialsPath(), config.DefaultSecretsKeyPath())
		if err != nil {
			log.Fatal(err)
		}
		accessToken, err = desktopauth.GenerateToken()
		if err != nil {
			log.Fatal(err)
		}
		if mcpConfigPath := strings.TrimSpace(os.Getenv(mcpConfigEnvironment)); mcpConfigPath != "" {
			if err := resolveDesktopMCPSecrets(mcpConfigPath, credentialStore); err != nil {
				log.Printf("resolve desktop MCP secrets: %v", err)
			}
		}
		backend, err = agentd.Start(context.Background(), agentd.ServerOptions{
			LoopbackOnly:           true,
			RandomPort:             true,
			AccessToken:            accessToken,
			PrimaryCredentialStore: credentialStore,
			SingleUser:             true,
			MCPOAuthCompleted: func(serverID int64) {
				nativeShell.emit(mcpOAuthCompletedEvent, serverID)
			},
		})
		if err != nil {
			log.Fatal(err)
		}
		backendURL = backend.URL()
		defer shutdownBackend(backend)
	}

	handler, err := desktop.NewHandler(desktop.Options{
		BackendURL:  backendURL,
		AccessToken: accessToken,
	})
	if err != nil {
		log.Fatal(err)
	}
	projectMounts, err := desktop.NewProjectMounts(backendURL, accessToken)
	if err != nil {
		log.Fatal(err)
	}
	chatAttachments := desktop.NewChatAttachments()
	microphonePermissions := desktop.NewMicrophonePermissions()

	err = wails.Run(&options.App{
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
			UniqueId: "com.intelligence.manifold.desktop",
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
		},
		OnBeforeClose: nativeShell.beforeClose,
		OnShutdown: func(context.Context) {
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
		Bind: []interface{}{projectMounts, chatAttachments, microphonePermissions, desktopNavigation, desktopNotifications, desktopBrowser},
	})
	if err != nil {
		log.Fatal(err)
	}
}

func shutdownBackend(backend *agentd.Server) {
	if backend == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := backend.Shutdown(ctx); err != nil {
		log.Printf("shutdown Manifold backend: %v", err)
	}
}
