package agentd

import (
	"context"
	"errors"
	"net/http"

	"manifold/internal/agentd/studioapi"
	persist "manifold/internal/persistence"
	studioassets "manifold/internal/studio/assets"
	studiogpu "manifold/internal/studio/gpu"
	studioruntime "manifold/internal/studio/runtime"
	studioservice "manifold/internal/studio/service"
)

// studioService lazily builds the Studio service from whatever the application
// has wired, following the accessor idiom in warpp_runtime.go. Lazy rather than
// eager because Studio is off by default: an operator who never enables it
// should not pay for a GPU probe or a store handle at startup.
func (a *app) studioService() *studioservice.Service {
	if a == nil {
		return nil
	}
	if a.studio != nil {
		return a.studio
	}

	var store persist.StudioProjectStore
	var assetStore persist.StudioAssetStore
	if a.mgr != nil {
		store = a.mgr.Studio
		assetStore = a.mgr.StudioAssets
	}

	a.studio = studioservice.New(studioservice.Deps{
		Store:    store,
		Projects: a.projectsService,
		GPU:      a.studioGPUProvider(),
		Config:   a.cfg.Studio,
		// Files live under the owning Manifold project, so they inherit its
		// directory and travel with it.
		AssetStore: assetStore,
		AssetFiles: studioassets.NewStore(
			func(ctx context.Context, userID int64, manifoldProjectID string) (string, error) {
				if a.projectsService == nil {
					return "", errors.New("projects service unavailable")
				}
				return a.projectsService.ContentRoot(ctx, userID, manifoldProjectID)
			},
			a.cfg.Studio.Assets.MaxBytes,
		),
		// One runtime per process: every Studio SSE stream and every write go
		// through it, so a subscriber attached by one request sees writes made
		// by another.
		Events: a.studioEvents(),
	})
	return a.studio
}

// studioGPUProvider resolves the process GPU device once and caches it, so a
// second Studio consumer shares the device rather than opening another.
//
// A failure here is not fatal: every Studio GPU path has a CPU sibling, so an
// unavailable GPU only costs speed. See wiki/architecture/compute-placement.md.
func (a *app) studioGPUProvider() studiogpu.Provider {
	if a.studioGPU != nil {
		return a.studioGPU
	}

	provider, release, err := studiogpu.NewProvider(studiogpu.Options{
		Disabled:             !a.cfg.Studio.GPUEnabled(),
		AllowSoftwareAdapter: a.cfg.Studio.GPU.AllowSoftwareAdapter,
	})
	if err != nil {
		a.studioGPU = studiogpu.Unavailable("gpu provider error: " + err.Error())
		return a.studioGPU
	}

	a.studioGPU = provider
	a.studioGPURelease = release
	return a.studioGPU
}

// studioAPIDeps builds the transport dependencies for the Studio handlers.
func (a *app) studioAPIDeps() studioapi.Deps {
	return studioapi.Deps{
		RequireUserID: a.requireUserID,
		Service:       a.studioService,
		WriteJSON:     writeJSON,
		WriteError:    writeError,
	}
}

func (a *app) studioStatusHandler() http.HandlerFunc {
	return studioapi.StatusHandler(a.studioAPIDeps())
}

func (a *app) studioProjectsHandler() http.HandlerFunc {
	return studioapi.ProjectsHandler(a.studioAPIDeps())
}

func (a *app) studioProjectDetailHandler() http.HandlerFunc {
	return studioapi.ProjectDetailHandler(a.studioAPIDeps())
}

// studioEvents returns the process-wide Studio event bus, creating it on first
// use. It carries live notifications only, never history: a client that misses
// an event recovers by refetching the document.
func (a *app) studioEvents() *studioruntime.Runtime {
	if a.studioRuntime == nil {
		a.studioRuntime = studioruntime.New()
	}
	return a.studioRuntime
}
