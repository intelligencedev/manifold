package databases

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

func TestSQLitePolicyPersistence(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openTestSQLite(t)
	s := NewSQLiteCommandPolicyStore(db)
	_, err := s.UpsertRule(ctx, 0, config.ExecCommandRule{Pattern: []string{" "}})
	require.Error(t, err)
	saved, err := s.UpsertRule(ctx, 0, config.ExecCommandRule{Pattern: []string{" tool ", "status"}, Contexts: []string{" WORKSPACE "}, Decision: " DENY "})
	require.NoError(t, err)
	require.NotEmpty(t, saved.ID)
	require.Equal(t, []string{"tool", "status"}, saved.Pattern)
	require.Equal(t, []string{"workspace"}, saved.Contexts)
	require.Equal(t, "deny", saved.Decision)
	saved.Justification = "updated"
	_, err = s.UpsertRule(ctx, 0, saved)
	require.NoError(t, err)
	other, err := s.ListRules(ctx, 8)
	require.NoError(t, err)
	require.Empty(t, other)
	fresh := NewSQLiteCommandPolicyStore(db)
	rules, err := fresh.ListRules(ctx, 0)
	require.NoError(t, err)
	require.Equal(t, []config.ExecCommandRule{saved}, rules)
	require.Error(t, s.SetSessionAllowAll(ctx, 0, " ", true))
	require.NoError(t, s.SetSessionAllowAll(ctx, 0, " here ", true))
	active, ok, err := fresh.GetSessionOverride(ctx, 0, "here")
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, active.AllowAllCommands)
	_, ok, err = fresh.GetSessionOverride(ctx, 8, "here")
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, s.SetSessionAllowAll(ctx, 0, "here", false))
	_, ok, err = fresh.GetSessionOverride(ctx, 0, "here")
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, s.DeleteSessionOverride(ctx, 0, "here"))
}

func TestSQLitePolicyRejectsDamagedScopes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openTestSQLite(t)
	store := NewSQLiteCommandPolicyStore(db)
	for _, id := range []string{"first", "second"} {
		_, err := store.UpsertRule(ctx, 0, config.ExecCommandRule{ID: id, Pattern: []string{"tool"}, Decision: "allow"})
		require.NoError(t, err)
	}
	for _, tc := range []struct{ pattern, contexts string }{
		{`["tool"]`, `"private-marker"`},
		{`["tool", {"private-marker":true}]`, `[]`},
		{`["tool"]`, `[null]`},
		{`["tool"]`, `null`},
		{`["tool"]`, `["   "]`},
	} {
		_, err := db.ExecContext(ctx, "UPDATE command_policy_rules SET pattern=?, contexts=? WHERE id='second'", tc.pattern, tc.contexts)
		require.NoError(t, err)
		rules, err := store.ListRules(ctx, 0)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-marker")
		require.Empty(t, rules)
	}
}
