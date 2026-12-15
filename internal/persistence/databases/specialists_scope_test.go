package databases

import (
	"manifold/internal/observability"
	"manifold/internal/persistence"
	"testing"
)

func TestSpecialistCredentialScope(t *testing.T) {
	for name, store := range map[string]persistence.SpecialistsStore{
		"memory": NewMemorySpecialistsStore(),
		"sqlite": NewSQLiteSpecialistsStoreWithCodec(openTestSQLite(t), testDatabaseSecretsCodec(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			for _, mode := range []string{"pause", "endpoint", "provider", "named", "replacement", "create"} {
				t.Run(mode, func(t *testing.T) {
					s := persistence.Specialist{Name: mode, Provider: "openai", BaseURL: "https://one.invalid/v1", APIKey: "original", ExtraHeaders: map[string]string{"Authorization": "original"}}
					if mode != "create" {
						if _, err := store.Upsert(ctx, 0, s); err != nil {
							t.Fatal(err)
						}
					}
					s.APIKey = observability.RedactedValue
					s.ExtraHeaders = map[string]string{"Authorization": observability.RedactedValue}
					wantKey, wantHeader := "", ""
					switch mode {
					case "pause":
						s.Paused = true
						wantKey, wantHeader = "original", "original"
					case "endpoint":
						s.BaseURL = "https://two.invalid/v1"
					case "provider":
						s.Provider = "local"
					case "named":
						s.APIKeySecret = "NEW"
					case "replacement":
						s.BaseURL = "https://two.invalid/v1"
						s.APIKey = "replacement"
						wantKey = s.APIKey
					}
					if _, err := store.Upsert(ctx, 0, s); err != nil {
						t.Fatal(err)
					}
					got, ok, err := store.GetByName(ctx, 0, s.Name)
					if err != nil || !ok {
						t.Fatalf("load updated specialist: found=%v err=%v", ok, err)
					}
					if got.APIKey != wantKey || got.ExtraHeaders["Authorization"] != wantHeader {
						t.Error("stored credential outside expected scope")
					}
				})
			}
		})
	}
}
