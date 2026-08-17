package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/projects"
	"manifold/internal/studio/gpu"
	"manifold/internal/studio/model"
)

type fakeProjects struct {
	created  []string
	kinds    []string
	failWith error
}

func (f *fakeProjects) CreateProjectKind(_ context.Context, _ int64, name, kind string) (projects.Project, error) {
	if f.failWith != nil {
		return projects.Project{}, f.failWith
	}
	f.created = append(f.created, name)
	f.kinds = append(f.kinds, kind)
	return projects.Project{ID: "manifold-" + name, Name: name, Kind: kind}, nil
}

func newTestService(t *testing.T, opts ...func(*Deps)) (*Service, *databases.MemoryStudioStore, *fakeProjects) {
	t.Helper()

	store := databases.NewMemoryStudioStore()
	require.NoError(t, store.Init(context.Background()))
	fp := &fakeProjects{}

	seq := 0
	deps := Deps{
		Store:    store,
		Projects: fp,
		GPU:      gpu.Unavailable("test"),
		Config:   config.StudioConfig{Enabled: boolPtr(true)},
		Now:      func() time.Time { return time.Unix(0, 0).UTC() },
		// Deterministic regardless of whether the developer has ffmpeg installed.
		LookPath: func(string) (string, error) { return "", errors.New("not found") },
		NewID: func() string {
			seq++
			return "song-" + string(rune('0'+seq))
		},
	}
	for _, opt := range opts {
		opt(&deps)
	}
	return New(deps), store, fp
}

func TestCreateProject(t *testing.T) {
	t.Parallel()

	svc, store, fp := newTestService(t)
	ctx := context.Background()

	created, err := svc.CreateProject(ctx, 1, "My Song")
	require.NoError(t, err)
	require.Equal(t, "My Song", created.Name)
	require.NotEmpty(t, created.ID)
	require.Equal(t, int64(1), created.Version)

	// The owning Manifold project is what gives the song a directory for its
	// assets, so creation must provision one of the right kind.
	require.Equal(t, []string{"My Song"}, fp.created)
	require.Equal(t, []string{projects.ProjectKindStudio}, fp.kinds)
	require.Equal(t, "manifold-My Song", created.ManifoldProjectID)

	stored, ok, err := store.GetProject(ctx, 1, created.ID)
	require.NoError(t, err)
	require.True(t, ok)

	var doc model.Project
	require.NoError(t, json.Unmarshal(stored.Document, &doc))
	require.NoError(t, doc.Validate(), "the stored document must be valid")
	require.Equal(t, created.ID, doc.ID)
	require.Equal(t, "manifold-My Song", doc.ManifoldProjectID)
}

func TestCreateProjectRejectsEmptyName(t *testing.T) {
	t.Parallel()

	svc, _, _ := newTestService(t)
	_, err := svc.CreateProject(context.Background(), 1, "   ")
	require.Error(t, err)
}

// TestCreateProjectPropagatesProjectFailure keeps a song from existing without
// the directory its assets need.
func TestCreateProjectPropagatesProjectFailure(t *testing.T) {
	t.Parallel()

	svc, store, _ := newTestService(t, func(d *Deps) {
		d.Projects = &fakeProjects{failWith: context.DeadlineExceeded}
	})

	_, err := svc.CreateProject(context.Background(), 1, "Song")
	require.Error(t, err)

	list, err := store.ListProjects(context.Background(), 1)
	require.NoError(t, err)
	require.Empty(t, list, "no studio row may survive a failed project provision")
}

func TestGetAndListProjects(t *testing.T) {
	t.Parallel()

	svc, _, _ := newTestService(t)
	ctx := context.Background()

	a, err := svc.CreateProject(ctx, 1, "A")
	require.NoError(t, err)
	_, err = svc.CreateProject(ctx, 2, "Other user")
	require.NoError(t, err)

	got, ok, err := svc.GetProject(ctx, 1, a.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "A", got.Name)

	_, ok, err = svc.GetProject(ctx, 2, a.ID)
	require.NoError(t, err)
	require.False(t, ok, "projects must not leak across users")

	list, err := svc.ListProjects(ctx, 1)
	require.NoError(t, err)
	require.Len(t, list, 1)
}

func TestReplaceProject(t *testing.T) {
	t.Parallel()

	svc, _, _ := newTestService(t)
	ctx := context.Background()

	created, err := svc.CreateProject(ctx, 1, "Song")
	require.NoError(t, err)

	doc := model.NewProject(created.ID, "Renamed")
	doc.ManifoldProjectID = created.ManifoldProjectID

	updated, err := svc.ReplaceProject(ctx, 1, created.ID, doc, created.Version)
	require.NoError(t, err)
	require.Equal(t, created.Version+1, updated.Version)
	require.Equal(t, "Renamed", updated.Name)
}

func TestReplaceProjectRejectsInvalidDocument(t *testing.T) {
	t.Parallel()

	svc, _, _ := newTestService(t)
	ctx := context.Background()

	created, err := svc.CreateProject(ctx, 1, "Song")
	require.NoError(t, err)

	bad := model.NewProject(created.ID, "Bad")
	bad.Settings.SampleRate = 1234

	_, err = svc.ReplaceProject(ctx, 1, created.ID, bad, created.Version)
	require.Error(t, err)
	require.Contains(t, err.Error(), "sample_rate")
}

// TestReplaceProjectRejectsIDMismatch stops a client from renaming a project's
// identity out from under its stored row.
func TestReplaceProjectRejectsIDMismatch(t *testing.T) {
	t.Parallel()

	svc, _, _ := newTestService(t)
	ctx := context.Background()

	created, err := svc.CreateProject(ctx, 1, "Song")
	require.NoError(t, err)

	doc := model.NewProject("different-id", "Song")
	_, err = svc.ReplaceProject(ctx, 1, created.ID, doc, created.Version)
	require.Error(t, err)
	require.Contains(t, err.Error(), "id")
}

func TestReplaceProjectVersionConflict(t *testing.T) {
	t.Parallel()

	svc, _, _ := newTestService(t)
	ctx := context.Background()

	created, err := svc.CreateProject(ctx, 1, "Song")
	require.NoError(t, err)

	doc := model.NewProject(created.ID, "First")
	_, err = svc.ReplaceProject(ctx, 1, created.ID, doc, created.Version)
	require.NoError(t, err)

	doc.Name = "Second"
	_, err = svc.ReplaceProject(ctx, 1, created.ID, doc, created.Version)
	require.ErrorIs(t, err, persist.ErrStudioVersionConflict)
}

func TestDeleteProject(t *testing.T) {
	t.Parallel()

	svc, _, _ := newTestService(t)
	ctx := context.Background()

	created, err := svc.CreateProject(ctx, 1, "Song")
	require.NoError(t, err)

	deleted, err := svc.DeleteProject(ctx, 1, created.ID)
	require.NoError(t, err)
	require.True(t, deleted)

	deleted, err = svc.DeleteProject(ctx, 1, created.ID)
	require.NoError(t, err)
	require.False(t, deleted)
}

func TestStatus(t *testing.T) {
	t.Parallel()

	svc, _, _ := newTestService(t, func(d *Deps) {
		d.Config = config.StudioConfig{
			Enabled: boolPtr(true),
			Export:  config.StudioExportConfig{DefaultFormat: "flac"},
		}
	})

	status := svc.Status(context.Background())
	require.True(t, status.Enabled)
	require.Equal(t, "flac", status.DefaultExportFormat)
	require.False(t, status.GPU.Available)
	require.Equal(t, "test", status.GPU.Reason)
	// ffmpeg is absent in the test config, so the lossy formats must be
	// reported unavailable rather than failing later at export time.
	require.False(t, status.FFmpegAvailable)
}

func TestServiceNilSafety(t *testing.T) {
	t.Parallel()

	var svc *Service
	_, err := svc.ListProjects(context.Background(), 1)
	require.Error(t, err, "a nil service must report unavailability, not panic")
}

// boolPtr is a local helper for the pointer-valued Enabled field, which exists
// so an unset value can be told apart from an explicit false.
func boolPtr(v bool) *bool { return &v }
