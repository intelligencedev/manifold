package agent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"manifold/internal/llm"

	"github.com/stretchr/testify/require"
)

func TestDelegationDeadline(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ask_agent", "delegate_to_team", "agent_call"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				for _, tc := range []struct {
					opts  string
					limit time.Duration
				}{
					{`"timeout_ms":4500`, 4500 * time.Millisecond},
					{`"timeout_seconds":2`, 2 * time.Second},
					{`"timeout_ms":6000,"timeout_seconds":2`, 2 * time.Second},
					{`"timeout_ms":60000`, 10 * time.Second},
					{`"timeout_ms":9223372036854775807`, 0},
					{`"timeout_seconds":-1`, 0},
				} {
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					agent, team := &captureDelegator{}, &captureTeamDelegator{}
					eng := Engine{Delegator: agent, TeamDelegator: team}
					before := time.Now()
					payload := eng.runDelegatedTool(ctx, llm.ToolCall{Name: name, Args: []byte(`{"team":"t","to":"a","prompt":"p",` + tc.opts + `}`)})
					child := agent.ctx
					if name == "delegate_to_team" {
						child = team.ctx
					}
					if tc.limit == 0 {
						require.Nil(t, child)
						require.Contains(t, string(payload), "invalid timeout")
					} else {
						require.NotNil(t, child)
						deadline, ok := child.Deadline()
						require.True(t, ok)
						require.Equal(t, before.Add(tc.limit), deadline)
						if tc.limit < 10*time.Second {
							require.ErrorIs(t, child.Err(), context.Canceled)
						}
						require.NoError(t, ctx.Err())
					}
					cancel()
				}
			})
		})
	}
}
