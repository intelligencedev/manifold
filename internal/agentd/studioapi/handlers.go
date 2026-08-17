// Package studioapi is the HTTP transport for Studio.
//
// It follows the fleetapi/durableapi pattern: a Deps struct of callbacks
// supplied by the composition root, so the handlers can be tested with fakes and
// carry no knowledge of the application wiring.
package studioapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	persist "manifold/internal/persistence"
	"manifold/internal/studio/model"
	"manifold/internal/studio/ops"
	"manifold/internal/studio/service"
)

// Deps are the callbacks the handlers need from the composition root.
type Deps struct {
	RequireUserID func(*http.Request) (int64, error)
	Service       func() *service.Service
	WriteJSON     func(http.ResponseWriter, int, any)
	WriteError    func(http.ResponseWriter, int, error)
}

func (d Deps) ready() bool {
	return d.RequireUserID != nil && d.Service != nil && d.WriteJSON != nil && d.WriteError != nil
}

// resolve performs the checks every handler shares: dependencies wired, caller
// authenticated, service available.
func (d Deps) resolve(w http.ResponseWriter, r *http.Request) (*service.Service, int64, bool) {
	if !d.ready() {
		http.Error(w, "studio unavailable", http.StatusServiceUnavailable)
		return nil, 0, false
	}
	userID, err := d.RequireUserID(r)
	if err != nil {
		d.WriteError(w, http.StatusUnauthorized, errors.New("unauthorized"))
		return nil, 0, false
	}
	svc := d.Service()
	if svc == nil {
		d.WriteError(w, http.StatusServiceUnavailable, service.ErrUnavailable)
		return nil, 0, false
	}
	return svc, userID, true
}

// StatusHandler serves GET /api/studio/status.
func StatusHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, deps)
			return
		}
		svc, _, ok := deps.resolve(w, r)
		if !ok {
			return
		}
		deps.WriteJSON(w, http.StatusOK, svc.Status(r.Context()))
	}
}

// ProjectsHandler serves GET and POST /api/studio/projects.
func ProjectsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, userID, ok := deps.resolve(w, r)
		if !ok {
			return
		}

		switch r.Method {
		case http.MethodGet:
			projects, err := svc.ListProjects(r.Context(), userID)
			if err != nil {
				writeServiceError(w, deps, err)
				return
			}
			deps.WriteJSON(w, http.StatusOK, map[string]any{"projects": projects})

		case http.MethodPost:
			var body struct {
				Name string `json:"name"`
			}
			if err := decodeJSON(r, &body); err != nil {
				deps.WriteError(w, http.StatusBadRequest, err)
				return
			}
			created, err := svc.CreateProject(r.Context(), userID, body.Name)
			if err != nil {
				writeServiceError(w, deps, err)
				return
			}
			deps.WriteJSON(w, http.StatusCreated, created)

		default:
			methodNotAllowed(w, deps)
		}
	}
}

// maxOpsBodyBytes caps an operation batch. Batches are small by design — a
// gesture, not a document — so a large body means either a bug or an attempt to
// push a whole song through the incremental path.
const maxOpsBodyBytes = 4 << 20

// ProjectDetailHandler serves GET, PUT and DELETE /api/studio/projects/{id}.
func ProjectDetailHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, userID, ok := deps.resolve(w, r)
		if !ok {
			return
		}

		rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/studio/projects/"), "/")
		projectID, sub, _ := strings.Cut(rest, "/")
		if projectID == "" {
			deps.WriteError(w, http.StatusNotFound, errors.New("not found"))
			return
		}
		if sub != "" {
			if sub == "ops" {
				handleOps(w, r, deps, svc, userID, projectID)
				return
			}
			deps.WriteError(w, http.StatusNotFound, errors.New("not found"))
			return
		}

		switch r.Method {
		case http.MethodGet:
			detail, found, err := svc.GetProject(r.Context(), userID, projectID)
			if err != nil {
				writeServiceError(w, deps, err)
				return
			}
			if !found {
				deps.WriteError(w, http.StatusNotFound, errors.New("not found"))
				return
			}
			deps.WriteJSON(w, http.StatusOK, detail)

		case http.MethodPut:
			var body struct {
				Document model.Project `json:"document"`
				// BaseVersion is the version the client last read. It may also
				// be supplied as If-Match, which is what a plain HTTP client
				// reaches for; the header wins when both are present.
				BaseVersion int64 `json:"base_version"`
			}
			if err := decodeJSON(r, &body); err != nil {
				deps.WriteError(w, http.StatusBadRequest, err)
				return
			}
			if match := strings.TrimSpace(r.Header.Get("If-Match")); match != "" {
				parsed, err := strconv.ParseInt(strings.Trim(match, `"`), 10, 64)
				if err != nil {
					deps.WriteError(w, http.StatusBadRequest, errors.New("invalid If-Match version"))
					return
				}
				body.BaseVersion = parsed
			}

			updated, err := svc.ReplaceProject(r.Context(), userID, projectID, body.Document, body.BaseVersion)
			if err != nil {
				writeServiceError(w, deps, err)
				return
			}
			deps.WriteJSON(w, http.StatusOK, updated)

		case http.MethodDelete:
			deleted, err := svc.DeleteProject(r.Context(), userID, projectID)
			if err != nil {
				writeServiceError(w, deps, err)
				return
			}
			if !deleted {
				deps.WriteError(w, http.StatusNotFound, errors.New("not found"))
				return
			}
			w.WriteHeader(http.StatusNoContent)

		default:
			methodNotAllowed(w, deps)
		}
	}
}

func decodeJSON(r *http.Request, target any) error {
	defer func() { _ = r.Body.Close() }()
	// Bounded so a malformed or hostile request cannot buffer without limit. A
	// song document is text; 32 MiB is far above any realistic Phase 0 document
	// and far below a memory hazard.
	limited := http.MaxBytesReader(nil, r.Body, 32<<20)
	if err := json.NewDecoder(limited).Decode(target); err != nil {
		return errors.New("invalid request body")
	}
	return nil
}

// writeServiceError maps service errors onto status codes. A stale version is a
// 409 so the client knows to refetch and replay rather than retrying verbatim.
func writeServiceError(w http.ResponseWriter, deps Deps, err error) {
	switch {
	case errors.Is(err, persist.ErrStudioVersionConflict):
		deps.WriteError(w, http.StatusConflict, err)
	case errors.Is(err, service.ErrProjectNotFound):
		deps.WriteError(w, http.StatusNotFound, err)
	case errors.Is(err, service.ErrInvalidOps):
		// 422 rather than 400: the request was well-formed, but the edit it
		// described is not applicable to this document. The reason is kept
		// intact so an agent can correct itself instead of retrying blindly.
		deps.WriteError(w, http.StatusUnprocessableEntity, err)
	case errors.Is(err, service.ErrUnavailable):
		deps.WriteError(w, http.StatusServiceUnavailable, err)
	default:
		deps.WriteError(w, http.StatusBadRequest, err)
	}
}

func methodNotAllowed(w http.ResponseWriter, deps Deps) {
	if deps.WriteError != nil {
		deps.WriteError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// handleOps serves POST /api/studio/projects/{id}/ops.
//
// This is the editor write path. It carries base_version so a client that has
// fallen behind is told to refetch rather than silently overwriting another
// client's work, and it returns the inverse batch, which the caller pushes onto
// its undo stack.
func handleOps(w http.ResponseWriter, r *http.Request, deps Deps, svc *service.Service, userID int64, projectID string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, deps)
		return
	}

	var body struct {
		BaseVersion int64    `json:"base_version"`
		Ops         []ops.Op `json:"ops"`
		// Origin lets a client recognise its own echo when these are fanned out
		// over SSE, so an optimistic edit is not applied to itself twice.
		Origin string `json:"origin,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOpsBodyBytes)).Decode(&body); err != nil {
		deps.WriteError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if len(body.Ops) == 0 {
		deps.WriteError(w, http.StatusBadRequest, errors.New("ops must not be empty"))
		return
	}

	summary, inverse, err := svc.ApplyOps(r.Context(), userID, projectID, body.Ops, body.BaseVersion)
	if err != nil {
		writeServiceError(w, deps, err)
		return
	}

	deps.WriteJSON(w, http.StatusOK, map[string]any{
		"version": summary.Version,
		"name":    summary.Name,
		"inverse": inverse,
		"origin":  body.Origin,
	})
}
