package trust

import (
	"context"
	"sync"
	"time"
)

type Budget struct {
	Name       string    `json:"name"`
	Quota      int       `json:"quota"`
	Spent      int       `json:"spent"`
	Unlimited  bool      `json:"unlimited"`
	UpdatedAt  time.Time `json:"updated_at"`
	RefilledAt time.Time `json:"refilled_at"`
}

// Service retains only this process's compatibility records. Desktop startup
// rejects legacy database settings before these routes are registered.
type Service struct {
	mu      sync.RWMutex
	budgets map[string]Budget
}

func NewService() *Service { return &Service{budgets: make(map[string]Budget)} }

func (s *Service) List(context.Context) ([]Budget, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Budget, 0, len(s.budgets))
	for _, budget := range s.budgets {
		out = append(out, budget)
	}
	return out, nil
}

func (s *Service) Get(_ context.Context, name string) (Budget, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	budget, ok := s.budgets[name]
	return budget, ok, nil
}

func (s *Service) Spend(_ context.Context, name string, delta int) (Budget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	budget := s.budgets[name]
	budget.Name = name
	budget.Spent += delta
	budget.UpdatedAt = time.Now().UTC()
	s.budgets[name] = budget
	return budget, nil
}

func (s *Service) Refill(_ context.Context, name string, quota int) (Budget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	budget := s.budgets[name]
	budget.Name = name
	budget.Quota = quota
	budget.Spent = 0
	budget.RefilledAt = time.Now().UTC()
	budget.UpdatedAt = budget.RefilledAt
	s.budgets[name] = budget
	return budget, nil
}
