package llm

import "strings"

// ToolCallNames indexes assistant tool calls by their normalized IDs. Output
// handling must identify tools from the call, not from untrusted result text.
func ToolCallNames(messages []Message) map[string]string {
	names := make(map[string]string)
	for _, message := range messages {
		if message.Role != "assistant" {
			continue
		}
		for _, call := range message.ToolCalls {
			if id := strings.TrimSpace(call.ID); id != "" {
				names[id] = call.Name
			}
		}
	}
	return names
}
