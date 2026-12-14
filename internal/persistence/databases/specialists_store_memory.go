package databases

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"manifold/internal/persistence"
)

type memSpecStore struct {
	mu sync.RWMutex
	m  map[int64]map[string]persistence.Specialist
}

func (s *memSpecStore) Init(ctx context.Context) error { return nil }

func (s *memSpecStore) List(ctx context.Context, userID int64) ([]persistence.Specialist, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	userMap := s.m[userID]
	if userMap == nil {
		return []persistence.Specialist{}, nil
	}
	out := make([]persistence.Specialist, 0, len(userMap))
	for _, v := range userMap {
		out = append(out, copySpecialist(v))
	}
	slices.SortFunc(out, func(a, b persistence.Specialist) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
	})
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
	s.mu.RLock()
	defer s.mu.RUnlock()
	if userMap := s.m[userID]; userMap != nil {
		v, ok := userMap[name]
		return copySpecialist(v), ok, nil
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(sp.Name) == "" {
		return persistence.Specialist{}, errors.New("name required")
	}
	if s.m[userID] == nil {
		s.m[userID] = map[string]persistence.Specialist{}
	}
	sp = preserveExistingSpecialistSecrets(s.m[userID][sp.Name], copySpecialist(sp))
	sp.UserID = userID
	s.m[userID][sp.Name] = sp
	return copySpecialist(sp), nil
}

func (s *memSpecStore) Delete(ctx context.Context, userID int64, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[userID] == nil {
		return nil
	}
	delete(s.m[userID], name)
	return nil
}

func (s *memSpecStore) SetPaused(ctx context.Context, userID int64, name string, id int64, paused bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	sp, ok := s.m[userID][name]
	if !ok || sp.ID != id {
		return false, nil
	}
	sp.Paused = paused
	s.m[userID][name] = sp
	return true, nil
}

// A caller can edit a specialist in a form or prepare it for a run. Do not
// share mutable permissions, credentials or harness settings with the store.
func copySpecialist(sp persistence.Specialist) persistence.Specialist {
	if sp.AutoDiscover != nil {
		sp.AutoDiscover = new(*sp.AutoDiscover)
	}
	if sp.RequestInfoEnabled != nil {
		sp.RequestInfoEnabled = new(*sp.RequestInfoEnabled)
	}
	sp.AllowTools = slices.Clone(sp.AllowTools)
	sp.Teams = slices.Clone(sp.Teams)
	sp.ExtraHeaders = maps.Clone(sp.ExtraHeaders)
	sp.ExtraParams = maps.Clone(sp.ExtraParams)
	for k, v := range sp.ExtraParams {
		sp.ExtraParams[k] = copyParameter(v)
	}
	if sp.Harness != nil {
		h := *sp.Harness
		h.TerminalTools = slices.Clone(h.TerminalTools)
		h.RequiredSteps = slices.Clone(h.RequiredSteps)
		h.Compact.PhaseThresholds = slices.Clone(h.Compact.PhaseThresholds)
		h.ToolPrerequisites = maps.Clone(h.ToolPrerequisites)
		for tool, seq := range h.ToolPrerequisites {
			h.ToolPrerequisites[tool] = slices.Clone(seq)
		}
		sp.Harness = &h
	}
	return sp
}

// Parameters are JSON trees. Typed string collections can also come from defaults.
func copyParameter(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := maps.Clone(v)
		for k, x := range v {
			out[k] = copyParameter(x)
		}
		return out
	case []any:
		out := slices.Clone(v)
		for i, x := range v {
			out[i] = copyParameter(x)
		}
		return out
	case map[string]string:
		return maps.Clone(v)
	case []string:
		return slices.Clone(v)
	default:
		return v
	}
}
