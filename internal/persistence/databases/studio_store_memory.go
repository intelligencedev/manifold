package databases

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	persist "manifold/internal/persistence"
)

// MemoryStudioStore keeps Studio projects in memory.
//
// It exists so service and handler tests need no database. It runs the same
// conformance suite as the SQLite store, because a fake that drifts from the
// real implementation makes every test that uses it stop being evidence.
type MemoryStudioStore struct {
	mu       sync.RWMutex
	projects map[int64]map[string]persist.StudioProject
	now      func() time.Time
}

// NewMemoryStudioStore returns an empty in-memory store.
func NewMemoryStudioStore() *MemoryStudioStore {
	return &MemoryStudioStore{
		projects: make(map[int64]map[string]persist.StudioProject),
		now:      func() time.Time { return time.Now().UTC() },
	}
}

var _ persist.StudioProjectStore = (*MemoryStudioStore)(nil)

// Init is a no-op; the store is ready on construction.
func (s *MemoryStudioStore) Init(context.Context) error { return nil }

func (s *MemoryStudioStore) ListProjects(_ context.Context, userID int64) ([]persist.StudioProject, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]persist.StudioProject, 0, len(s.projects[userID]))
	for _, project := range s.projects[userID] {
		out = append(out, cloneStudioProject(project))
	}
	// Newest first, with the id as a stable tiebreaker so tests and pagination
	// see a deterministic order.
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].ProjectID < out[j].ProjectID
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func (s *MemoryStudioStore) GetProject(_ context.Context, userID int64, projectID string) (persist.StudioProject, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	project, ok := s.projects[userID][projectID]
	if !ok {
		return persist.StudioProject{}, false, nil
	}
	return cloneStudioProject(project), true, nil
}

func (s *MemoryStudioStore) CreateProject(_ context.Context, userID int64, record persist.StudioProject) (persist.StudioProject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.projects[userID][record.ProjectID]; exists {
		return persist.StudioProject{}, fmt.Errorf("studio: project %q already exists", record.ProjectID)
	}
	now := s.now()
	record.UserID = userID
	record.Version = 1
	record.CreatedAt = now
	record.UpdatedAt = now
	record.Document = cloneRaw(record.Document)

	if s.projects[userID] == nil {
		s.projects[userID] = make(map[string]persist.StudioProject)
	}
	s.projects[userID][record.ProjectID] = record
	return cloneStudioProject(record), nil
}

func (s *MemoryStudioStore) ReplaceProject(_ context.Context, userID int64, record persist.StudioProject, expectedVersion int64) (persist.StudioProject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.projects[userID][record.ProjectID]
	if !ok {
		return persist.StudioProject{}, fmt.Errorf("studio: project %q not found", record.ProjectID)
	}
	if existing.Version != expectedVersion {
		return persist.StudioProject{}, persist.ErrStudioVersionConflict
	}

	existing.Name = record.Name
	existing.ManifoldProjectID = record.ManifoldProjectID
	existing.Document = cloneRaw(record.Document)
	existing.Version++
	existing.UpdatedAt = s.now()

	s.projects[userID][record.ProjectID] = existing
	return cloneStudioProject(existing), nil
}

func (s *MemoryStudioStore) DeleteProject(_ context.Context, userID int64, projectID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.projects[userID][projectID]; !ok {
		return false, nil
	}
	delete(s.projects[userID], projectID)
	return true, nil
}

// cloneStudioProject deep-copies the document so a caller mutating a returned
// record cannot reach into the store's state.
func cloneStudioProject(project persist.StudioProject) persist.StudioProject {
	project.Document = cloneRaw(project.Document)
	return project
}

func cloneRaw(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}
	out := make(json.RawMessage, len(raw))
	copy(out, raw)
	return out
}
