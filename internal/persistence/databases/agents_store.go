package databases

import (
	"encoding/json"

	"manifold/internal/persistence"
)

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

func decodeAgentHarness(data []byte) *persistence.AgentHarness {
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	var cfg persistence.AgentHarness
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil
	}
	return &cfg
}

func encodeAgentHarness(cfg *persistence.AgentHarness) []byte {
	if cfg == nil {
		return nil
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil
	}
	return data
}
