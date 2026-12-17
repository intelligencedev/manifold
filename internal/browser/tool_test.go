package browser

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func toolActions(t *testing.T, schema map[string]any) []string {
	t.Helper()
	props := schema["parameters"].(map[string]any)["properties"].(map[string]any)
	return props["action"].(map[string]any)["enum"].([]string)
}

func TestBrowserToolSchemaListsOnlyConfiguredBrowsers(t *testing.T) {
	t.Parallel()
	none := BrowserTool{}.JSONSchema()
	assert.Equal(t, "browser", BrowserTool{}.Name())
	assert.Equal(t, "browser", none["name"])
	assert.Empty(t, toolActions(t, none))
	assert.Empty(t, none["description"])

	safari := BrowserTool{Safari: &SafariSessions{}}.JSONSchema()
	assert.Equal(t, []string{"safari_count_tabs", "safari_count_windows"}, toolActions(t, safari))
	assert.Contains(t, safari["description"], "Never request a code in chat")

	for _, drafts := range []bool{false, true} {
		schema := BrowserTool{Chrome: &Chrome{drafts: drafts}}.JSONSchema()
		actions := toolActions(t, schema)
		assert.Contains(t, actions, "chrome_open")
		assert.Contains(t, actions, "chrome_extract")
		assert.Equal(t, drafts, strings.Contains(strings.Join(actions, ","), "chrome_fill"))
		assert.Equal(t, drafts, strings.Contains(strings.Join(actions, ","), "chrome_select"))
		props := schema["parameters"].(map[string]any)["properties"].(map[string]any)
		assert.Contains(t, props, "tab")
		desc := schema["description"].(string)
		assert.Contains(t, desc, "explicit chat approval")
		assert.Contains(t, desc, strings.TrimSpace(ChromeReadingGuide))
		assert.Equal(t, strings.TrimSpace(desc), desc)
	}
}

func TestBrowserToolRoutesActions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		tool BrowserTool
		raw  string
		err  error
	}{
		{"nothing configured", BrowserTool{}, `{"action":"observe"}`, Invalid},
		{"malformed", BrowserTool{Safari: &SafariSessions{}}, `{"action":`, Invalid},
		{"oversized", BrowserTool{}, `{"action":"observe","pad":"` + strings.Repeat("x", 64<<10) + `"}`, Invalid},
		// Safari only answers the exact count request, so extra fields
		// cannot smuggle arguments into it.
		{"safari count without a turn", BrowserTool{Safari: &SafariSessions{}}, ` { "action" : "safari_count_tabs" } `, Denied},
		{"safari with extra field", BrowserTool{Safari: &SafariSessions{}}, `{"action":"safari_count_tabs","url":"https://x.test"}`, Invalid},
		{"safari not configured", BrowserTool{}, `{"action":"safari_count_windows"}`, Invalid},
		{"chrome not paired", BrowserTool{Chrome: &Chrome{}}, `{"action":"chrome_observe"}`, Denied},
		{"chrome tool ignores managed actions", BrowserTool{Chrome: &Chrome{}}, `{"action":"observe"}`, Invalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := tc.tool.Call(t.Context(), json.RawMessage(tc.raw))
			require.ErrorIs(t, err, tc.err)
			assert.Nil(t, out)
		})
	}
}
