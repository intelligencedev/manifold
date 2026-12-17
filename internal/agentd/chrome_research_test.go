package agentd

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"manifold/internal/agent"
	"manifold/internal/browser"
	"manifold/internal/config"
	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/specialists"
	"manifold/internal/tools"

	"github.com/stretchr/testify/require"
)

func TestChromeOnlyTurn(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"json", "stream", "durable", "legacy", "normal"} {
		t.Run(mode, func(t *testing.T) {
			var count atomic.Int32
			reg := tools.NewRegistry()
			reg.Register(browser.BrowserTool{})
			reg.Register(agentRunFunctionalTool{name: "web_fetch", call: func(context.Context, json.RawMessage) (any, error) { count.Add(1); return "fixture", nil }})
			calls := []llm.ToolCall{{Name: "web_fetch", ID: "blocked", Args: []byte("{}")}}
			provider := &agentRunScriptedProvider{
				responses:       []llm.Message{{Role: "assistant", ToolCalls: calls}, {Role: "assistant", Content: "finished"}},
				streamResponses: []agentRunStreamResponse{{ToolCalls: calls}, {Deltas: []string{"finished"}}},
			}
			chat := newPromptHandlerChatStore()
			a := newHarnessAgentRunTestApp(provider, reg, chat)
			a.cfg.Workdir = t.TempDir()
			a.cfg.Harness = config.HarnessConfig{}
			a.engine.HarnessEnabled = false
			a.setToolViews(nil, reg)
			a.specRegistry = specialists.NewRegistry(config.LLMClientConfig{}, nil, nil, reg)
			path := "/agent/run"
			body := `{"prompt":"check this","session_id":"chrome","chrome_only":true}`
			if mode == "legacy" {
				body = `{"prompt":"[connected-chrome-only] check this","session_id":"chrome"}`
			}
			if mode == "normal" {
				body = `{"prompt":"check this","session_id":"chrome"}`
			}
			handler := a.agentRunHandler()
			if mode == "durable" {
				path = "/api/chat/runs"
				a.durableStore = durable.NewMemoryStore()
				a.durableClient = durable.NewClient(a.durableStore)
				a.durableRegistry = durable.NewRegistry()
				a.registerDurableHandlers()
				handler = a.chatRunsHandler()
			}
			r := httptest.NewRequestWithContext(t.Context(), "POST", path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			if mode == "stream" {
				r.Header.Set("Accept", "text/event-stream")
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if mode == "durable" {
				require.Equal(t, 201, w.Code)
				worker := durable.NewWorker(a.durableStore, a.durableClient, a.durableRegistry, durable.WorkerOptions{WorkerID: "chrome"})
				require.NoError(t, worker.RunOnce(t.Context()))
				require.Empty(t, provider.streamResponses)
			} else {
				require.Equal(t, 200, w.Code)
				require.Contains(t, w.Body.String(), "finished")
			}
			if mode == "normal" {
				require.Equal(t, int32(1), count.Load())
			} else {
				require.Zero(t, count.Load())
			}
		})
	}
}
func TestChromeOnlyRejectsIncompatibleTargets(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ url, body string }{
		{"/agent/run?team=other", `{"prompt":"test","chrome_only":true}`},
		{"/agent/run?group=other", `{"prompt":"[connected-chrome-only] test"}`},
		{"/agent/run", `{"prompt":"test","chrome_only":true,"skill_id":"other"}`},
		{"/agent/run", `{"prompt":"test","chrome_only":true,"image":true}`},
	} {
		w := httptest.NewRecorder()
		_, ok := prepareChatTransport(w, httptest.NewRequest("POST", tc.url, strings.NewReader(tc.body)), chatTransportOptions{})
		require.False(t, ok)
		require.Equal(t, 400, w.Code)
	}
}

func TestChromeOnlyNoBrowserTool(t *testing.T) {
	t.Parallel()
	for _, reg := range []tools.Registry{nil, tools.NewRegistry()} {
		eng := &agent.Engine{Tools: reg}
		restrictChromeResearch(eng, chatRunRequest{ChromeOnly: true})
		require.Empty(t, tools.SchemaNames(eng.Tools))
	}
}
func TestChromeOnlyDurableReplay(t *testing.T) {
	t.Parallel()
	params := map[string]any{"request": map[string]any{"chrome_only": true, "prompt": "retain exact question"}}
	task, err := durableChatTaskParamsFromMap(params)
	require.NoError(t, err)
	require.True(t, chromeOnly(task.Request))
	require.Equal(t, "retain exact question", task.Request.Prompt)
	params["target"] = map[string]any{"team": "queued"}
	_, err = durableChatTaskParamsFromMap(params)
	require.Error(t, err)
}
