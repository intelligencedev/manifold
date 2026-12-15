package databases

import (
	"context"
	"strings"
	"testing"

	"manifold/internal/persistence"
)

func TestSQLiteNamedSecretsStoreEncryptsAtRest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openTestSQLite(t)
	codec := testDatabaseSecretsCodec(t)
	store := NewSQLiteNamedSecretsStoreWithCodec(db, codec)
	if err := store.Init(ctx); err != nil {
		t.Fatalf("init: %v", err)
	}

	saved, err := store.Upsert(ctx, 9, persistence.NamedSecret{
		Name:        "openai-prod",
		Description: "Primary OpenAI key",
	}, "sk-live-secret")
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if saved.Name != "openai-prod" || !saved.HasValue || saved.Value != "" {
		t.Fatalf("unexpected saved metadata: %+v", saved)
	}

	var raw string
	if err := db.QueryRow(`SELECT value FROM named_secrets WHERE user_id = ? AND name = ?`, 9, "openai-prod").Scan(&raw); err != nil {
		t.Fatalf("raw query: %v", err)
	}
	if !codec.IsSealed(raw) || strings.Contains(raw, "sk-live-secret") {
		t.Fatalf("expected encrypted value at rest, got %q", raw)
	}

	value, ok, err := store.GetValue(ctx, 9, "openai-prod")
	if err != nil || !ok || value != "sk-live-secret" {
		t.Fatalf("GetValue: ok=%v value=%q err=%v", ok, value, err)
	}

	list, err := store.List(ctx, 9)
	if err != nil || len(list) != 1 || list[0].Value != "" || !list[0].HasValue {
		t.Fatalf("list should never expose values: %+v err=%v", list, err)
	}

	// Blank value preserves existing ciphertext.
	updated, err := store.Upsert(ctx, 9, persistence.NamedSecret{
		Name:        "openai-prod",
		Description: "updated desc",
	}, "")
	if err != nil {
		t.Fatalf("update description: %v", err)
	}
	if updated.Description != "updated desc" {
		t.Fatalf("expected description update, got %+v", updated)
	}
	value, ok, err = store.GetValue(ctx, 9, "openai-prod")
	if err != nil || !ok || value != "sk-live-secret" {
		t.Fatalf("value should be preserved: ok=%v value=%q err=%v", ok, value, err)
	}
}

func TestMemNamedSecretsStoreRequiresValueOnCreate(t *testing.T) {
	t.Parallel()
	store := NewMemoryNamedSecretsStore()
	_, err := store.Upsert(context.Background(), 1, persistence.NamedSecret{Name: "x"}, "")
	if err == nil {
		t.Fatal("expected value required error")
	}
}
