package tools

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

type refreshingTool struct {
	promptCatalogTool
	refresh func()
}

func (t refreshingTool) JSONSchema() map[string]any {
	t.refresh()
	return t.promptCatalogTool.JSONSchema()
}

func TestRegistryRefreshSnapshot(t *testing.T) {
	t.Parallel()
	reg := NewRegistry()
	reg.Register(refreshingTool{promptCatalogTool: promptCatalogTool{name: "catalog"}, refresh: func() {
		reg.Unregister("before")
		reg.Register(promptCatalogTool{name: "after"})
	}})
	reg.Register(promptCatalogTool{name: "before", origin: ToolOriginMCP})
	require.Equal(t, []string{"catalog", "before"}, SchemaNames(reg))
	require.Equal(t, []string{"catalog", "after"}, SchemaNames(reg))
	require.Empty(t, Origin(reg, "before"))
	denied, err := reg.Dispatch(t.Context(), "before", nil)
	require.NoError(t, err)
	require.Contains(t, string(denied), "not found")
}

type refreshingCall struct {
	promptCatalogTool
	registry Registry
}

func (t refreshingCall) Call(context.Context, json.RawMessage) (any, error) {
	t.registry.Unregister(t.Name())
	return true, nil
}
func TestConcurrentRegistryRefresh(t *testing.T) {
	t.Parallel()
	reg := NewRegistry()
	reg.Register(refreshingCall{promptCatalogTool{name: "once"}, reg})
	payload, err := reg.Dispatch(t.Context(), "once", nil)
	require.NoError(t, err)
	require.JSONEq(t, "true", string(payload))
	require.Empty(t, SchemaNames(reg))
	reg.Register(promptCatalogTool{name: "stable"})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				_ = SchemaNames(reg)
				_ = Origin(reg, "changing")
				_ = ToolTitle(reg, "changing")
				if _, err := reg.Dispatch(t.Context(), "stable", nil); err != nil {
					t.Error(err)
				}
			}
		})
	}
	for range 50 {
		reg.Register(promptCatalogTool{name: "changing", origin: ToolOriginMCP})
		reg.Unregister("changing")
	}
	wg.Wait()
	require.Equal(t, []string{"stable"}, SchemaNames(reg))
}

func TestAllowsDelegationRespectsEachFilter(t *testing.T) {
	t.Parallel()
	base := NewRegistry()
	inner := NewFilteredRegistry(base, []string{"ask_agent"})
	outer := NewFilteredRegistry(NewOverlayRegistry(inner), []string{"delegate_to_team", "ask_agent"})
	if !AllowsDelegation(outer, "ask_agent") || AllowsDelegation(outer, "delegate_to_team") || AllowsDelegation(outer, "agent_call") {
		t.Fatal("delegation escaped the registry intersection")
	}
}
