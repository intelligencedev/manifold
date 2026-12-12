package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"manifold/internal/llm"
	"manifold/internal/tools"
)

const diagnostic = "build: exact λ error [E37] at src/a.go:81"

type noisyTool struct{ calls int }

func (*noisyTool) Name() string { return "build_test_fixture" }
func (*noisyTool) JSONSchema() map[string]any {
	return map[string]any{"name": "build_test_fixture", "description": "Return fixture output", "parameters": map[string]any{"type": "object"}}
}
func (t *noisyTool) Call(context.Context, json.RawMessage) (any, error) {
	t.calls++
	return map[string]any{"exit_code": 37, "stderr": strings.Repeat("x", 5000) + diagnostic + strings.Repeat("z", 5000)}, nil
}

type recoveryProvider struct {
	calls int
}

func (p *recoveryProvider) Chat(_ context.Context, msgs []llm.Message, schemas []llm.ToolSchema, _ string) (llm.Message, error) {
	p.calls++
	call := func(id, name, args string) llm.Message {
		return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: id, Name: name, Args: json.RawMessage(args)}}}
	}
	switch p.calls {
	case 1:
		return call("build", "build_test_fixture", "{}"), nil
	case 2:
		return call("check", "lookup", "{}"), nil
	case 3:
		var compact, advertised bool
		for _, m := range msgs {
			if m.ToolID == "build" {
				compact = strings.Contains(m.Content, "exit_code=37") && len(m.Content) < 1024
			}
		}
		for _, s := range schemas {
			if s.Name == resultReadName {
				advertised = true
			}
		}
		if !compact || !advertised {
			return llm.Message{}, errors.New("missing compact build result or recovery schema")
		}
		return call("recover", resultReadName, `{"call_id":"build","offset":4800}`), nil
	default:
		for _, m := range msgs {
			if m.ToolID == "recover" && strings.Contains(m.Content, diagnostic) {
				return llm.Message{Role: "assistant", Content: diagnostic}, nil
			}
		}
		return llm.Message{}, errors.New("original error unavailable")
	}
}
func (p *recoveryProvider) ChatStream(ctx context.Context, msgs []llm.Message, s []llm.ToolSchema, model string, h llm.StreamHandler) error {
	m, err := p.Chat(ctx, msgs, s, model)
	if err != nil {
		return err
	}
	for _, tc := range m.ToolCalls {
		h.OnToolCall(tc)
	}
	if m.Content != "" {
		h.OnDelta(m.Content)
	}
	return nil
}
func TestSpecialistRecoversExactError(t *testing.T) {
	for _, mode := range []string{"chat", "stream", "harness"} {
		t.Run(mode, func(t *testing.T) {
			reg := tools.NewRegistry()
			build := &noisyTool{}
			reg.Register(build)
			count := 0
			reg.Register(countingTool{calls: &count})
			provider := &recoveryProvider{}
			e := &Engine{Tools: reg, LLM: provider, MaxSteps: 6, ToolOutputTokenLimit: 512, HarnessEnabled: mode == "harness"}
			saved := 0
			e.OnContextMetrics = func(m ContextMetrics) {
				if m.RequestTokens != nil && m.RequestTokens.Schemas > 0 && m.RequestTokens.Arguments > 0 && m.RequestTokens.ReplayedResults > 0 {
					saved += m.RequestTokens.CompactionSavings
				}
			}
			run := e.Run
			if mode == "stream" {
				run = e.RunStream
			}
			got, err := run(context.Background(), "recover diagnostic", nil)
			if err != nil || got != diagnostic || build.calls != 1 || saved <= 0 {
				t.Fatalf("result=%q err=%v builds=%d savings=%d", got, err, build.calls, saved)
			}
		})
	}
}
func TestArchivedResultRestoredOnToolCheckpointReplay(t *testing.T) {
	e := &Engine{Checkpointer: newMapRunCheckpointer(), ToolOutputTokenLimit: 128}
	tc := llm.ToolCall{ID: "build", Name: "run_cli"}
	ctx := newResultContext(context.Background())
	msg := e.toolResultMessage(ctx, tc, []byte(strings.Repeat("a", 5000)+diagnostic))
	if err := e.saveCheckpoint(ctx, toolCheckpointKey(1, tc.ID), msg); err != nil {
		t.Fatal(err)
	}
	resumed := newResultContext(context.Background())
	if _, ok := e.checkpointedToolResult(resumed, 1, tc); !ok {
		t.Fatal("missing tool checkpoint")
	}
	r, ok := archiveFrom(resumed).get("build")
	if !ok || !strings.HasSuffix(r.Text, diagnostic) {
		t.Fatal("lost original on resume")
	}
	if _, ok := archiveFrom(newResultContext(context.Background())).get("build"); ok {
		t.Fatal("original crossed run boundary")
	}
}
