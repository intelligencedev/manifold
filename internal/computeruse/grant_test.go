package computeruse

import (
	"errors"
	"testing"
	"time"
)

func TestGrantMintValidateRevokeAndLease(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	gm := NewGrantManager(func() time.Time { return now })

	// Delegated or child run rejected at mint time.
	_, err := gm.MintLocal(MintRequest{
		UserID: "u1", SessionID: "s1", RunID: "r1", ProjectID: "p1",
		ApprovedApps: []string{"com.apple.calculator"}, Ceiling: EffectReadOnly,
		DelegationDepth: 1,
	})
	if !errors.Is(err, ErrGrantDenied) {
		t.Fatalf("expected delegated mint rejected, got %v", err)
	}
	_, err = gm.MintLocal(MintRequest{
		UserID: "u1", SessionID: "s1", RunID: "r1", ProjectID: "p1",
		ApprovedApps: []string{"com.apple.calculator"}, Ceiling: EffectReadOnly,
		ParentRunID: "parent-1",
	})
	if !errors.Is(err, ErrGrantDenied) {
		t.Fatalf("expected child-run mint rejected, got %v", err)
	}

	g, err := gm.MintLocal(MintRequest{
		UserID: "u1", SessionID: "s1", RunID: "r1", ProjectID: "p1",
		ApprovedApps: []string{"com.apple.calculator"}, Ceiling: EffectReadOnly,
		TTL: 5 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}

	okCheck := GrantCheck{
		UserID: "u1", SessionID: "s1", RunID: "r1", ProjectID: "p1",
		AppBundle: "com.apple.calculator", Effect: EffectReadOnly,
	}
	if _, err := gm.Validate(g.ID, g.Token, okCheck); err != nil {
		t.Fatalf("expected valid grant, got %v", err)
	}

	// Wrong token, unapproved app, effect escalation, wrong run.
	if _, err := gm.Validate(g.ID, "wrong", okCheck); !errors.Is(err, ErrGrantDenied) {
		t.Fatal("wrong token should fail")
	}
	badApp := okCheck
	badApp.AppBundle = "com.apple.terminal"
	if _, err := gm.Validate(g.ID, g.Token, badApp); !errors.Is(err, ErrGrantDenied) {
		t.Fatal("unapproved app should fail")
	}
	escalate := okCheck
	escalate.Effect = EffectFixtureInput
	if _, err := gm.Validate(g.ID, g.Token, escalate); !errors.Is(err, ErrGrantDenied) {
		t.Fatal("ceiling escalation should fail")
	}
	wrongRun := okCheck
	wrongRun.RunID = "r2"
	if _, err := gm.Validate(g.ID, g.Token, wrongRun); !errors.Is(err, ErrGrantDenied) {
		t.Fatal("cross-run reuse should fail")
	}

	// Exclusive desktop lease.
	lease, err := gm.AcquireLease(g.ID, g.Token)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := gm.MintLocal(MintRequest{
		UserID: "u1", SessionID: "s2", RunID: "r2", ProjectID: "p1",
		ApprovedApps: []string{"com.apple.calculator"}, Ceiling: EffectReadOnly,
		TTL: 5 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gm.AcquireLease(g2.ID, g2.Token); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("expected concurrent lease denied, got %v", err)
	}
	if err := gm.CheckLease(lease); err != nil {
		t.Fatalf("expected lease active, got %v", err)
	}

	// Revocation invalidates both grant and lease immediately.
	gm.Revoke(g.ID)
	if _, err := gm.Validate(g.ID, g.Token, okCheck); !errors.Is(err, ErrGrantDenied) {
		t.Fatal("revoked grant should fail")
	}
	if err := gm.CheckLease(lease); !errors.Is(err, ErrLeaseStale) {
		t.Fatal("revoked lease should be stale")
	}

	// Revocation alone does not confirm the old session has stopped.
	if _, err := gm.AcquireLease(g2.ID, g2.Token); !errors.Is(err, ErrLeaseHeld) {
		t.Fatal("lease reused before confirmed shutdown")
	}
	if err := gm.ReleaseLease(lease); err != nil {
		t.Fatal(err)
	}
	lease2, err := gm.AcquireLease(g2.ID, g2.Token)
	if err != nil {
		t.Fatalf("expected lease after revoke, got %v", err)
	}
	now = now.Add(6 * time.Minute)
	if err := gm.CheckLease(lease2); !errors.Is(err, ErrLeaseStale) {
		t.Fatal("expired lease should be stale")
	}
}
