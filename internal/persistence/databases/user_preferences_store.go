package databases

import (
	"context"
	"sync"
	"time"

	"manifold/internal/persistence"
)

// memUserPreferencesStore is an in-memory implementation for simple deployments.
type memUserPreferencesStore struct {
	mu sync.RWMutex
	m  map[int64]persistence.UserPreferences
}

func (s *memUserPreferencesStore) Init(ctx context.Context) error { return nil }

func (s *memUserPreferencesStore) Get(ctx context.Context, userID int64) (persistence.UserPreferences, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if prefs, ok := s.m[userID]; ok {
		return prefs, nil
	}
	return persistence.UserPreferences{UserID: userID}, nil
}

func (s *memUserPreferencesStore) SetActiveProject(ctx context.Context, userID int64, projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[userID] = persistence.UserPreferences{
		UserID:          userID,
		ActiveProjectID: projectID,
		UpdatedAt:       time.Now(),
	}
	return nil
}
