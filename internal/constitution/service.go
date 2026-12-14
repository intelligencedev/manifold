package constitution

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ErrVersionNotFound = errors.New("constitution version not found")

type Version struct {
	ID        string    `json:"id"`
	Version   int       `json:"version"`
	Body      string    `json:"body"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
	CreatedBy int64     `json:"created_by"`
}

// Service retains only this process's compatibility records. Desktop startup
// rejects legacy database settings before these routes are registered.
type Service struct {
	mu       sync.RWMutex
	versions []Version
}

func NewService() *Service { return &Service{} }

func (s *Service) List(context.Context) ([]Version, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Version(nil), s.versions...), nil
}
func (s *Service) Create(_ context.Context, body string, createdBy int64) (Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := Version{ID: uuid.NewString(), Version: len(s.versions) + 1, Body: body, CreatedBy: createdBy, CreatedAt: time.Now().UTC()}
	s.versions = append(s.versions, v)
	return v, nil
}
func (s *Service) Activate(_ context.Context, id string) (Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := slices.IndexFunc(s.versions, func(v Version) bool { return v.ID == id })
	if index < 0 {
		return Version{}, ErrVersionNotFound
	}
	for i := range s.versions {
		s.versions[i].Active = i == index
	}
	return s.versions[index], nil
}
func (s *Service) GetActive(_ context.Context) (Version, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, v := range s.versions {
		if v.Active {
			return v, true, nil
		}
	}
	return Version{}, false, nil
}
