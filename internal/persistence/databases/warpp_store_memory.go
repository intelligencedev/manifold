package databases

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	persist "manifold/internal/persistence"
)

type memWarppStore struct {
	mu      sync.RWMutex
	records map[int64]map[string]persist.WarppWorkflowRecord
}

func (s *memWarppStore) Init(context.Context) error { return nil }

func (s *memWarppStore) ListWorkflows(_ context.Context, userID int64) ([]persist.WarppWorkflowRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	userRecords := s.records[userID]
	out := make([]persist.WarppWorkflowRecord, 0, len(userRecords))
	for _, record := range userRecords {
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Document.ID) < strings.ToLower(out[j].Document.ID)
	})
	return out, nil
}

func (s *memWarppStore) GetWorkflow(_ context.Context, userID int64, workflowID string) (persist.WarppWorkflowRecord, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if userRecords := s.records[userID]; userRecords != nil {
		record, ok := userRecords[workflowID]
		return record, ok, nil
	}
	return persist.WarppWorkflowRecord{}, false, nil
}

func (s *memWarppStore) UpsertWorkflow(_ context.Context, userID int64, record persist.WarppWorkflowRecord) (persist.WarppWorkflowRecord, bool, error) {
	workflowID := strings.TrimSpace(record.Document.ID)
	if workflowID == "" {
		return persist.WarppWorkflowRecord{}, false, errors.New("workflow id required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.records[userID] == nil {
		s.records[userID] = map[string]persist.WarppWorkflowRecord{}
	}
	now := time.Now().UTC()
	existing, existed := s.records[userID][workflowID]
	if !existed {
		record.CreatedAt = now
	} else {
		record.CreatedAt = existing.CreatedAt
	}
	record.UserID = userID
	record.UpdatedAt = now
	s.records[userID][workflowID] = record
	return record, !existed, nil
}

func (s *memWarppStore) DeleteWorkflow(_ context.Context, userID int64, workflowID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.records[userID] == nil {
		return nil
	}
	delete(s.records[userID], workflowID)
	return nil
}
