package databases

import (
	"encoding/json"

	"manifold/internal/persistence"
	"manifold/internal/secrets"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewSpecialistsStore returns a Postgres-backed store if a pool is provided, otherwise an in-memory store.
func NewSpecialistsStore(pool *pgxpool.Pool) persistence.SpecialistsStore {
	if pool == nil {
		return &memSpecStore{m: map[int64]map[string]persistence.Specialist{}}
	}
	return &pgSpecStore{pool: pool}
}

func NewSpecialistsStoreWithCodec(pool *pgxpool.Pool, codec secrets.Codec) persistence.SpecialistsStore {
	if pool == nil {
		return &memSpecStore{m: map[int64]map[string]persistence.Specialist{}}
	}
	return &pgSpecStore{pool: pool, codec: codec}
}

func boolPtr(value bool) *bool {
	return &value
}

func nullableBool(value *bool) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableJSON(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

func decodeSpecialistHarness(data []byte) *persistence.SpecialistHarness {
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	var cfg persistence.SpecialistHarness
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil
	}
	return &cfg
}

func encodeSpecialistHarness(cfg *persistence.SpecialistHarness) []byte {
	if cfg == nil {
		return nil
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil
	}
	return data
}
