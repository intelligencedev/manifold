package databases

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"manifold/internal/persistence"
)

func TestSQLiteProjectVersionScopeAndEffectiveDate(t *testing.T) {
	ctx := t.Context()
	db := openTestSQLite(t)
	store := NewSQLiteChatStore(db).(*sqliteChatStore)
	owner := int64(7)
	other := int64(8)
	_, err := store.EnsureSession(ctx, &owner, "source", "Alpha")
	require.NoError(t, err)
	date := time.Date(2025, 1, 5, 12, 0, 0, 0, time.UTC)
	write := func(id, text string) {
		require.NoError(t, store.AppendMessages(ctx, &owner, "source", []persistence.ChatMessage{{ID: id, Role: "user", ProjectID: "alpha", Content: text, CreatedAt: date}}, "", ""))
	}
	write("original", "Use npm for this project.")
	write("delayed", "Use pnpm instead of npm, effective 2025-01-08.")
	write("ambiguous", "Correction: package manager is maybe yarn.")
	write("vague", "Looks good!")
	for _, id := range []*int64{nil, &other} {
		got, err := store.ProjectMemoryVersions(ctx, id, "alpha", "current package manager?", date)
		require.NoError(t, err)
		require.Empty(t, got)
	}
	get := func(q string, at time.Time, want string) {
		got, err := store.ProjectMemoryVersions(ctx, &owner, "alpha", q, at)
		require.NoError(t, err)
		if want == "" {
			require.Empty(t, got)
			return
		}
		require.Len(t, got, 1)
		require.Contains(t, got[0].Content, want)
	}
	get("current package manager?", date, "= npm.")
	date = date.AddDate(0, 0, 5)
	get("current package manager?", date, "= pnpm.")
	get("package manager before 2025-01-08?", date, "= npm.")
	get("package manager as of 2025-01-08?", date, "= pnpm.")
	get("package manager as of 2025-01-04?", date, "")
	write("dispute", "Dispute: package manager = pnpm.")
	get("current package manager?", date, "disputed")
	write("reconfirm", "Confirm: package manager = pnpm.")
	get("current package manager?", date, "= pnpm.")
	require.NoError(t, store.DeleteSession(ctx, &owner, "source"))
	get("current package manager?", date, "")
}
