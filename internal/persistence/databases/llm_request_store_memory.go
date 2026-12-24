package databases

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"manifold/internal/persistence"
)

func NewMemoryLLMRequestStore(chat persistence.ChatStore) persistence.LLMRequestStore {
	return &memLLMRequestStore{chat: chat, records: map[string]persistence.LLMRequest{}}
}

type memLLMRequestStore struct {
	mu      sync.RWMutex
	chat    persistence.ChatStore
	records map[string]persistence.LLMRequest
}

func (s *memLLMRequestStore) Init(context.Context) error { return nil }

func (s *memLLMRequestStore) AppendLLMRequest(_ context.Context, req persistence.LLMRequest) error {
	if strings.TrimSpace(req.SessionID) == "" {
		return persistence.ErrNotFound
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = uuid.NewString()
	}
	req.ID = id
	if req.CreatedAt.IsZero() {
		req.CreatedAt = time.Now().UTC()
	}
	if req.Payload == nil {
		req.Payload = []byte("{}")
	}
	s.mu.Lock()
	s.records[id] = cloneLLMRequest(req)
	s.mu.Unlock()
	return nil
}

func (s *memLLMRequestStore) ListLLMRequestsForMessage(ctx context.Context, userID *int64, sessionID string, messageID string) ([]persistence.LLMRequest, error) {
	if s.chat != nil {
		if _, err := s.chat.GetSession(ctx, userID, sessionID); err != nil {
			return nil, err
		}
	}
	s.mu.RLock()
	out := s.listLLMRequestsLocked(sessionID, func(req persistence.LLMRequest) bool {
		return req.MessageID == messageID
	})
	s.mu.RUnlock()
	sortLLMRequestsByCreatedAt(out)
	if len(out) > 0 {
		return out, nil
	}
	parentUserMessageID, ok, err := parentUserMessageIDForAssistantMessage(ctx, s.chat, userID, sessionID, messageID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return out, nil
	}
	s.mu.RLock()
	out = s.listLLMRequestsLocked(sessionID, func(req persistence.LLMRequest) bool {
		return strings.TrimSpace(req.MessageID) == "" && req.ParentUserMessageID == parentUserMessageID
	})
	s.mu.RUnlock()
	sortLLMRequestsByCreatedAt(out)
	return out, nil
}

func (s *memLLMRequestStore) listLLMRequestsLocked(sessionID string, match func(persistence.LLMRequest) bool) []persistence.LLMRequest {
	out := []persistence.LLMRequest{}
	for _, req := range s.records {
		if req.SessionID == sessionID && match(req) {
			out = append(out, cloneLLMRequest(req))
		}
	}
	return out
}

func (s *memLLMRequestStore) GetLLMRequest(ctx context.Context, userID *int64, id string) (persistence.LLMRequest, error) {
	s.mu.RLock()
	req, ok := s.records[id]
	s.mu.RUnlock()
	if !ok {
		return persistence.LLMRequest{}, persistence.ErrNotFound
	}
	if s.chat != nil {
		if _, err := s.chat.GetSession(ctx, userID, req.SessionID); err != nil {
			return persistence.LLMRequest{}, err
		}
	}
	return cloneLLMRequest(req), nil
}

func (s *memLLMRequestStore) DeleteSessionLLMRequests(ctx context.Context, userID *int64, sessionID string) error {
	if s.chat != nil {
		if _, err := s.chat.GetSession(ctx, userID, sessionID); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, req := range s.records {
		if req.SessionID == sessionID {
			delete(s.records, id)
		}
	}
	return nil
}

func cloneLLMRequest(req persistence.LLMRequest) persistence.LLMRequest {
	clone := req
	clone.UserID = cloneInt64Ptr(req.UserID)
	if req.Payload != nil {
		clone.Payload = append([]byte(nil), req.Payload...)
	}
	return clone
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	out := *v
	return &out
}

func (s *memLLMRequestStore) SummarizePageRequests(ctx context.Context, userID *int64, sessionID string, page []persistence.ChatMessage) (map[string]persistence.RequestSummary, error) {
	parents, err := pageRequestParents(ctx, s.chat, userID, sessionID, page)
	if err != nil || len(parents) == 0 {
		return nil, err
	}
	counts := make(map[string]persistence.RequestSummary)
	first := make(map[string]persistence.LLMRequest)
	legacy := make(map[string]int)
	s.mu.RLock()
	for _, req := range s.records {
		if req.SessionID != sessionID {
			continue
		}
		if _, visible := parents[req.MessageID]; visible {
			summary := counts[req.MessageID]
			summary.Count++
			prev, found := first[req.MessageID]
			if req.CallID == "" && req.AgentID != "" && (!found || req.CreatedAt.Before(prev.CreatedAt) || (req.CreatedAt.Equal(prev.CreatedAt) && req.ID < prev.ID)) {
				first[req.MessageID] = req
				summary.AgentName = req.AgentID
			}
			counts[req.MessageID] = summary
		}
		if strings.TrimSpace(req.MessageID) == "" && req.ParentUserMessageID != "" {
			legacy[req.ParentUserMessageID]++
		}
	}
	s.mu.RUnlock()
	for id, parent := range parents {
		if counts[id].Count == 0 {
			counts[id] = persistence.RequestSummary{Count: legacy[parent]}
		}
	}
	return counts, nil
}
