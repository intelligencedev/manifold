package agent

import (
	"context"
	"fmt"
	"slices"

	"manifold/internal/llm"
)

const expiredBrowserResult = `{"error":"stale_browser_binding","reason":"observation expired; obtain fresh consent"}`

const preparedContextCheckpointKey = "prepared_context"

func assistantCheckpointKey(step int) string {
	return fmt.Sprintf("assistant:%d", step)
}

func toolCheckpointKey(step int, toolCallID string) string {
	return fmt.Sprintf("tool:%d:%s", step, toolCallID)
}

func finalCheckpointKey() string {
	return "final_result"
}

func (e *Engine) loadCheckpoint(ctx context.Context, key string, target any) (bool, error) {
	if e == nil || e.Checkpointer == nil {
		return false, nil
	}
	return e.Checkpointer.Load(ctx, key, target)
}

func (e *Engine) saveCheckpoint(ctx context.Context, key string, value any) error {
	if e == nil || e.Checkpointer == nil {
		return nil
	}
	if msg, ok := value.(llm.Message); ok && msg.Role == "assistant" {
		value = browserSafeEvent(msg)
	}
	return e.Checkpointer.Save(ctx, key, value)
}

func (e *Engine) loadPreparedContext(ctx context.Context) ([]llm.Message, bool, error) {
	var msgs []llm.Message
	found, err := e.loadCheckpoint(ctx, preparedContextCheckpointKey, &msgs)
	return privateBrowserHistory(msgs), found, err
}

func (e *Engine) savePreparedContext(ctx context.Context, msgs []llm.Message) error {
	if e.Checkpointer == nil {
		return nil
	}
	return e.saveCheckpoint(ctx, preparedContextCheckpointKey, privateBrowserHistory(msgs))
}

// BrowserEvidence is local-only. Match tool IDs as well so a decoded
// transcript cannot reintroduce an old observation on restart.
func hasBrowserHistory(msgs []llm.Message) bool {
	for _, m := range msgs {
		if m.BrowserEvidence {
			return true
		}
		for _, tc := range m.ToolCalls {
			if browserCall(tc.Name, tc.Args) {
				return true
			}
		}
	}
	return false
}

func privateBrowserHistory(msgs []llm.Message) []llm.Message {
	if !hasBrowserHistory(msgs) {
		return msgs
	}
	out := slices.Clone(msgs)
	private := make(map[string]bool)
	for i, m := range out {
		for _, tc := range m.ToolCalls {
			private[tc.ID] = browserCall(tc.Name, tc.Args)
		}
		if m.Role == "tool" && private[m.ToolID] {
			m.BrowserEvidence = true
		}
		out[i] = browserSafeEvent(m)
	}
	return out
}
