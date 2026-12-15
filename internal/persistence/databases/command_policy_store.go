package databases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"manifold/internal/config"
	"manifold/internal/persistence"
)

type memCommandPolicyStore struct {
	mu               sync.RWMutex
	m                map[int64]map[string]config.ExecCommandRule
	sessionOverrides map[int64]map[string]persistence.CommandPolicySessionOverride
}

func (s *memCommandPolicyStore) Init(ctx context.Context) error { return nil }

func (s *memCommandPolicyStore) ListRules(ctx context.Context, userID int64) ([]config.ExecCommandRule, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	userRules := s.m[userID]
	if len(userRules) == 0 {
		return []config.ExecCommandRule{}, nil
	}
	out := make([]config.ExecCommandRule, 0, len(userRules))
	for _, rule := range userRules {
		out = append(out, cloneStoredCommandRule(rule))
	}
	sortCommandRules(out)
	return out, nil
}

func (s *memCommandPolicyStore) UpsertRule(ctx context.Context, userID int64, rule config.ExecCommandRule) (config.ExecCommandRule, error) {
	rule = prepareStoredCommandRule(rule)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[userID] == nil {
		s.m[userID] = map[string]config.ExecCommandRule{}
	}
	s.m[userID][rule.ID] = cloneStoredCommandRule(rule)
	return cloneStoredCommandRule(rule), nil
}

func (s *memCommandPolicyStore) GetSessionOverride(ctx context.Context, userID int64, sessionID string) (persistence.CommandPolicySessionOverride, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return persistence.CommandPolicySessionOverride{}, false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	userOverrides := s.sessionOverrides[userID]
	if userOverrides == nil {
		return persistence.CommandPolicySessionOverride{}, false, nil
	}
	override, ok := userOverrides[sessionID]
	return override, ok, nil
}

func (s *memCommandPolicyStore) SetSessionAllowAll(ctx context.Context, userID int64, sessionID string, allow bool) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("session id required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !allow {
		if s.sessionOverrides[userID] != nil {
			delete(s.sessionOverrides[userID], sessionID)
		}
		return nil
	}
	if s.sessionOverrides[userID] == nil {
		s.sessionOverrides[userID] = map[string]persistence.CommandPolicySessionOverride{}
	}
	now := time.Now().UTC()
	override := s.sessionOverrides[userID][sessionID]
	if override.CreatedAt.IsZero() {
		override.CreatedAt = now
	}
	override.UserID = userID
	override.SessionID = sessionID
	override.AllowAllCommands = true
	override.UpdatedAt = now
	s.sessionOverrides[userID][sessionID] = override
	return nil
}

func (s *memCommandPolicyStore) DeleteSessionOverride(ctx context.Context, userID int64, sessionID string) error {
	return s.SetSessionAllowAll(ctx, userID, sessionID, false)
}

func prepareStoredCommandRule(rule config.ExecCommandRule) config.ExecCommandRule {
	rule.ID = strings.TrimSpace(rule.ID)
	rule.Decision = strings.ToLower(strings.TrimSpace(rule.Decision))
	rule.Justification = strings.TrimSpace(rule.Justification)
	rule.Pattern = trimStoredStrings(rule.Pattern, false)
	rule.Contexts = trimStoredStrings(rule.Contexts, true)
	if rule.ID == "" {
		rule.ID = generatedCommandRuleID(rule)
	}
	return rule
}

func generatedCommandRuleID(rule config.ExecCommandRule) string {
	h := sha256.Sum256([]byte(strings.Join([]string{
		rule.Decision,
		strings.Join(rule.Pattern, "\x00"),
		strings.Join(rule.Contexts, "\x00"),
	}, "\x1f")))
	return "rule:" + hex.EncodeToString(h[:])[:16]
}

func trimStoredStrings(values []string, lower bool) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if lower {
			value = strings.ToLower(value)
		}
		out = append(out, value)
	}
	return out
}

func cloneStoredCommandRule(rule config.ExecCommandRule) config.ExecCommandRule {
	out := rule
	out.Pattern = append([]string(nil), rule.Pattern...)
	out.Contexts = append([]string(nil), rule.Contexts...)
	return out
}

func sortCommandRules(rules []config.ExecCommandRule) {
	for i := 1; i < len(rules); i++ {
		for j := i; j > 0 && rules[j].ID < rules[j-1].ID; j-- {
			rules[j], rules[j-1] = rules[j-1], rules[j]
		}
	}
}
