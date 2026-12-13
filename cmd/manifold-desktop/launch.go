package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"manifold/internal/desktop"
	"manifold/internal/profile"
)

// claimTimeout bounds how long a launch waits for an earlier process that is
// starting, or draining its backend for up to shutdownTimeout.
const claimTimeout = shutdownTimeout + 5*time.Second

// launcher makes sure one process owns the profile before anything reads or
// writes it. Every other launch only asks the owner to show itself.
type launcher struct {
	lockDir string
	timeout time.Duration // claimTimeout when zero
	serve   func(*profile.Lock) error
	handOff func(args []string) error
}

func (l launcher) launch(ctx context.Context, args []string) (err error) {
	timeout := l.timeout
	if timeout <= 0 {
		timeout = claimTimeout
	}
	claimCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	lock, err := profile.Claim(claimCtx, l.lockDir)
	if errors.Is(err, profile.ErrRunning) {
		return l.handOff(deepLinkArgs(args))
	}
	if err != nil {
		return fmt.Errorf("start Manifold: %w", err)
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil {
			err = errors.Join(err, fmt.Errorf("release profile: %w", releaseErr))
		}
	}()
	return l.serve(lock)
}

// deepLinkArgs keeps the only argument a launch may forward to the owner.
func deepLinkArgs(args []string) []string {
	for _, arg := range args {
		if _, ok := desktop.DeepLinkRoute(arg); ok {
			return []string{arg}
		}
	}
	return nil
}

// handOff activates the running app. Wails forwards os.Args to the process
// holding instanceID and exits this one, so Run returns only on failure. The
// owner held that lock when it marked the profile ready. If it has crashed
// since, the startup hook closes the empty window this process would open.
func handOff(args []string) error {
	os.Args = append(os.Args[:1:1], args...)
	err := wails.Run(&options.App{
		Title:              "Manifold",
		StartHidden:        true,
		AssetServer:        &assetserver.Options{Handler: http.NotFoundHandler()},
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: instanceID},
		OnStartup:          runtime.Quit,
	})
	if err != nil {
		return fmt.Errorf("activate the running Manifold: %w", err)
	}
	log.Print("the running Manifold closed before it could be activated")
	return nil
}
