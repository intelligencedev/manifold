package agentd

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/tools"
	tooldiscovery "manifold/internal/tools/discovery"
)

// toolCell is what one fresh run view does with one tool name.
type toolCell struct {
	schema, search, dispatch, delegate bool
}

// TestToolPolicyMatrix pins the visibility and call-time decisions that
// docs/migration/tool-policy.md describes. Each column uses a fresh run view,
// so a search in one column cannot promote a tool for another.
func TestToolPolicyMatrix(t *testing.T) {
	t.Parallel()
	base := tools.NewRegistry()
	for _, name := range []string{"file_read", "run_cli", "browser", "ask_agent"} {
		base.Register(staticTool{name: name, description: name + " tool"})
	}
	base.Register(mcpStaticTool{staticTool{name: "srv_lookup", description: "srv lookup tool"}})
	index := tooldiscovery.NewToolIndex(base.Schemas())

	y, n := true, false
	type row = map[string]toolCell
	for _, tc := range []struct {
		name    string
		enabled bool
		index   *tooldiscovery.ToolIndex
		allow   []string
		want    row
	}{
		// Delegation is an engine capability: with tools off the model is
		// offered nothing, but an agent call it emits anyway still runs
		// (open decision in tool-policy.md, pinned by tests/desktop).
		{"disabled", false, index, nil, row{
			"file_read": {n, n, n, y}, "run_cli": {n, n, n, y}, "browser": {n, n, n, y}, "ask_agent": {n, n, n, y}, "srv_lookup": {n, n, n, y},
		}},
		{"filtered, no allowlist", true, nil, nil, row{
			"file_read": {y, n, y, y}, "run_cli": {y, n, y, y}, "browser": {y, n, y, y}, "ask_agent": {y, n, y, y}, "srv_lookup": {y, n, y, y},
		}},
		{"filtered, allowlist", true, nil, []string{"file_read"}, row{
			"file_read": {y, n, y, y}, "run_cli": {n, n, n, n}, "browser": {n, n, n, n}, "ask_agent": {n, n, n, n}, "srv_lookup": {n, n, n, n},
		}},
		// MCP tools start inactive. Search finds them and direct dispatch
		// runs them; activation only controls the schema list.
		{"discovery, no allowlist", true, index, nil, row{
			"file_read": {y, y, y, y}, "run_cli": {y, y, y, y}, "browser": {y, y, y, y}, "ask_agent": {y, y, y, y}, "srv_lookup": {n, y, y, n},
		}},
		// The allowlist is only the starting set. Search reaches every
		// other tool except browser, ordinary tools dispatch without
		// activation, and agent tools need activation first.
		{"discovery, allowlist", true, index, []string{"file_read"}, row{
			"file_read": {y, y, y, y}, "run_cli": {n, y, y, n}, "browser": {n, n, n, n}, "ask_agent": {n, y, n, n}, "srv_lookup": {n, y, y, n},
		}},
		{"discovery, allowlist with browser", true, index, []string{"file_read", "browser"}, row{
			"file_read": {y, y, y, y}, "run_cli": {n, y, y, n}, "browser": {y, y, y, y}, "ask_agent": {n, y, n, n}, "srv_lookup": {n, y, y, n},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			view := func() tools.Registry {
				return tools.ForRun(agentToolRegistry(base, tc.index, tc.enabled, tc.allow, 0, false))
			}
			got := row{}
			for name := range tc.want {
				var cell toolCell
				cell.schema = slices.Contains(tools.SchemaNames(view()), name)
				search, err := view().Dispatch(t.Context(), "tool_search", json.RawMessage(fmt.Sprintf(`{"names":[%q]}`, name)))
				require.NoError(t, err)
				cell.search = strings.Contains(string(search), `"`+name+`"`)
				out, err := view().Dispatch(t.Context(), name, json.RawMessage(`{}`))
				require.NoError(t, err)
				cell.dispatch = !strings.Contains(string(out), `"error"`)
				cell.delegate = tools.AllowsDelegation(view(), name)
				got[name] = cell
			}
			require.Equal(t, tc.want, got)
		})
	}
}
