package judgment

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Destination identifies one live configuration, including its credential, retry and deadline policy.
type Destination struct {
	Endpoint, Protocol, Model, APIKey string
	Timeout                           time.Duration
	Retries                           int
}
type destinationClient struct {
	client   *Client
	failures int
	retryAt  time.Time
}

// Service shares a Decisions client and circuit breaker across requests for the current destination.
type Service struct {
	mu      sync.Mutex
	current Destination
	entry   *destinationClient
}

func (s *Service) Evaluate(ctx context.Context, d Destination, state any, questions map[string]Question) (Response, error) {
	if ctx == nil {
		return Response{}, errors.New("judgment: nil context")
	}
	s.mu.Lock()
	if s.entry == nil || d != s.current {
		client, err := NewDecisions(d.Endpoint, d.Protocol, d.Model, d.APIKey, d.Timeout, d.Retries)
		if err != nil {
			s.mu.Unlock()
			return Response{}, err
		}
		s.current = d
		s.entry = &destinationClient{client: client}
	}
	entry := s.entry
	if time.Now().Before(entry.retryAt) {
		s.mu.Unlock()
		return Response{}, errors.New("judgment: destination temporarily unavailable")
	}
	s.mu.Unlock()
	reply, err := entry.client.Evaluate(ctx, state, questions)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		entry.failures = 0
		entry.retryAt = time.Time{}
	} else if ctx.Err() == nil {
		entry.failures++
		if entry.failures >= 3 {
			entry.retryAt = time.Now().Add(5 * time.Second)
		}
	}
	return reply, err
}
