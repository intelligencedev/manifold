// Package service holds Studio's application logic, independent of transport.
//
// It follows the WARPP layering: this package owns behavior and is given its
// collaborators as callbacks and interfaces, agentd/studioapi owns HTTP, and
// agentd wires the two together. That keeps the logic testable without a server
// and the handlers testable without a database.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"manifold/internal/commandexec"
	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/projects"
	"manifold/internal/studio/assets"
	"manifold/internal/studio/gpu"
	"manifold/internal/studio/model"
	"manifold/internal/studio/ops"
	"manifold/internal/studio/runtime"
)

// ErrUnavailable reports that Studio is not wired up. Handlers translate it to
// 503 rather than 500: it means misconfiguration, not a bug in the request.
var ErrUnavailable = errors.New("studio: service unavailable")

// projectCreator is the slice of the projects service Studio needs. Narrowing
// it keeps the service tests free of a filesystem.
type projectCreator interface {
	CreateProjectKind(ctx context.Context, userID int64, name, kind string) (projects.Project, error)
}

// Deps are the collaborators the service requires.
type Deps struct {
	Store    persist.StudioProjectStore
	Projects projectCreator
	// GPU reports host GPU availability. Never nil in production; use
	// gpu.Unavailable in tests.
	GPU    gpu.Provider
	Config config.StudioConfig
	// Assets stores the files a song refers to. May be nil, in which case the
	// asset endpoints report unavailable rather than panicking.
	AssetStore persist.StudioAssetStore
	AssetFiles *assets.Store
	// Events fans applied operations out to connected clients. It may be nil,
	// in which case writes simply produce no live notifications.
	Events *runtime.Runtime
	Now    func() time.Time
	NewID  func() string
	// LookPath resolves an executable, defaulting to commandexec.LookPath.
	// That resolver, not os/exec.LookPath, is the correct default: ffmpeg is
	// run through commandexec, so the probe must search the same PATH the
	// sandbox will. Injected so Status is deterministic in tests regardless of
	// what is installed on the machine running them.
	LookPath func(string) (string, error)
}

// Service implements Studio's project operations.
type Service struct {
	deps Deps
}

// New returns a Service, filling in defaults for the optional dependencies.
func New(deps Deps) *Service {
	if deps.Now == nil {
		deps.Now = func() time.Time { return time.Now().UTC() }
	}
	if deps.NewID == nil {
		deps.NewID = uuid.NewString
	}
	if deps.GPU == nil {
		deps.GPU = gpu.Unavailable("gpu provider not configured")
	}
	if deps.LookPath == nil {
		deps.LookPath = commandexec.LookPath
	}
	return &Service{deps: deps}
}

// ProjectSummary is the listing shape: identity and bookkeeping without the
// document, so a project browser does not transfer every song in full.
type ProjectSummary struct {
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	ManifoldProjectID string    `json:"manifold_project_id"`
	Version           int64     `json:"version"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// ProjectDetail is a summary plus the document.
//
// The summary fields are repeated rather than embedded. agentd's writeJSON runs
// every response through observability.RedactValue, whose struct walk does not
// promote anonymous embedded fields: it would emit them nested under a
// "ProjectSummary" key instead of inlining them, changing the wire contract the
// TypeScript client depends on.
type ProjectDetail struct {
	ID                string        `json:"id"`
	Name              string        `json:"name"`
	ManifoldProjectID string        `json:"manifold_project_id"`
	Version           int64         `json:"version"`
	CreatedAt         time.Time     `json:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at"`
	Document          model.Project `json:"document"`
}

// Status reports what Studio can currently do. The UI uses it to hide features
// that are unavailable rather than letting them fail at the point of use.
type Status struct {
	Enabled              bool     `json:"enabled"`
	DefaultExportFormat  string   `json:"default_export_format"`
	ExportFormats        []string `json:"export_formats"`
	FFmpegAvailable      bool     `json:"ffmpeg_available"`
	CrossOriginIsolation bool     `json:"cross_origin_isolation"`
	MaxAssetBytes        int64    `json:"max_asset_bytes"`
	UploadChunkBytes     int64    `json:"upload_chunk_bytes"`
	GPU                  gpu.Info `json:"gpu"`
}

func (s *Service) ready() error {
	if s == nil || s.deps.Store == nil {
		return ErrUnavailable
	}
	return nil
}

// Status describes current capabilities.
func (s *Service) Status(context.Context) Status {
	if s == nil {
		return Status{}
	}
	cfg := s.deps.Config

	// Lossy formats need ffmpeg. Probing here means the UI can disable them up
	// front instead of surfacing a failure after a long render.
	// A configured path is still probed rather than trusted: reporting a stale
	// or mistyped ffmpegPath as available is exactly the failure the probe
	// exists to prevent, surfacing only after a long render.
	ffmpeg := strings.TrimSpace(cfg.Export.FFmpegPath)
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	_, err := s.deps.LookPath(ffmpeg)
	available := err == nil

	formats := []string{"wav", "flac"}
	if available {
		formats = append(formats, "mp3", "aac", "ogg")
	}

	return Status{
		// Enabled means "configured on AND actually usable". Reporting a
		// config flag alone would tell a client Studio is available when the
		// store is unwired, which it would only discover on first use.
		Enabled:              cfg.IsEnabled() && s.deps.Store != nil,
		DefaultExportFormat:  cfg.Export.DefaultFormat,
		ExportFormats:        formats,
		FFmpegAvailable:      available,
		CrossOriginIsolation: cfg.CrossOriginIsolation,
		MaxAssetBytes:        cfg.Assets.MaxBytes,
		UploadChunkBytes:     cfg.Assets.UploadChunkBytes,
		GPU:                  s.deps.GPU.Info(),
	}
}

// ListProjects returns the caller's songs, newest first.
func (s *Service) ListProjects(ctx context.Context, userID int64) ([]ProjectSummary, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	records, err := s.deps.Store.ListProjects(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]ProjectSummary, 0, len(records))
	for _, record := range records {
		out = append(out, summaryOf(record))
	}
	return out, nil
}

// GetProject returns one song including its document.
func (s *Service) GetProject(ctx context.Context, userID int64, projectID string) (ProjectDetail, bool, error) {
	if err := s.ready(); err != nil {
		return ProjectDetail{}, false, err
	}
	record, ok, err := s.deps.Store.GetProject(ctx, userID, projectID)
	if err != nil || !ok {
		return ProjectDetail{}, ok, err
	}

	var doc model.Project
	if err := json.Unmarshal(record.Document, &doc); err != nil {
		// The row exists but its document is unreadable. Report it rather than
		// returning a zero-valued song that the client would treat as real.
		return ProjectDetail{}, true, fmt.Errorf("studio: decode project %q: %w", projectID, err)
	}
	summary := summaryOf(record)
	return ProjectDetail{
		ID:                summary.ID,
		Name:              summary.Name,
		ManifoldProjectID: summary.ManifoldProjectID,
		Version:           summary.Version,
		CreatedAt:         summary.CreatedAt,
		UpdatedAt:         summary.UpdatedAt,
		Document:          doc,
	}, true, nil
}

// CreateProject provisions a song: a Manifold project of kind studio to own its
// files, and a stored document.
func (s *Service) CreateProject(ctx context.Context, userID int64, name string) (ProjectSummary, error) {
	if err := s.ready(); err != nil {
		return ProjectSummary{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return ProjectSummary{}, fmt.Errorf("studio: project name is required")
	}
	if s.deps.Projects == nil {
		return ProjectSummary{}, ErrUnavailable
	}

	// Provision the owning project first. If this fails there is no studio row
	// to clean up, which is why it comes before the store write.
	owner, err := s.deps.Projects.CreateProjectKind(ctx, userID, name, projects.ProjectKindStudio)
	if err != nil {
		return ProjectSummary{}, fmt.Errorf("studio: create owning project: %w", err)
	}

	id := s.deps.NewID()
	doc := model.ApplyDefaultTemplate(model.NewProject(id, name))
	doc.ManifoldProjectID = owner.ID
	if err := doc.Validate(); err != nil {
		return ProjectSummary{}, fmt.Errorf("studio: new project invalid: %w", err)
	}

	encoded, err := json.Marshal(doc)
	if err != nil {
		return ProjectSummary{}, err
	}

	record, err := s.deps.Store.CreateProject(ctx, userID, persist.StudioProject{
		ProjectID:         id,
		Name:              name,
		ManifoldProjectID: owner.ID,
		Document:          encoded,
	})
	if err != nil {
		return ProjectSummary{}, err
	}
	return summaryOf(record), nil
}

// ReplaceProject stores a whole document. expectedVersion must match the stored
// version; a mismatch returns persist.ErrStudioVersionConflict so the caller can
// refetch and replay.
//
// Phase 1 adds the operation-based path, which is how the UI and agents will
// mutate a song. Whole-document replacement remains for import, save-as and
// templates.
func (s *Service) ReplaceProject(ctx context.Context, userID int64, projectID string, doc model.Project, expectedVersion int64) (ProjectSummary, error) {
	if err := s.ready(); err != nil {
		return ProjectSummary{}, err
	}
	if doc.ID != projectID {
		return ProjectSummary{}, fmt.Errorf("studio: document id %q does not match project id %q", doc.ID, projectID)
	}
	if err := doc.Validate(); err != nil {
		return ProjectSummary{}, err
	}

	encoded, err := json.Marshal(doc)
	if err != nil {
		return ProjectSummary{}, err
	}

	record, err := s.deps.Store.ReplaceProject(ctx, userID, persist.StudioProject{
		ProjectID:         projectID,
		Name:              doc.Name,
		ManifoldProjectID: doc.ManifoldProjectID,
		Document:          encoded,
	}, expectedVersion)
	if err != nil {
		return ProjectSummary{}, err
	}
	return summaryOf(record), nil
}

// ErrProjectNotFound reports an operation against a song that does not exist.
var ErrProjectNotFound = errors.New("studio: project not found")

// ErrInvalidOps reports a batch the reducer refused. It is a client error: the
// transport maps it to 422 with the reason intact so an agent can correct
// itself rather than retrying the same rejected edit.
var ErrInvalidOps = errors.New("studio: invalid operations")

// ApplyOps applies an operation batch to a stored song and persists the result.
//
// This is the write path every editor uses. It is expressed as
// read-apply-write under the store's optimistic version check rather than a
// full-document PUT, so two clients editing different parts of one song do not
// overwrite each other: the second write fails the version check and the client
// refetches and replays its pending operations.
//
// The returned inverse is what the caller pushes onto its undo stack, and what
// a future SSE fan-out will send to other clients so their histories stay
// meaningful.
func (s *Service) ApplyOps(ctx context.Context, userID int64, projectID string, batch []ops.Op, expectedVersion int64, origin string) (ProjectSummary, []ops.Op, error) {
	if err := s.ready(); err != nil {
		return ProjectSummary{}, nil, err
	}
	if len(batch) == 0 {
		return ProjectSummary{}, nil, fmt.Errorf("studio: no operations to apply")
	}

	record, found, err := s.deps.Store.GetProject(ctx, userID, projectID)
	if err != nil {
		return ProjectSummary{}, nil, err
	}
	if !found {
		return ProjectSummary{}, nil, ErrProjectNotFound
	}

	var doc model.Project
	if err := json.Unmarshal(record.Document, &doc); err != nil {
		return ProjectSummary{}, nil, fmt.Errorf("studio: decode stored document: %w", err)
	}

	next, inverse, err := ops.Apply(doc, batch...)
	if err != nil {
		// An operation the reducer refused is the caller's problem, not a
		// server fault; the transport maps this to 422 with the reason intact
		// so an agent can correct itself.
		return ProjectSummary{}, nil, fmt.Errorf("%w: %s", ErrInvalidOps, err)
	}

	encoded, err := json.Marshal(next)
	if err != nil {
		return ProjectSummary{}, nil, err
	}

	saved, err := s.deps.Store.ReplaceProject(ctx, userID, persist.StudioProject{
		ProjectID:         projectID,
		Name:              next.Name,
		ManifoldProjectID: next.ManifoldProjectID,
		Document:          encoded,
	}, expectedVersion)
	if err != nil {
		return ProjectSummary{}, nil, err
	}

	// Publish only after the write succeeds. Announcing an edit that failed to
	// persist would leave every other client holding a document the server does
	// not have.
	s.deps.Events.Publish(runtime.Scope(userID, projectID), runtime.Event{
		Type:    runtime.EventOpApplied,
		Version: saved.Version,
		Ops:     batch,
		Origin:  origin,
	})

	return summaryOf(saved), inverse, nil
}

// DeleteProject removes the song row. It reports whether a row was removed.
//
// The owning Manifold project is deliberately left in place: it may hold
// recordings and imported audio the user still wants, and Manifold's project
// model has no undo. Phase 1 revisits this once assets have refcounts.
func (s *Service) DeleteProject(ctx context.Context, userID int64, projectID string) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	return s.deps.Store.DeleteProject(ctx, userID, projectID)
}

func summaryOf(record persist.StudioProject) ProjectSummary {
	return ProjectSummary{
		ID:                record.ProjectID,
		Name:              record.Name,
		ManifoldProjectID: record.ManifoldProjectID,
		Version:           record.Version,
		CreatedAt:         record.CreatedAt,
		UpdatedAt:         record.UpdatedAt,
	}
}

// SubscribeProject attaches to a song's live event stream. The returned
// function detaches and must be called.
//
// The first event is a snapshot carrying the current version, so a client
// learns on connect whether the document it holds is still current without
// making a second request.
func (s *Service) SubscribeProject(ctx context.Context, userID int64, projectID string) (<-chan runtime.Event, func(), error) {
	if err := s.ready(); err != nil {
		return nil, nil, err
	}
	// Confirm the song exists and belongs to this user before attaching, so an
	// unauthorized or mistyped id fails immediately rather than hanging on a
	// stream that will never produce anything.
	if _, _, err := s.CurrentVersionAndExistence(ctx, userID, projectID); err != nil {
		return nil, nil, err
	}

	ch, cancel := s.deps.Events.Subscribe(runtime.Scope(userID, projectID))
	return ch, cancel, nil
}

// CurrentVersion reports the stored version of a song, for the snapshot event.
func (s *Service) CurrentVersion(ctx context.Context, userID int64, projectID string) (int64, error) {
	version, _, err := s.CurrentVersionAndExistence(ctx, userID, projectID)
	return version, err
}

// CurrentVersionAndExistence reports a song's version, returning
// ErrProjectNotFound when it does not exist or belongs to another user.
func (s *Service) CurrentVersionAndExistence(ctx context.Context, userID int64, projectID string) (int64, bool, error) {
	if err := s.ready(); err != nil {
		return 0, false, err
	}
	record, found, err := s.deps.Store.GetProject(ctx, userID, projectID)
	if err != nil {
		return 0, false, err
	}
	if !found {
		return 0, false, ErrProjectNotFound
	}
	return record.Version, true, nil
}

// --- assets ------------------------------------------------------------------

// ErrAssetsUnavailable reports that asset storage is not wired.
var ErrAssetsUnavailable = errors.New("studio: asset storage unavailable")

// AssetRef is an asset as the API returns it.
type AssetRef struct {
	ID         string          `json:"id"`
	SHA256     string          `json:"sha256"`
	Kind       string          `json:"kind"`
	MIME       string          `json:"mime,omitempty"`
	Name       string          `json:"name,omitempty"`
	Bytes      int64           `json:"bytes"`
	DurationMS int             `json:"duration_ms,omitempty"`
	SampleRate int             `json:"sample_rate,omitempty"`
	Channels   int             `json:"channels,omitempty"`
	Provenance json.RawMessage `json:"provenance,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	// Deduplicated reports that identical content was already stored, so the
	// caller can say "already imported" rather than showing a second copy.
	Deduplicated bool `json:"deduplicated,omitempty"`
}

func assetRefOf(row persist.StudioAsset) AssetRef {
	return AssetRef{
		ID: row.ID, SHA256: row.SHA256, Kind: row.Kind, MIME: row.MIME,
		Name: row.Name, Bytes: row.Bytes, DurationMS: row.DurationMS,
		SampleRate: row.SampleRate, Channels: row.Channels,
		Provenance: row.Provenance, CreatedAt: row.CreatedAt,
	}
}

func (s *Service) assetsReady() error {
	if err := s.ready(); err != nil {
		return err
	}
	if s.deps.AssetStore == nil || s.deps.AssetFiles == nil {
		return ErrAssetsUnavailable
	}
	return nil
}

// PutAsset stores a file and records it against a song.
//
// Identical content already stored returns the existing asset rather than a
// second row: the same drum sample arrives from several directions, and a
// library full of duplicates is worse than one that says "already imported".
func (s *Service) PutAsset(ctx context.Context, userID int64, projectID, name string, r io.Reader) (AssetRef, error) {
	if err := s.assetsReady(); err != nil {
		return AssetRef{}, err
	}
	record, found, err := s.deps.Store.GetProject(ctx, userID, projectID)
	if err != nil {
		return AssetRef{}, err
	}
	if !found {
		return AssetRef{}, ErrProjectNotFound
	}

	// Files live under the owning Manifold project, so they inherit its
	// sandbox and travel with it.
	stored, err := s.deps.AssetFiles.Put(ctx, userID, record.ManifoldProjectID, r)
	if err != nil {
		return AssetRef{}, err
	}

	if existing, found, err := s.deps.AssetStore.GetAssetBySHA(ctx, userID, projectID, stored.SHA256); err != nil {
		return AssetRef{}, err
	} else if found {
		ref := assetRefOf(existing)
		ref.Deduplicated = true
		return ref, nil
	}

	row, err := s.deps.AssetStore.CreateAsset(ctx, persist.StudioAsset{
		ID:         s.deps.NewID(),
		UserID:     userID,
		ProjectID:  projectID,
		SHA256:     stored.SHA256,
		Extension:  stored.Probe.Extension,
		Kind:       string(stored.Probe.Kind),
		MIME:       stored.Probe.MIME,
		Name:       name,
		Bytes:      stored.Bytes,
		DurationMS: stored.Probe.DurationMS,
		SampleRate: stored.Probe.SampleRate,
		Channels:   stored.Probe.Channels,
		CreatedAt:  s.deps.Now(),
	})
	if err != nil {
		return AssetRef{}, err
	}
	return assetRefOf(row), nil
}

// ListAssets returns the assets belonging to a song.
func (s *Service) ListAssets(ctx context.Context, userID int64, projectID string) ([]AssetRef, error) {
	if err := s.assetsReady(); err != nil {
		return nil, err
	}
	rows, err := s.deps.AssetStore.ListAssets(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]AssetRef, 0, len(rows))
	for _, row := range rows {
		out = append(out, assetRefOf(row))
	}
	return out, nil
}

// OpenAsset returns a readable handle for serving an asset's bytes.
func (s *Service) OpenAsset(ctx context.Context, userID int64, projectID, assetID string) (*os.File, AssetRef, error) {
	if err := s.assetsReady(); err != nil {
		return nil, AssetRef{}, err
	}
	row, found, err := s.deps.AssetStore.GetAsset(ctx, userID, projectID, assetID)
	if err != nil {
		return nil, AssetRef{}, err
	}
	if !found {
		return nil, AssetRef{}, ErrAssetNotFound
	}
	record, found, err := s.deps.Store.GetProject(ctx, userID, projectID)
	if err != nil {
		return nil, AssetRef{}, err
	}
	if !found {
		return nil, AssetRef{}, ErrProjectNotFound
	}

	file, _, err := s.deps.AssetFiles.Open(ctx, userID, record.ManifoldProjectID, row.SHA256, row.Extension)
	if err != nil {
		return nil, AssetRef{}, err
	}
	return file, assetRefOf(row), nil
}

// ErrAssetNotFound reports an operation against an asset that does not exist.
var ErrAssetNotFound = errors.New("studio: asset not found")

// DeleteAsset removes an asset row, and its file once nothing references the
// content any more.
//
// The row goes first: an orphaned file wastes space, while a row pointing at a
// missing file breaks playback. Content is shared by hash, so the file survives
// until the last row referencing it is gone.
func (s *Service) DeleteAsset(ctx context.Context, userID int64, projectID, assetID string) (bool, error) {
	if err := s.assetsReady(); err != nil {
		return false, err
	}
	row, found, err := s.deps.AssetStore.DeleteAsset(ctx, userID, projectID, assetID)
	if err != nil || !found {
		return false, err
	}

	remaining, err := s.deps.AssetStore.CountAssetsBySHA(ctx, userID, projectID, row.SHA256)
	if err != nil {
		return true, err
	}
	if remaining > 0 {
		return true, nil
	}

	record, found, err := s.deps.Store.GetProject(ctx, userID, projectID)
	if err != nil || !found {
		return true, err
	}
	return true, s.deps.AssetFiles.Remove(ctx, userID, record.ManifoldProjectID, row.SHA256, row.Extension)
}
