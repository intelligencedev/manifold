package persistence

import (
	"context"
	"time"
)

// NamedSecret is a user-managed secret referenced by name (for example an API key).
// Value is only populated on write requests; list/get responses never include it.
type NamedSecret struct {
	ID          int64     `json:"id"`
	UserID      int64     `json:"userId"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Value       string    `json:"value,omitempty"`
	HasValue    bool      `json:"hasValue"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// NamedSecretsStore persists encrypted named secrets for a user.
type NamedSecretsStore interface {
	Init(ctx context.Context) error
	List(ctx context.Context, userID int64) ([]NamedSecret, error)
	Get(ctx context.Context, userID int64, name string) (NamedSecret, bool, error)
	// GetValue returns the decrypted secret value for runtime use.
	GetValue(ctx context.Context, userID int64, name string) (string, bool, error)
	// Upsert creates or updates a secret. An empty value preserves the existing ciphertext.
	Upsert(ctx context.Context, userID int64, secret NamedSecret, value string) (NamedSecret, error)
	Delete(ctx context.Context, userID int64, name string) error
}
