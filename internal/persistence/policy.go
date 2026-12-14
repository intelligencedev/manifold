package persistence

import (
	"context"
	"time"

	"manifold/internal/config"
)

// CommandPolicyStore persists command execution policy rules.
type CommandPolicyStore interface {
	Init(ctx context.Context) error
	ListRules(ctx context.Context, userID int64) ([]config.ExecCommandRule, error)
	UpsertRule(ctx context.Context, userID int64, rule config.ExecCommandRule) (config.ExecCommandRule, error)
	GetSessionOverride(ctx context.Context, userID int64, sessionID string) (CommandPolicySessionOverride, bool, error)
	SetSessionAllowAll(ctx context.Context, userID int64, sessionID string, allow bool) error
	DeleteSessionOverride(ctx context.Context, userID int64, sessionID string) error
}

// CommandPolicySessionOverride stores session-scoped command policy choices.
type CommandPolicySessionOverride struct {
	UserID           int64     `json:"userId"`
	SessionID        string    `json:"sessionId"`
	AllowAllCommands bool      `json:"allowAllCommands"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}
