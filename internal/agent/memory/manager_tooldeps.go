package memory

import (
	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/persistence"
)

func adjustIndexForToolDeps(msgs []persistence.ChatMessage, start, cut int) int {
	if cut <= start || cut >= len(msgs) {
		return cut
	}
	decoded := make([]llm.Message, len(msgs)-start)
	for i, msg := range msgs[start:] {
		decoded[i] = storedContextMessage(msg)
	}
	return start + budget.ToolSafeCut(decoded, 0, cut-start)
}
