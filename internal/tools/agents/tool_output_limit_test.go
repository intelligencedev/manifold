package agents

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"manifold/internal/agent"
)

func TestNestedEnginesInheritToolOutputTokenLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		limit int
	}{
		{name: "configured", limit: 50_000},
		{name: "disabled", limit: -1},
		{name: "default", limit: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			d := NewDelegator(nil, nil, nil, 5)
			d.SetToolOutputTokenLimit(tt.limit)
			eng := d.newEngine(delegateRunConfig{provider: &delegatorMemoryProvider{}}, agent.DelegateRequest{}, nil)
			assert.Equal(t, tt.limit, eng.ToolOutputTokenLimit, "delegated engine")

			call := NewAgentCallTool(nil, nil, nil)
			call.SetToolOutputTokenLimit(tt.limit)
			eng = call.newEngine(&delegatorMemoryProvider{}, agentCallArgs{})
			assert.Equal(t, tt.limit, eng.ToolOutputTokenLimit, "agent_call engine")
		})
	}
}
