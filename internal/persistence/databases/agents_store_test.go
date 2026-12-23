package databases

import (
	"context"
	"testing"

	"manifold/internal/observability"
	"manifold/internal/persistence"

	"github.com/stretchr/testify/require"
)

func TestMemSpecStoreUpsertPreservesExistingAPIKeyWhenBlank(t *testing.T) {
	t.Parallel()

	store := &memSpecStore{m: map[int64]map[string]persistence.Agent{}}
	ctx := context.Background()
	userID := int64(7)

	_, err := store.Upsert(ctx, userID, persistence.Agent{
		Name:     "writer",
		Provider: "openai",
		APIKey:   "key-1",
		Model:    "gpt-5-mini",
	})
	if err != nil {
		t.Fatalf("seed upsert failed: %v", err)
	}

	saved, err := store.Upsert(ctx, userID, persistence.Agent{
		Name:     "writer",
		Provider: "openai",
		APIKey:   "",
		Model:    "gpt-5",
	})
	if err != nil {
		t.Fatalf("update upsert failed: %v", err)
	}

	if saved.APIKey != "key-1" {
		t.Fatalf("expected existing api key to be preserved, got %q", saved.APIKey)
	}
	if saved.Model != "gpt-5" {
		t.Fatalf("expected model to update, got %q", saved.Model)
	}
}

func TestMemSpecStoreUpsertPreservesExistingAPIKeyWhenRedactedPlaceholder(t *testing.T) {
	t.Parallel()

	store := &memSpecStore{m: map[int64]map[string]persistence.Agent{}}
	ctx := context.Background()
	userID := int64(10)

	_, err := store.Upsert(ctx, userID, persistence.Agent{
		Name:     "writer",
		Provider: "openai",
		APIKey:   "key-1",
		Model:    "gpt-5-mini",
		ExtraHeaders: map[string]string{
			"Authorization": "Bearer real-header",
			"X-Trace":       "trace-1",
		},
		ExtraParams: map[string]any{
			"password": "real-password",
			"visible":  "shown",
		},
	})
	if err != nil {
		t.Fatalf("seed upsert failed: %v", err)
	}

	saved, err := store.Upsert(ctx, userID, persistence.Agent{
		Name:     "writer",
		Provider: "openai",
		APIKey:   observability.RedactedValue,
		Paused:   true,
		Model:    "gpt-5",
		ExtraHeaders: map[string]string{
			"Authorization": observability.RedactedValue,
			"X-Trace":       "trace-2",
		},
		ExtraParams: map[string]any{
			"password": observability.RedactedValue,
			"visible":  "also-shown",
		},
	})
	if err != nil {
		t.Fatalf("update upsert failed: %v", err)
	}

	if saved.APIKey != "key-1" {
		t.Fatalf("expected redacted api key placeholder to preserve existing key, got %q", saved.APIKey)
	}
	if !saved.Paused {
		t.Fatalf("expected paused flag to update")
	}
	if saved.Model != "gpt-5" {
		t.Fatalf("expected model to update, got %q", saved.Model)
	}
	if saved.ExtraHeaders["Authorization"] != "Bearer real-header" {
		t.Fatalf("expected authorization header preserved, got %#v", saved.ExtraHeaders)
	}
	if saved.ExtraHeaders["X-Trace"] != "trace-2" {
		t.Fatalf("expected non-secret header to update, got %#v", saved.ExtraHeaders)
	}
	if saved.ExtraParams["password"] != "real-password" {
		t.Fatalf("expected password param preserved, got %#v", saved.ExtraParams)
	}
	if saved.ExtraParams["visible"] != "also-shown" {
		t.Fatalf("expected visible param to update, got %#v", saved.ExtraParams)
	}
}

func TestMemSpecStoreUpsertReplacesAPIKeyWhenProvided(t *testing.T) {
	t.Parallel()

	store := &memSpecStore{m: map[int64]map[string]persistence.Agent{}}
	ctx := context.Background()
	userID := int64(8)

	_, err := store.Upsert(ctx, userID, persistence.Agent{
		Name:     "analyst",
		Provider: "anthropic",
		APIKey:   "old-key",
		Model:    "claude-sonnet-4-6",
	})
	if err != nil {
		t.Fatalf("seed upsert failed: %v", err)
	}

	saved, err := store.Upsert(ctx, userID, persistence.Agent{
		Name:     "analyst",
		Provider: "anthropic",
		APIKey:   "new-key",
		Model:    "claude-sonnet-4-6",
	})
	if err != nil {
		t.Fatalf("update upsert failed: %v", err)
	}

	if saved.APIKey != "new-key" {
		t.Fatalf("expected api key to be replaced, got %q", saved.APIKey)
	}
}

func TestMemSpecStoreRoundTripsHarnessOverride(t *testing.T) {
	t.Parallel()

	store := &memSpecStore{m: map[int64]map[string]persistence.Agent{}}
	ctx := context.Background()
	userID := int64(9)
	_, err := store.Upsert(ctx, userID, persistence.Agent{
		Name:     "planner",
		Provider: "openai",
		Harness: &persistence.AgentHarness{
			Enabled:       true,
			Mode:          "workflow",
			TerminalTools: []string{"agent_response"},
			RequiredSteps: []string{"search"},
			ToolPrerequisites: map[string][]persistence.AgentHarnessPrerequisite{
				"fetch": {{Tool: "search", MatchArg: "query"}},
			},
			Compact: persistence.AgentHarnessCompact{Enabled: true, KeepRecentSteps: 5},
		},
	})
	if err != nil {
		t.Fatalf("upsert failed: %v", err)
	}

	got, ok, err := store.GetByName(ctx, userID, "planner")
	if err != nil || !ok {
		t.Fatalf("get failed: ok=%v err=%v", ok, err)
	}
	if got.Harness == nil || !got.Harness.Enabled || got.Harness.Mode != "workflow" {
		t.Fatalf("unexpected harness config: %+v", got.Harness)
	}
	if got.Harness.ToolPrerequisites["fetch"][0].MatchArg != "query" {
		t.Fatalf("unexpected prerequisites: %+v", got.Harness.ToolPrerequisites)
	}
}

func TestPauseAgentPreservesConfiguration(t *testing.T) {
	t.Parallel()
	for _, driver := range []string{"memory", "sqlite"} {
		t.Run(driver, func(t *testing.T) {
			var store persistence.AgentsStore
			db := openTestSQLite(t)
			switch driver {
			case "memory":
				store = &memSpecStore{m: map[int64]map[string]persistence.Agent{}}
			case "sqlite":
				store = NewSQLiteAgentsStoreWithCodec(db, testDatabaseSecretsCodec(t))
			}
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			original := persistence.Agent{ID: 5, Name: "tester", Provider: "openai", APIKey: "protected", Model: "current", ExtraHeaders: map[string]string{"Authorization": "protected-header"}, AllowTools: []string{"file_read"}, DesktopControl: true}
			_, err := store.Upsert(ctx, 7, original)
			require.NoError(t, err)
			before, ok, err := store.GetByName(ctx, 7, original.Name)
			require.NoError(t, err)
			require.True(t, ok)
			require.True(t, before.DesktopControl)
			var key string
			var headers map[string]string
			if driver == "sqlite" {
				key, headers = rawSQLiteAgentSecrets(t, db, 7, original.Name)
			}
			for _, tc := range []struct {
				owner, id  int64
				name       string
				paused, ok bool
			}{
				{7, before.ID + 1, original.Name, true, false},
				{8, before.ID, original.Name, true, false},
				{7, before.ID, "missing", true, false},
				{7, before.ID, original.Name, true, true},
				{7, before.ID, original.Name, false, true},
			} {
				updated, err := store.SetPaused(ctx, tc.owner, tc.name, tc.id, tc.paused)
				require.NoError(t, err)
				require.Equal(t, tc.ok, updated)
				if updated {
					before.Paused = tc.paused
				}
				after, ok, err := store.GetByName(ctx, 7, original.Name)
				require.NoError(t, err)
				require.True(t, ok)
				require.Equal(t, before, after)
				if driver == "sqlite" {
					current, h := rawSQLiteAgentSecrets(t, db, 7, original.Name)
					require.Equal(t, key, current)
					require.Equal(t, headers, h)
				}
			}
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			ok, err = store.SetPaused(cancelled, 7, original.Name, before.ID, true)
			require.Error(t, err)
			require.False(t, ok)
		})
	}
}

func TestSQLiteAgentsStoreAddsDesktopControlToOlderTables(t *testing.T) {
	t.Parallel()
	db := openTestSQLite(t)
	codec := testDatabaseSecretsCodec(t)
	store := NewSQLiteAgentsStoreWithCodec(db, codec)
	require.NoError(t, store.Init(t.Context()))
	_, err := store.Upsert(t.Context(), 7, persistence.Agent{Name: "older", Model: "m"})
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `ALTER TABLE agents DROP COLUMN desktop_control`)
	require.NoError(t, err)

	store = NewSQLiteAgentsStoreWithCodec(db, codec)
	older, ok, err := store.GetByName(t.Context(), 7, "older")
	require.NoError(t, err)
	require.True(t, ok)
	require.False(t, older.DesktopControl)
	older.DesktopControl = true
	saved, err := store.Upsert(t.Context(), 7, older)
	require.NoError(t, err)
	require.True(t, saved.DesktopControl)
	list, err := store.List(t.Context(), 7)
	require.NoError(t, err)
	require.True(t, list[0].DesktopControl)
}
