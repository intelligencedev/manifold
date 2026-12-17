package agentd

import (
	"encoding/json"
	"testing"

	"manifold/internal/config"
	"manifold/internal/specialists"
	"manifold/internal/tools"

	"github.com/stretchr/testify/require"
)

func TestAgentDiscoveryPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		enable  bool
		allow   []string
		browser bool
	}{
		{"disabled", false, nil, false},
		{"default", true, nil, true},
		{"custom", true, []string{"file_read"}, false},
		{"explicit", true, []string{"browser"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := tools.NewRegistry()
			for _, name := range []string{"browser", "file_read"} {
				base.Register(staticTool{name: name, description: name})
			}
			cfg := &config.Config{EnableTools: tc.enable, ToolAllowList: tc.allow}
			spec := specialists.NewRegistry(config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{Model: "fixture", APIKey: "dummy"}}, []config.SpecialistConfig{{Name: "researcher", Model: "fixture", EnableTools: tc.enable, AllowTools: tc.allow}}, nil, base)
			reg, index := applyToolDiscoveryPolicy(cfg, base, spec)
			a := &app{cfg: cfg, baseToolRegistry: base}
			a.setToolViews(index, reg)
			a.refreshOrchestratorToolRegistry()
			views := map[string]tools.Registry{"startup": reg, "reload": a.currentTools().registry, "chat": a.chatToolRegistry(tc.enable, tc.allow, nil)}
			if tc.enable {
				child, ok := spec.Get("researcher")
				require.True(t, ok)
				views["specialist"] = child.ToolsRegistry()
				if !tc.browser {
					require.NotContains(t, tools.DiscoveryCatalogNames(child.System), "browser")
				}
			}
			for name, view := range views {
				t.Run(name, func(t *testing.T) {
					current := tools.ForRun(view)
					if tc.enable {
						payload, err := current.Dispatch(t.Context(), "tool_search", json.RawMessage(`{"names":["browser"]}`))
						require.NoError(t, err)
						if !tc.browser {
							require.NotContains(t, string(payload), `"browser"`)
						}
					}
					tools.RestoreDiscovery(current, []string{"browser"})
					result, err := current.Dispatch(t.Context(), "browser", json.RawMessage(`{}`))
					if tc.browser {
						require.NoError(t, err)
						require.Contains(t, tools.SchemaNames(current), "browser")
					} else {
						require.NotContains(t, tools.SchemaNames(current), "browser")
						require.NoError(t, err)
						require.Contains(t, string(result), `"error"`)
					}
				})
			}
		})
	}
}
