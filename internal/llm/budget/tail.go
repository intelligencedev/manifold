package budget

import (
	"strings"

	"manifold/internal/llm"
)

// ToolSafeCut moves the boundary back to keep tool calls with their results.
// start is the earliest boundary the caller is allowed to use.
func ToolSafeCut(msgs []llm.Message, start, cut int) int {
	if cut <= start || cut >= len(msgs) {
		return cut
	}
	owners := make(map[string]int)
	results := make([]int, len(msgs)-start)
	for i := start; i < len(msgs); i++ {
		msg := msgs[i]
		for _, call := range msg.ToolCalls {
			if id := strings.TrimSpace(call.ID); id != "" {
				owners[id] = i + 1
			}
		}
		if msg.Role == "tool" {
			results[i-start] = owners[strings.TrimSpace(msg.ToolID)]
		}
	}
	for i := len(msgs) - 1; i >= cut; i-- {
		if owner := results[i-start] - 1; owner >= start {
			cut = min(cut, owner)
		}
	}
	return cut
}
