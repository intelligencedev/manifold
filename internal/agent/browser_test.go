package agent

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/browser"
	"manifold/internal/llm"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/tools"
	"manifold/internal/tools/multitool"
)

type scriptedBrowser struct{ released int }

func (b *scriptedBrowser) Execute(_ context.Context, _ browser.Binding, _ browser.Command, _ string) (browser.Output, error) {
	return browser.Output{Observation: browser.Observation{Text: "fixture-only observation"}, PNG: []byte("private pixels")}, nil
}
func (b *scriptedBrowser) Verify(context.Context, browser.Binding, string) (bool, error) {
	return false, browser.Denied
}
func (b *scriptedBrowser) Release(string) { b.released++ }
func TestBrowserManagedTurn(t *testing.T) {
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "test.sqlite"), WAL: true})
	require.NoError(t, err)
	defer db.Close()
	d := &scriptedBrowser{}
	svc, err := browser.New(t.Context(), db, d, make([]byte, 32))
	require.NoError(t, err)
	const origin = "https://fixture.invalid"
	chat, err := browser.NewChat(svc, []string{origin})
	require.NoError(t, err)
	defer chat.Close()
	reg := tools.NewRegistryWithLogging(true)
	reg.Register(chat)
	schema := reg.Schemas()[0]
	require.Equal(t, []string{"action"}, schema.Parameters["required"])
	props := schema.Parameters["properties"].(map[string]any)
	require.Contains(t, props, "values")
	require.NotContains(t, props, "output_attr")
	reg.Register(multitool.NewParallel(reg))
	for i, stream := range []bool{false, true, false, false} {
		require.NoError(t, chat.Arm(0, "session", "project", origin))
		provider := &harnessScriptedProvider{responses: []llm.Message{
			{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "capture", Name: "browser", Args: []byte(`{"action":"capture"}`)}}},
			{Role: "assistant", Content: "done"},
		}}
		if i == 2 {
			provider.responses[0].ToolCalls[0] = llm.ToolCall{ID: "capture", Name: "multi_tool_use_parallel", Args: []byte(`{"tool_uses":[{"recipient_name":"functions.browser","parameters":{"action":"capture"}},{"recipient_name":"functions.browser","parameters":{"action":"open","url":"https://other.invalid"}}]}`)}
		}
		cp := newMapRunCheckpointer()
		engine := &Engine{Checkpointer: cp, Tools: reg, LLM: provider, MaxSteps: 3, SessionID: "session", ProjectID: "project", AgentRole: "orchestrator"}
		if i == 3 {
			engine.HarnessEnabled = true
		}
		var events []llm.Message
		engine.OnTurnMessage = func(msg llm.Message) { events = append(events, msg) }
		var snapshots []LLMRequestSnapshot
		engine.OnLLMRequest = func(s LLMRequestSnapshot) { snapshots = append(snapshots, s) }
		run := engine.Run
		if stream {
			run = engine.RunStream
			provider.streamResponses = []harnessStreamResponse{{ToolCalls: provider.responses[0].ToolCalls}, {Deltas: []string{"done"}}}
		}
		_, err = run(t.Context(), "Inspect", nil)
		require.NoError(t, err)
		if stream {
			provider.calls = provider.streamCalls
		}
		require.Len(t, provider.calls, 2)
		require.Len(t, snapshots, 1)
		seen := false
		for _, msg := range provider.calls[1] {
			if msg.ToolID == "capture" {
				require.Len(t, msg.Images, 1, msg.Content)
				require.Equal(t, "private pixels", string(msg.Images[0].Data))
				require.NotContains(t, msg.Content, "png_base64")
				require.Contains(t, msg.Content, "fixture-only observation")
				require.Contains(t, msg.Content, "evidence")
				if i == 2 {
					require.Contains(t, msg.Content, "browser_access_denied")
				}
				seen = true
			}
		}
		require.True(t, seen)
		require.NotEmpty(t, events)
		for _, m := range events {
			require.Empty(t, m.Images)
			require.NotContains(t, m.Content, "fixture-only observation")
			for _, call := range m.ToolCalls {
				require.NotContains(t, string(call.Args), "other.invalid")
			}
		}
		for _, raw := range cp.data {
			require.NotContains(t, string(raw), "other.invalid")
			require.NotContains(t, string(raw), "fixture-only observation")
			require.NotContains(t, string(raw), "cHJpdmF0ZSBwaXhlbHM=")
		}
		require.Equal(t, i+1, d.released)
		require.Empty(t, chat.Status(0, "session", "project").Origin)
		var n int
		require.NoError(t, db.QueryRow("SELECT count(*) FROM browser_evidence").Scan(&n))
		require.Zero(t, n)
	}
}
