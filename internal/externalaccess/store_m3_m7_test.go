package externalaccess

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/inputrequest"
	"manifold/internal/control"
)

func TestValidateNotSelfMCPAndCanonicalOrigin(t *testing.T) {
	t.Parallel()

	require.Error(t, ValidateNotSelfMCP("http://127.0.0.1:41900/mcp", "", nil, 41900))
	require.Error(t, ValidateNotSelfMCP("http://localhost:41900/mcp", "", nil, 41900))
	require.Error(t, ValidateNotSelfMCP("http://[::1]:41900/mcp", "", nil, 41900))
	require.Error(t, ValidateNotSelfMCP("", "/Applications/Manifold.app/Contents/MacOS/Manifold", []string{"mcp"}, 41900))
	require.Error(t, ValidateNotSelfMCP("", "manifold-desktop", []string{"mcp"}, 41900))

	require.NoError(t, ValidateNotSelfMCP("http://127.0.0.1:8080/mcp", "", nil, 41900))
	require.NoError(t, ValidateNotSelfMCP("https://mcp.example.com/v1", "", nil, 41900))
	require.NoError(t, ValidateNotSelfMCP("", "npx", []string{"-y", "@modelcontextprotocol/server-memory"}, 41900))

	origin, err := CanonicalOrigin("https://API.OpenAI.com:443/v1/decisions?foo=1")
	require.NoError(t, err)
	require.Equal(t, "https://api.openai.com", origin)

	origin2, err := CanonicalOrigin("http://127.0.0.1:8899/v1/systemone")
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:8899", origin2)
}

func TestStoreRunOwnershipClarificationsApprovalsAndSecretBindings(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	store, err := OpenStore(ctx, filepath.Join(t.TempDir(), StoreFilename))
	require.NoError(t, err)
	defer store.Close()

	_, err = store.UpdateConfig(ctx, true, false, DefaultPort, "manifold.db")
	require.NoError(t, err)

	tokA, err := store.CreateToken(ctx, CreateTokenInput{Label: "Agent A", Preset: PresetAgentRunner})
	require.NoError(t, err)
	tokB, err := store.CreateToken(ctx, CreateTokenInput{Label: "Agent B", Preset: PresetAgentRunner})
	require.NoError(t, err)

	// Record run owned by tokA.
	require.NoError(t, store.RecordRun(ctx, RunOwnership{
		RunID:         "run-1",
		PrincipalID:   tokA.Principal.ID,
		PrincipalName: tokA.Principal.Label,
		TargetType:    "agent",
		TargetName:    "coder",
		SessionID:     "sess-a-1",
		ProjectID:     "proj-1",
		GrantRevision: 1,
		Permissions:   tokA.Principal.Permissions,
		Status:        "running",
	}))

	// Ownership checks.
	owner, err := store.GetRunOwner(ctx, tokA.Principal.ID, "run-1")
	require.NoError(t, err)
	require.Equal(t, "sess-a-1", owner.SessionID)

	_, err = store.GetRunOwner(ctx, tokB.Principal.ID, "run-1")
	require.Error(t, err)

	ownedA, err := store.PrincipalOwnsSession(ctx, tokA.Principal.ID, "sess-a-1")
	require.NoError(t, err)
	require.True(t, ownedA)

	ownedB, err := store.PrincipalOwnsSession(ctx, tokB.Principal.ID, "sess-a-1")
	require.NoError(t, err)
	require.False(t, ownedB)

	activeCount, err := store.ActiveRunCount(ctx, tokA.Principal.ID)
	require.NoError(t, err)
	require.Equal(t, 1, activeCount)

	// Input request classification: ONLY KindClarification is externally answerable.
	require.NoError(t, store.RegisterInputRequest(ctx, PendingInputRecord{
		RequestID:   "req-clarify",
		RunID:       "run-1",
		PrincipalID: tokA.Principal.ID,
		Kind:        inputrequest.KindClarification,
	}))
	require.NoError(t, store.RegisterInputRequest(ctx, PendingInputRecord{
		RequestID:   "req-cmd-approve",
		RunID:       "run-1",
		PrincipalID: tokA.Principal.ID,
		Kind:        inputrequest.KindHumanApproval,
	}))
	require.NoError(t, store.RegisterInputRequest(ctx, PendingInputRecord{
		RequestID:   "req-legacy-empty",
		RunID:       "run-1",
		PrincipalID: tokA.Principal.ID,
		Kind:        "",
	}))

	// Security approval & legacy unclassified must be denied.
	err = store.ValidateAndClaimClarification(ctx, tokA.Principal.ID, "run-1", "req-cmd-approve")
	require.Error(t, err)
	require.Equal(t, control.CodePermissionDenied, control.AsError(err).Code)

	err = store.ValidateAndClaimClarification(ctx, tokA.Principal.ID, "run-1", "req-legacy-empty")
	require.Error(t, err)
	require.Equal(t, control.CodePermissionDenied, control.AsError(err).Code)

	// Cross-principal attempt denied.
	err = store.ValidateAndClaimClarification(ctx, tokB.Principal.ID, "run-1", "req-clarify")
	require.Error(t, err)

	// Valid clarification succeeds once, then replay fails.
	require.NoError(t, store.ValidateAndClaimClarification(ctx, tokA.Principal.ID, "run-1", "req-clarify"))
	require.Error(t, store.ValidateAndClaimClarification(ctx, tokA.Principal.ID, "run-1", "req-clarify"))

	// Approvals state machine.
	apr1, err := store.CreateApproval(ctx, ApprovalRecord{
		PrincipalID:    tokA.Principal.ID,
		PrincipalLabel: tokA.Principal.Label,
		Operation:      "secrets.bind",
		ResourceType:   "secret",
		ResourceID:     "OPENAI_KEY",
		Summary:        "Bind OPENAI_KEY",
		RequestDigest:  "abc",
		PayloadJSON:    []byte(`{"secret_name":"OPENAI_KEY"}`),
	})
	require.NoError(t, err)
	require.Equal(t, ApprovalPending, apr1.State)

	// Cross-principal poll denied.
	_, err = store.GetApproval(ctx, apr1.ApprovalID, tokB.Principal.ID)
	require.Error(t, err)

	// Claim once succeeds; second claim fails.
	claimed, err := store.ClaimApprovalForExecution(ctx, apr1.ApprovalID)
	require.NoError(t, err)
	require.Equal(t, ApprovalExecuting, claimed.State)

	_, err = store.ClaimApprovalForExecution(ctx, apr1.ApprovalID)
	require.Error(t, err)

	require.NoError(t, store.CompleteApproval(ctx, apr1.ApprovalID, ApprovalCommitted, []byte(`{"ok":true}`), ""))
	done, err := store.GetApproval(ctx, apr1.ApprovalID, tokA.Principal.ID)
	require.NoError(t, err)
	require.Equal(t, ApprovalCommitted, done.State)

	// Pending approval revoked when principal is revoked.
	apr2, err := store.CreateApproval(ctx, ApprovalRecord{
		PrincipalID:    tokA.Principal.ID,
		PrincipalLabel: tokA.Principal.Label,
		Operation:      "relaunch.request",
		Summary:        "Relaunch",
		RequestDigest:  "def",
		PayloadJSON:    []byte(`{}`),
	})
	require.NoError(t, err)
	require.NoError(t, store.RevokePrincipal(ctx, tokA.Principal.ID))
	revokedRec, err := store.GetApproval(ctx, apr2.ApprovalID, "")
	require.NoError(t, err)
	require.Equal(t, ApprovalRevoked, revokedRec.State)

	// Expired approval cannot be claimed.
	now := time.Now().UTC()
	store.now = func() time.Time { return now }
	apr3, err := store.CreateApproval(ctx, ApprovalRecord{
		PrincipalID:    tokB.Principal.ID,
		PrincipalLabel: tokB.Principal.Label,
		Operation:      "relaunch.request",
		Summary:        "Relaunch",
		RequestDigest:  "ghi",
		PayloadJSON:    []byte(`{}`),
	})
	require.NoError(t, err)
	store.now = func() time.Time { return now.Add(DefaultApprovalTTL + time.Minute) }
	_, err = store.ClaimApprovalForExecution(ctx, apr3.ApprovalID)
	require.Error(t, err)
	expRec, err := store.GetApproval(ctx, apr3.ApprovalID, "")
	require.NoError(t, err)
	require.Equal(t, ApprovalExpired, expRec.State)

	// Secret destination bindings.
	ok, err := store.IsSecretDestinationApproved(ctx, "OPENAI_KEY", "decisions", "https://api.openai.com/v1/decisions")
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, store.ApproveSecretDestination(ctx, "OPENAI_KEY", "decisions", "https://api.openai.com/v1/decisions", "desktop"))
	ok, err = store.IsSecretDestinationApproved(ctx, "OPENAI_KEY", "decisions", "https://api.openai.com/v1/decisions")
	require.NoError(t, err)
	require.True(t, ok)

	// Different origin remains rejected.
	ok, err = store.IsSecretDestinationApproved(ctx, "OPENAI_KEY", "decisions", "https://evil.example.com/v1/decisions")
	require.NoError(t, err)
	require.False(t, ok)
}
