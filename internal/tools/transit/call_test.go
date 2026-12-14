package transit

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/auth"
	"manifold/internal/persistence/databases"
	"manifold/internal/tools"
	transitdomain "manifold/internal/transit"
)

func TestTransitToolsStayWithTheCaller(t *testing.T) {
	t.Parallel()
	service := transitdomain.NewService(transitdomain.ServiceConfig{Store: databases.NewMemoryTransitStore()})
	reg := tools.NewRegistry()
	for _, tool := range []tools.Tool{
		NewCreateTool(service), NewGetTool(service), NewUpdateTool(service), NewDeleteTool(service),
		NewSearchTool(service), NewDiscoverTool(service), NewListKeysTool(service), NewListRecentTool(service),
	} {
		reg.Register(tool)
	}
	mine, theirs := auth.WithUser(t.Context(), &auth.User{ID: 1}), auth.WithUser(t.Context(), &auth.User{ID: 2})
	call := func(ctx context.Context, name, args string) string {
		t.Helper()
		payload, err := reg.Dispatch(ctx, name, json.RawMessage(args))
		require.NoError(t, err)
		return string(payload)
	}

	created := call(mine, "transit_create", `{"items":[{"keyName":"plan/release","description":"Release plan","value":"ship on friday"},{"keyName":"notes/a","description":"Note","value":"lunch"}]}`)
	require.Contains(t, created, `"createdBy":1`)
	require.Contains(t, call(mine, "transit_get", `{"keys":["plan/release"]}`), "ship on friday")
	require.Contains(t, call(mine, "transit_search", `{"query":"friday"}`), "ship on friday")
	require.NotContains(t, call(mine, "transit_discover", `{"query":"Release"}`), `"value":`, "discovery returns metadata, not the record")
	require.Contains(t, call(mine, "transit_list_keys", `{"prefix":"plan/"}`), "plan/release")
	require.NotContains(t, call(mine, "transit_list_keys", `{"prefix":"plan/"}`), "notes/a")

	require.Contains(t, call(mine, "transit_update", `{"keyName":"plan/release","value":"ship on monday","ifVersion":1}`), `"version":2`)
	require.Contains(t, call(mine, "transit_update", `{"keyName":"plan/release","value":"lost","ifVersion":1}`), `"ok":false`, "a stale writer is refused")
	recent := call(mine, "transit_list_recent", `{"limit":1}`)
	require.Contains(t, recent, "plan/release")
	require.NotContains(t, recent, "notes/a")

	for name, args := range map[string]string{
		"transit_get": `{"keys":["plan/release"]}`, "transit_search": `{"query":"monday"}`, "transit_discover": `{"query":"Release"}`,
		"transit_list_keys": `{}`, "transit_list_recent": `{}`,
	} {
		require.NotContains(t, call(theirs, name, args), "plan/release", "%s leaked to another user", name)
	}
	_ = call(theirs, "transit_delete", `{"keys":["plan/release"]}`)
	require.Contains(t, call(mine, "transit_get", `{"keys":["plan/release"]}`), "ship on monday")
	require.JSONEq(t, `{"ok":true}`, call(mine, "transit_delete", `{"keys":["plan/release"]}`))
	require.NotContains(t, call(mine, "transit_get", `{"keys":["plan/release"]}`), "monday")

	for _, schema := range reg.Schemas() {
		require.Contains(t, call(mine, schema.Name, `[]`), `"ok":false`, schema.Name)
	}
}
