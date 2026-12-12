package agentd

import (
	"encoding/json"
	"testing"

	"manifold/internal/agent"
)

func TestProviderRequestTokenMetricsPayload(t *testing.T) {
	estimate := agent.RequestTokenEstimates{Schemas: 10, Arguments: 20, FreshResults: 30, ReplayedResults: 40, CompactionSavings: 50}
	b, err := json.Marshal(buildChatContextMetricsPayload(agent.ContextMetrics{Phase: "pre_model", RequestTokens: &estimate}))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Request map[string]int `json:"request_token_estimates"`
	}
	if err = json.Unmarshal(b, &payload); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int{"tool_schemas": 10, "tool_arguments": 20, "fresh_tool_results": 30, "replayed_tool_results": 40, "saved_tool_result_tokens": 50} {
		if payload.Request[key] != want {
			t.Errorf("%s = %d, want %d", key, payload.Request[key], want)
		}
	}
}
