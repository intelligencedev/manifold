package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"time"
)

// Store provides user/session persistence and RBAC checks.
type Store struct {
	db         *sql.DB
	sessionTTL time.Duration
}

func NewSQLiteStore(db *sql.DB, sessionTTLHours int) *Store {
	if sessionTTLHours <= 0 {
		sessionTTLHours = 72
	}
	return &Store{db: db, sessionTTL: time.Duration(sessionTTLHours) * time.Hour}
}

// InitSchema creates required auth tables if they do not exist.
func (s *Store) InitSchema(ctx context.Context) error {
	return s.sqliteInitSchema(ctx)
}

// EnsureDefaultRoles seeds common roles if missing.
func (s *Store) EnsureDefaultRoles(ctx context.Context) error {
	return s.sqliteEnsureDefaultRoles(ctx)
}

// UpsertUser creates or updates a user by provider+subject or email.
func (s *Store) UpsertUser(ctx context.Context, u *User) (*User, error) {
	return s.sqliteUpsertUser(ctx, u)
}

// AddRole assigns a role to a user.
func (s *Store) AddRole(ctx context.Context, userID int64, roleName string) error {
	return s.sqliteAddRole(ctx, userID, roleName)
}

// HasRole returns true if the user has the given role.
func (s *Store) HasRole(ctx context.Context, userID int64, roleName string) (bool, error) {
	return s.sqliteHasRole(ctx, userID, roleName)
}

// RolesForUser returns a list of role names for the given user.
func (s *Store) RolesForUser(ctx context.Context, userID int64) ([]string, error) {
	return s.sqliteRolesForUser(ctx, userID)
}

// ListUsers returns all users.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	return s.sqliteListUsers(ctx)
}

// GetUserByID fetches a user by ID.
func (s *Store) GetUserByID(ctx context.Context, id int64) (*User, error) {
	return s.sqliteGetUserByID(ctx, id)
}

// UpdateUser updates mutable fields for a user (email, name, picture, provider, subject).
func (s *Store) UpdateUser(ctx context.Context, u *User) error {
	return s.sqliteUpdateUser(ctx, u)
}

// DeleteUser deletes a user by ID (cascades to sessions and user_roles).
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	return s.sqliteDeleteUser(ctx, id)
}

// SetUserRoles replaces the set of roles for a user.
func (s *Store) SetUserRoles(ctx context.Context, userID int64, roles []string) error {
	return s.sqliteSetUserRoles(ctx, userID, roles)
}

// CreateSession issues a new session for a user.
func (s *Store) CreateSession(ctx context.Context, userID int64) (*Session, error) {
	return s.sqliteCreateSession(ctx, userID)
}

// GetSession returns the session and associated user if valid.
func (s *Store) GetSession(ctx context.Context, id string) (*Session, *User, error) {
	return s.sqliteGetSession(ctx, id)
}

// SetSessionIDToken stores the OIDC ID token for a session (used for RP-initiated logout).
func (s *Store) SetSessionIDToken(ctx context.Context, id string, idToken string) error {
	return s.sqliteSetSessionIDToken(ctx, id, idToken)
}

// DeleteSession removes a session by id.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	return s.sqliteDeleteSession(ctx, id)
}

func randomID(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	// URL-safe base64 without padding
	s := base64.RawURLEncoding.EncodeToString(b)
	// trim to requested length (encoding expands; we just ensure reasonable size)
	if len(s) > n*2 {
		s = s[:n*2]
	}
	return s, nil
}
