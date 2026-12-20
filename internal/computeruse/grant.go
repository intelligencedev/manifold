package computeruse

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// EffectCeiling bounds what a grant may authorize. Stage 1 permits only
// EffectReadOnly.
type EffectCeiling int

const (
	EffectReadOnly EffectCeiling = iota + 1
	EffectFixtureInput
	EffectDraftInput
	EffectReviewedButton
)

func (c EffectCeiling) String() string {
	switch c {
	case EffectReadOnly:
		return "read_only"
	case EffectFixtureInput:
		return "fixture_input"
	case EffectReviewedButton:
		return "reviewed_button"
	case EffectDraftInput:
		return "draft_input"
	default:
		return "unknown"
	}
}

var (
	ErrGrantDenied      = errors.New("computeruse: local grant denied")
	ErrLeaseHeld        = errors.New("computeruse: desktop lease already held")
	ErrLeaseStale       = errors.New("computeruse: desktop lease is invalid or expired")
	ErrLeaseQuarantined = errors.New("computeruse: desktop lease is quarantined after cancellation fault")
)

// Grant is a short-lived, revocable capability minted exclusively at the
// trusted local Desktop boundary.
type Grant struct {
	ID              string
	UserID          string
	SessionID       string
	RunID           string
	ProjectID       string
	ApprovedApps    map[string]bool
	Ceiling         EffectCeiling
	DelegationDepth int
	ParentRunID     string
	IssuedAt        time.Time
	ExpiresAt       time.Time
	Revoked         bool
	Token           string `json:"-"`
}

// MintRequest supplies the trusted local parameters for creating a Grant.
type MintRequest struct {
	UserID          string
	SessionID       string
	RunID           string
	ProjectID       string
	ApprovedApps    []string
	Ceiling         EffectCeiling
	DelegationDepth int
	ParentRunID     string
	TTL             time.Duration
}

// GrantCheck specifies the runtime context being verified against a Grant.
type GrantCheck struct {
	UserID    string
	SessionID string
	RunID     string
	ProjectID string
	AppBundle string
	Effect    EffectCeiling
}

// Lease represents the single exclusive desktop ownership token.
type Lease struct {
	ID      string
	GrantID string
	RunID   string
	Epoch   uint64
	Granted time.Time
	Expires time.Time
}

// GrantManager stores active local grants and enforces one exclusive desktop lease.
type GrantManager struct {
	mu               sync.Mutex
	now              func() time.Time
	grants           map[string]*Grant
	lease            *Lease
	epoch            uint64
	quarantined      bool
	quarantineReason string
	quarantineEpoch  uint64
}

// NewGrantManager constructs a grant manager using nowFn (or time.Now when nil).
func NewGrantManager(nowFn func() time.Time) *GrantManager {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &GrantManager{
		now:    nowFn,
		grants: map[string]*Grant{},
	}
}

// MintLocal creates a revocable local grant. It rejects delegated or child runs
// and enforces explicit approved apps and positive TTL.
func (m *GrantManager) MintLocal(req MintRequest) (Grant, error) {
	if strings.TrimSpace(req.UserID) == "" || strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.RunID) == "" {
		return Grant{}, fmt.Errorf("%w: user, session and run IDs are required", ErrGrantDenied)
	}
	if req.DelegationDepth != 0 || strings.TrimSpace(req.ParentRunID) != "" {
		return Grant{}, fmt.Errorf("%w: delegation depth must be 0 with no parent run", ErrGrantDenied)
	}
	if req.Ceiling < EffectReadOnly || req.Ceiling > EffectReviewedButton {
		return Grant{}, fmt.Errorf("%w: invalid effect ceiling", ErrGrantDenied)
	}
	if len(req.ApprovedApps) == 0 {
		return Grant{}, fmt.Errorf("%w: at least one approved app is required", ErrGrantDenied)
	}
	ttl := req.TTL
	if ttl <= 0 {
		ttl = DefaultOperationTimeout
	}
	apps := make(map[string]bool, len(req.ApprovedApps))
	for _, a := range req.ApprovedApps {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		apps[a] = true
	}
	if len(apps) == 0 {
		return Grant{}, fmt.Errorf("%w: approved apps list is empty", ErrGrantDenied)
	}
	now := m.now()
	g := &Grant{
		ID:              randomHex(16),
		UserID:          req.UserID,
		SessionID:       req.SessionID,
		RunID:           req.RunID,
		ProjectID:       req.ProjectID,
		ApprovedApps:    apps,
		Ceiling:         req.Ceiling,
		DelegationDepth: 0,
		ParentRunID:     "",
		IssuedAt:        now,
		ExpiresAt:       now.Add(ttl),
		Token:           randomHex(24),
	}
	m.mu.Lock()
	m.grants[g.ID] = g
	m.mu.Unlock()
	return cloneGrant(g), nil
}

// Validate verifies a grant token at registration or dispatch time.
func (m *GrantManager) Validate(grantID, token string, check GrantCheck) (Grant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.grants[grantID]
	if !ok {
		return Grant{}, fmt.Errorf("%w: unknown grant", ErrGrantDenied)
	}
	if subtle.ConstantTimeCompare([]byte(g.Token), []byte(token)) != 1 {
		return Grant{}, fmt.Errorf("%w: invalid grant token", ErrGrantDenied)
	}
	if err := m.validateLocked(g, check); err != nil {
		return Grant{}, err
	}
	return cloneGrant(g), nil
}

func (m *GrantManager) validateLocked(g *Grant, check GrantCheck) error {
	now := m.now()
	if g.Revoked {
		return fmt.Errorf("%w: grant revoked", ErrGrantDenied)
	}
	if !now.Before(g.ExpiresAt) {
		return fmt.Errorf("%w: grant expired", ErrGrantDenied)
	}
	if g.DelegationDepth != 0 || g.ParentRunID != "" {
		return fmt.Errorf("%w: delegated grant rejected", ErrGrantDenied)
	}
	if check.UserID != g.UserID || check.SessionID != g.SessionID || check.RunID != g.RunID || check.ProjectID != g.ProjectID {
		return fmt.Errorf("%w: grant scope mismatch", ErrGrantDenied)
	}
	if check.Effect > g.Ceiling || check.Effect < EffectReadOnly {
		return fmt.Errorf("%w: effect %s exceeds ceiling %s", ErrGrantDenied, check.Effect, g.Ceiling)
	}
	appBundle := strings.TrimSpace(check.AppBundle)
	if appBundle == "" {
		return fmt.Errorf("%w: target application identity is required", ErrGrantDenied)
	}
	if !g.ApprovedApps[appBundle] {
		return fmt.Errorf("%w: app %q not approved by grant", ErrGrantDenied, appBundle)
	}
	return nil
}

// Revoke immediately revokes a grant and invalidates any lease it holds.
// If the desktop lease is quarantined due to an unconfirmed cancellation fault,
// quarantine is preserved until explicitly cleared.
func (m *GrantManager) Revoke(grantID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if g, ok := m.grants[grantID]; ok {
		g.Revoked = true
	}
	// Keep the slot until the session has actually stopped. Revocation invalidates admission only.
}

// AcquireLease grants the single exclusive desktop lease to an active grant.
// It fails if the lease is quarantined after an unconfirmed cancellation fault.
func (m *GrantManager) AcquireLease(grantID, token string) (Lease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.quarantined {
		return Lease{}, fmt.Errorf("%w: %s", ErrLeaseQuarantined, m.quarantineReason)
	}
	g, ok := m.grants[grantID]
	if !ok || subtle.ConstantTimeCompare([]byte(g.Token), []byte(token)) != 1 {
		return Lease{}, fmt.Errorf("%w: invalid grant", ErrGrantDenied)
	}
	now := m.now()
	if g.Revoked || !now.Before(g.ExpiresAt) {
		return Lease{}, fmt.Errorf("%w: grant inactive", ErrGrantDenied)
	}
	if m.lease != nil {
		return Lease{}, ErrLeaseHeld
	}
	m.epoch++
	l := Lease{
		ID:      randomHex(16),
		GrantID: g.ID,
		RunID:   g.RunID,
		Epoch:   m.epoch,
		Granted: now,
		Expires: g.ExpiresAt,
	}
	m.lease = &l
	return l, nil
}

// ReleaseLease releases the active lease if its ID and epoch match and the
// lease is not quarantined.
func (m *GrantManager) ReleaseLease(lease Lease) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.quarantined {
		return fmt.Errorf("%w: %s", ErrLeaseQuarantined, m.quarantineReason)
	}
	if m.lease == nil || m.lease.ID != lease.ID || m.lease.Epoch != lease.Epoch {
		return ErrLeaseStale
	}
	m.lease = nil
	return nil
}

// QuarantineLease retains the desktop lease under quarantine after an
// unconfirmed cancellation/fencing fault so no new session can take over the
// desktop until an owner explicitly clears it.
func (m *GrantManager) QuarantineLease(lease Lease, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quarantined = true
	if strings.TrimSpace(reason) == "" {
		reason = "cancellation_fault"
	}
	m.quarantineReason = reason
	m.quarantineEpoch = lease.Epoch
	if m.lease != nil && m.lease.ID == lease.ID && m.lease.Epoch == lease.Epoch {
		// Retain lease slot to block concurrent acquisition even after expiry.
		m.lease.Expires = m.now().Add(365 * 24 * time.Hour)
	}
}

// QuarantineStatus reports whether the desktop lease is quarantined and why.
func (m *GrantManager) QuarantineStatus() (bool, string, uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.quarantined, m.quarantineReason, m.quarantineEpoch
}

// ClearQuarantine releases a quarantined desktop lease after explicit owner
// resolution.
func (m *GrantManager) ClearQuarantine(reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.quarantined || strings.TrimSpace(reason) == "" {
		return
	}
	m.quarantined = false
	m.quarantineReason = ""
	m.quarantineEpoch = 0
	m.lease = nil
}

// CheckLease verifies that lease is still the live, non-quarantined desktop
// lease and that its backing grant remains active and unrevoked.
func (m *GrantManager) CheckLease(lease Lease) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.quarantined {
		return fmt.Errorf("%w: %s", ErrLeaseQuarantined, m.quarantineReason)
	}
	if m.lease == nil || m.lease.ID != lease.ID || m.lease.Epoch != lease.Epoch {
		return ErrLeaseStale
	}
	if !m.now().Before(m.lease.Expires) {
		return ErrLeaseStale
	}
	g, ok := m.grants[lease.GrantID]
	if !ok || g.Revoked || !m.now().Before(g.ExpiresAt) {
		return fmt.Errorf("%w: backing grant inactive", ErrLeaseStale)
	}
	return nil
}

// CheckEpoch verifies that the given lease epoch is currently active and
// backed by an unrevoked, unexpired grant.
func (m *GrantManager) CheckEpoch(epoch uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.quarantined {
		return fmt.Errorf("%w: %s", ErrLeaseQuarantined, m.quarantineReason)
	}
	if m.lease == nil || m.lease.Epoch != epoch || epoch == 0 {
		return ErrLeaseStale
	}
	if !m.now().Before(m.lease.Expires) {
		return ErrLeaseStale
	}
	g, ok := m.grants[m.lease.GrantID]
	if !ok || g.Revoked || !m.now().Before(g.ExpiresAt) {
		return fmt.Errorf("%w: backing grant inactive", ErrLeaseStale)
	}
	return nil
}

func cloneGrant(g *Grant) Grant {
	out := *g
	out.ApprovedApps = make(map[string]bool, len(g.ApprovedApps))
	for k, v := range g.ApprovedApps {
		out.ApprovedApps[k] = v
	}
	return out
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
