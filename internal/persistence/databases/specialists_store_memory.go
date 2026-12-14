package databases

import (
	"context"
	"errors"
	"strings"

	"manifold/internal/persistence"
)

type memSpecStore struct {
	m map[int64]map[string]persistence.Specialist
}

func (s *memSpecStore) Init(ctx context.Context) error { return nil }

func (s *memSpecStore) List(ctx context.Context, userID int64) ([]persistence.Specialist, error) {
	userMap := s.m[userID]
	if userMap == nil {
		return []persistence.Specialist{}, nil
	}
	out := make([]persistence.Specialist, 0, len(userMap))
	for _, v := range userMap {
		out = append(out, v)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && strings.ToLower(out[j].Name) < strings.ToLower(out[j-1].Name); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

func (s *memSpecStore) ListForDisplay(ctx context.Context, userID int64) ([]persistence.Specialist, error) {
	list, err := s.List(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i] = specialistForDisplay(nil, list[i])
	}
	return list, nil
}

func (s *memSpecStore) GetByName(ctx context.Context, userID int64, name string) (persistence.Specialist, bool, error) {
	if userMap := s.m[userID]; userMap != nil {
		v, ok := userMap[name]
		return v, ok, nil
	}
	return persistence.Specialist{}, false, nil
}

func (s *memSpecStore) GetForDisplay(ctx context.Context, userID int64, name string) (persistence.Specialist, bool, error) {
	sp, ok, err := s.GetByName(ctx, userID, name)
	if err != nil || !ok {
		return sp, ok, err
	}
	return specialistForDisplay(nil, sp), true, nil
}

func (s *memSpecStore) Upsert(ctx context.Context, userID int64, sp persistence.Specialist) (persistence.Specialist, error) {
	if strings.TrimSpace(sp.Name) == "" {
		return persistence.Specialist{}, errors.New("name required")
	}
	if s.m[userID] == nil {
		s.m[userID] = map[string]persistence.Specialist{}
	}
	if existing, ok := s.m[userID][sp.Name]; ok {
		sp = preserveExistingSpecialistSecrets(existing, sp)
	}
	sp.UserID = userID
	s.m[userID][sp.Name] = sp
	return sp, nil
}

func (s *memSpecStore) Delete(ctx context.Context, userID int64, name string) error {
	if s.m[userID] == nil {
		return nil
	}
	delete(s.m[userID], name)
	return nil
}
