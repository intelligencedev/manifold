// Package studioapi is the HTTP transport for Studio.
//
// It follows the fleetapi/durableapi pattern: a Deps struct of callbacks
// supplied by the composition root, so the handlers can be tested with fakes and
// carry no knowledge of the application wiring.
package studioapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	persist "manifold/internal/persistence"
	"manifold/internal/studio/assets"
	"manifold/internal/studio/model"
	"manifold/internal/studio/ops"
	"manifold/internal/studio/runtime"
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
			switch sub {
			case "ops":
				handleOps(w, r, deps, svc, userID, projectID)
				return
			case "events":
				handleEvents(w, r, deps, svc, userID, projectID)
				return
			default:
				if rest, ok := strings.CutPrefix(sub, "assets"); ok {
					handleAssets(w, r, deps, svc, userID, projectID,
						strings.Trim(strings.TrimPrefix(rest, "/"), "/"))
					return
				}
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
	case errors.Is(err, service.ErrProjectNotFound),
		errors.Is(err, service.ErrAssetNotFound),
		errors.Is(err, os.ErrNotExist):
		deps.WriteError(w, http.StatusNotFound, err)
	case errors.Is(err, service.ErrAssetsUnavailable):
		deps.WriteError(w, http.StatusServiceUnavailable, err)
	case errors.Is(err, assets.ErrTooLarge):
		deps.WriteError(w, http.StatusRequestEntityTooLarge, err)
	case errors.Is(err, assets.ErrUnsupportedType):
		// The bytes are not a format Studio stores. 415 rather than 400: the
		// request was fine, the media type was not.
		deps.WriteError(w, http.StatusUnsupportedMediaType, err)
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

	summary, inverse, err := svc.ApplyOps(r.Context(), userID, projectID, body.Ops, body.BaseVersion, body.Origin)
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

// handleEvents serves GET /api/studio/projects/{id}/events as SSE.
//
// The stream opens with a snapshot carrying the current version, so a client
// knows on connect whether the document it holds is current, then delivers
// op_applied events as they are written. There is no replay: this runtime
// carries live notifications rather than history, so a client that misses
// anything recovers by refetching the document. That is why the snapshot exists
// and why a subscriber that falls behind is disconnected rather than skipped.
func handleEvents(w http.ResponseWriter, r *http.Request, deps Deps, svc *service.Service, userID int64, projectID string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, deps)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		deps.WriteError(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}

	events, cancel, err := svc.SubscribeProject(r.Context(), userID, projectID)
	if err != nil {
		writeServiceError(w, deps, err)
		return
	}
	defer cancel()

	version, err := svc.CurrentVersion(r.Context(), userID, projectID)
	if err != nil {
		writeServiceError(w, deps, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Proxies that buffer would defeat the point of a live stream.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// The subscription is taken before the version is read, so an edit landing
	// between the two is queued rather than lost: the client may see an event
	// it already has, which is harmless because versions are monotonic, whereas
	// missing one would leave it silently stale.
	writeEvent(w, flusher, runtime.Event{Type: runtime.EventSnapshot, Version: version, At: time.Now().UTC()})

	keepalive := time.NewTicker(studioKeepaliveInterval)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case event, open := <-events:
			if !open {
				// The runtime dropped us for falling behind. Ending the
				// response makes the client reconnect and refetch.
				return
			}
			if !writeEvent(w, flusher, event) {
				return
			}
		case <-keepalive.C:
			// A comment frame keeps intermediaries from timing out an idle
			// stream, and costs nothing to a client that ignores it.
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// studioKeepaliveInterval is short enough for the default idle timeouts of the
// proxies Manifold runs behind, including the desktop asset proxy.
const studioKeepaliveInterval = 25 * time.Second

func writeEvent(w http.ResponseWriter, flusher http.Flusher, event runtime.Event) bool {
	payload, err := json.Marshal(event)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

// maxAssetJSONBytes caps a base64 upload body. Base64 costs about a third on
// top of the payload, so this is the configured asset cap plus headroom; the
// authoritative limit is enforced by the store while streaming.
const maxAssetJSONBytes = 700 << 20

// handleAssets routes /api/studio/projects/{id}/assets and its sub-paths.
func handleAssets(w http.ResponseWriter, r *http.Request, deps Deps, svc *service.Service, userID int64, projectID, rest string) {
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			list, err := svc.ListAssets(r.Context(), userID, projectID)
			if err != nil {
				writeServiceError(w, deps, err)
				return
			}
			deps.WriteJSON(w, http.StatusOK, map[string]any{"assets": list})
		case http.MethodPost:
			uploadAsset(w, r, deps, svc, userID, projectID)
		default:
			methodNotAllowed(w, deps)
		}
		return
	}

	assetID, tail, _ := strings.Cut(rest, "/")
	switch {
	case tail == "content" && r.Method == http.MethodGet:
		serveAssetContent(w, r, deps, svc, userID, projectID, assetID)
	case tail == "" && r.Method == http.MethodDelete:
		removed, err := svc.DeleteAsset(r.Context(), userID, projectID, assetID)
		if err != nil {
			writeServiceError(w, deps, err)
			return
		}
		if !removed {
			deps.WriteError(w, http.StatusNotFound, errors.New("not found"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case tail == "":
		methodNotAllowed(w, deps)
	default:
		deps.WriteError(w, http.StatusNotFound, errors.New("not found"))
	}
}

// uploadAsset accepts a file as either multipart or base64 JSON.
//
// The JSON path is not a convenience: in the packaged desktop app the webview
// hands requests to the asset server through a custom URL scheme, and WebKit
// forwards only a request's HTTPBody there — so a Blob, FormData or ArrayBuffer
// body arrives empty. Base64 in a JSON body is an ordinary text body and
// survives. See web/agentd-ui/src/lib/audioUpload.ts, which hit this first.
//
// Both paths converge on the same store call, so the size cap, the content
// sniff and the content addressing cannot be bypassed by choosing a route.
func uploadAsset(w http.ResponseWriter, r *http.Request, deps Deps, svc *service.Service, userID int64, projectID string) {
	contentType := r.Header.Get("Content-Type")

	if strings.HasPrefix(contentType, "multipart/form-data") {
		file, header, err := r.FormFile("file")
		if err != nil {
			deps.WriteError(w, http.StatusBadRequest, fmt.Errorf("expected a file part: %w", err))
			return
		}
		defer file.Close()

		ref, err := svc.PutAsset(r.Context(), userID, projectID, header.Filename, file)
		if err != nil {
			writeServiceError(w, deps, err)
			return
		}
		deps.WriteJSON(w, http.StatusCreated, ref)
		return
	}

	var body struct {
		Name string `json:"name"`
		// Data is standard base64 of the file's bytes.
		Data string `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAssetJSONBytes)).Decode(&body); err != nil {
		deps.WriteError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if body.Data == "" {
		deps.WriteError(w, http.StatusBadRequest, errors.New("data is required"))
		return
	}

	// Decoding as a stream rather than into a buffer keeps a large import from
	// holding the whole file in memory twice.
	decoder := base64.NewDecoder(base64.StdEncoding, strings.NewReader(body.Data))
	ref, err := svc.PutAsset(r.Context(), userID, projectID, body.Name, decoder)
	if err != nil {
		writeServiceError(w, deps, err)
		return
	}
	deps.WriteJSON(w, http.StatusCreated, ref)
}

// serveAssetContent streams an asset's bytes with Range support, which is what
// lets a waveform view fetch the part of a long file it is about to draw.
func serveAssetContent(w http.ResponseWriter, r *http.Request, deps Deps, svc *service.Service, userID int64, projectID, assetID string) {
	file, ref, err := svc.OpenAsset(r.Context(), userID, projectID, assetID)
	if err != nil {
		writeServiceError(w, deps, err)
		return
	}
	defer file.Close()

	if ref.MIME != "" {
		w.Header().Set("Content-Type", ref.MIME)
	}
	// Content-addressed bytes never change, so they are safe to cache hard and
	// the hash is a perfect ETag.
	w.Header().Set("ETag", `"`+ref.SHA256+`"`)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")

	// A zero modtime keeps ServeContent from emitting Last-Modified, which
	// would be meaningless for content named by its hash.
	http.ServeContent(w, r, ref.Name, time.Time{}, file)
}
