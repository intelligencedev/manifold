// Package budget provides defensive context-window enforcement helpers used
// just before dispatching a request to an LLM provider.
//
// The helpers here intentionally do not perform LLM-based summarization: they
// only truncate individual oversized messages (typically tool outputs that
// returned a very large blob) and, if necessary, drop the oldest non-essential
// messages so the request fits within the target model's effective context.
//
// Higher-level summarization (chat memory roll-ups, evolving memory) lives in
// internal/agent/memory and runs before the engine loop. This package is the
// last line of defense for callers that don't go through that path
// (specialists, sub-agents, tool-driven follow-ups) or for cases where a
// single tool turn returned more tokens than any prior summarization budget
// anticipated.
package budget

import (
	"strings"

	"manifold/internal/llm"
)

// DefaultReserveBuffer mirrors the engine/memory reserve buffer used to leave
// room for output tokens when no caller-specific value is provided.
const DefaultReserveBuffer = 25_000

// DefaultPerMsgRunes is the per-message rune cap used as a fallback when the
// caller does not provide one. It is intentionally generous; the goal is only
// to clip pathological tool blobs (multi-megabyte dumps), not normal content.
const DefaultPerMsgRunes = 64_000

// OmittedToolResult replaces a tool result evicted to fit the context window.
// The result message stays so its tool call remains answered, and the model
// can see the output was dropped rather than never produced.
const OmittedToolResult = "[tool result omitted to fit the context window]"

// Fit enforces a context budget on msgs (returns a new slice; does not mutate
// the input). It performs three passes:
//
//  1. Truncate the content of any individual user/assistant message whose rune
//     length exceeds perMsgRunes. Tool results are skipped: they are bounded
//     exactly once at creation time by ClipToolOutput, and clipping them again
//     here would be a second silent truncation layer. Truncation keeps the head
//     and tail of normal messages, but trims the head of the final user message
//     so prepended runtime context is sacrificed before the current request.
//  2. If the total estimated token count still exceeds (ctxWindow -
//     reserveBuffer), evict the oldest history until it fits, preserving the
//     leading system message (if any) and the last user message. Providers
//     reject a tool result without its call and a call without its results,
//     so tool pairs are never split: the oldest tool results are first
//     replaced with OmittedToolResult, one at a time, and an assistant
//     message with tool calls is dropped together with its results only once
//     all of them are already omitted.
//  3. As a final fallback, hard-truncate the head of the protected last user
//     message if the fixed input leaves room for text. Runtime context is commonly prepended
//     to that message, so trimming from the head preserves the current request
//     at the tail before sacrificing user text.
//
// Token estimation is heuristic (rune-count / 4 + 1 per message, plus tool-call
// names and arguments). It will
// under-estimate for some tokenizers, so callers that talk to small-context
// servers should pass a conservative reserveBuffer.
//
// If ctxWindow <= 0 the function only applies the per-message truncation and
// returns. If perMsgRunes <= 0 the per-message truncation step is skipped.
func Fit(msgs []llm.Message, ctxWindow, reserveBuffer, perMsgRunes int) []llm.Message {
	protectedPrefixEnd := 0
	if len(msgs) > 0 && msgs[0].Role == "system" {
		protectedPrefixEnd = 1
	}
	return FitWithProtectedPrefix(msgs, protectedPrefixEnd, ctxWindow, reserveBuffer, 0, perMsgRunes)
}

// FitWithProtectedPrefix is Fit with an explicit prefix that must not be
// dropped during the oldest-message eviction pass. Callers use this for
// cache-boundary prompt layouts where static messages must remain before
// conversation/tool history. overheadTokens is request content sent outside
// msgs, such as tool schemas; it is subtracted from the message budget.
func FitWithProtectedPrefix(msgs []llm.Message, protectedPrefixEnd, ctxWindow, reserveBuffer, overheadTokens, perMsgRunes int) []llm.Message {
	if len(msgs) == 0 {
		return msgs
	}
	if protectedPrefixEnd < 0 {
		protectedPrefixEnd = 0
	}
	if protectedPrefixEnd > len(msgs) {
		protectedPrefixEnd = len(msgs)
	}

	out := make([]llm.Message, len(msgs))
	copy(out, msgs)

	lastUser := -1
	for i := len(out) - 1; i >= protectedPrefixEnd; i-- {
		if out[i].Role == "user" {
			lastUser = i
			break
		}
	}

	if perMsgRunes > 0 {
		for i := range out {
			// Tool results are bounded exactly once, when the engine creates the
			// tool message (see ClipToolOutput). Re-clipping them here would add a
			// second, silent truncation layer and could corrupt paginated payloads
			// such as file_read. Whole-message eviction below still enforces the
			// context budget.
			if out[i].Role == "system" || out[i].Role == "tool" {
				continue
			}
			if i == lastUser {
				out[i].Content = truncateContentPreserveTail(out[i].Content, perMsgRunes)
				continue
			}
			out[i].Content = truncateContent(out[i].Content, perMsgRunes)
		}
	}

	if ctxWindow <= 0 {
		return out
	}

	reserveBuffer = EffectiveReserve(ctxWindow, reserveBuffer)
	budget := ctxWindow - reserveBuffer - max(overheadTokens, 0)
	if budget <= 0 {
		budget = ctxWindow / 2
	}

	// Account for each removed message once. Recounting the remaining
	// history on every eviction also decodes every surviving image again.
	total := EstimateTokens(out)
	for total > budget {
		stub, drop := nextEviction(out, protectedPrefixEnd, lastUser)
		if stub >= 0 {
			total -= estimateText(out[stub].Content) - estimateText(OmittedToolResult)
			out[stub].Content = OmittedToolResult
			continue
		}
		if len(drop) == 0 {
			break
		}
		kept := out[:0]
		newLastUser := -1
		for i, m := range out {
			if drop[i] {
				total -= EstimateMessageTokens(m)
				continue
			}
			if i == lastUser {
				newLastUser = len(kept)
			}
			kept = append(kept, m)
		}
		out, lastUser = kept, newLastUser
	}

	if total > budget && lastUser >= 0 {
		// The fixed prefix, images and schemas are not text we can shorten.
		// Invert the rune estimate instead of discarding an extra 64 tokens.
		user := &out[lastUser]
		available := estimateText(user.Content) - (total - budget)
		if available > 0 {
			user.Content = truncateContentPreserveTail(strings.TrimSpace(user.Content), 4*available-1)
		}
	}

	return out
}

// nextEviction picks the oldest evictable history at or after start. It
// returns either the index of a tool result to replace with OmittedToolResult,
// or the set of messages to drop: a single message, or an assistant message
// with tool calls together with every result answering them once those
// results are all omitted. It returns -1 and nil when nothing can be evicted.
// The last user message is never evicted.
func nextEviction(msgs []llm.Message, start, lastUser int) (int, map[int]bool) {
	for i := start; i < len(msgs); i++ {
		if i == lastUser {
			continue
		}
		m := msgs[i]
		switch {
		case m.Role == "tool":
			// Results are normally reached through their assistant message
			// below. Landing here means the call sits in the protected prefix
			// or is missing entirely.
			owner := toolCallOwner(msgs, i)
			if owner < 0 {
				return -1, map[int]bool{i: true}
			}
			if omittable(m) {
				return i, nil
			}
		case m.Role == "assistant" && len(m.ToolCalls) > 0:
			ids := make(map[string]bool, len(m.ToolCalls))
			for _, call := range m.ToolCalls {
				ids[call.ID] = true
			}
			unit := map[int]bool{i: true}
			for j := i + 1; j < len(msgs); j++ {
				if msgs[j].Role != "tool" || !ids[msgs[j].ToolID] {
					continue
				}
				if omittable(msgs[j]) {
					return j, nil
				}
				unit[j] = true
			}
			return -1, unit
		default:
			return -1, map[int]bool{i: true}
		}
	}
	return -1, nil
}

// omittable reports whether replacing a tool result with OmittedToolResult
// would make it smaller.
func omittable(m llm.Message) bool {
	return len([]rune(m.Content)) > len([]rune(OmittedToolResult))
}

// toolCallOwner returns the index of the assistant message that issued the
// tool call answered by msgs[i], or -1 if there is none.
func toolCallOwner(msgs []llm.Message, i int) int {
	for j := i - 1; j >= 0; j-- {
		if msgs[j].Role != "assistant" {
			continue
		}
		for _, call := range msgs[j].ToolCalls {
			if call.ID == msgs[i].ToolID {
				return j
			}
		}
	}
	return -1
}

// EstimateTokens returns a heuristic token count for a slice of messages. It
// matches the chars/4+1 heuristic used elsewhere in the codebase so behaviour
// is consistent across callers, and counts tool-call names and arguments.
func EstimateTokens(msgs []llm.Message) int {
	total := 0
	for _, m := range msgs {
		total += EstimateMessageTokens(m)
	}
	return total
}

func truncateContent(content string, limit int) string {
	if limit <= 0 {
		return content
	}
	runes := []rune(content)
	if len(runes) <= limit {
		return content
	}
	marker := []rune("\n[TRUNCATED]\n")
	if limit <= len(marker)+4 {
		return string(runes[:limit])
	}
	available := limit - len(marker)
	head := max(available*6/10, 1)
	tail := available - head
	if tail < 1 {
		tail = 1
		head = available - tail
	}
	return string(runes[:head]) + string(marker) + string(runes[len(runes)-tail:])
}

func truncateContentPreserveTail(content string, limit int) string {
	if limit <= 0 {
		return content
	}
	runes := []rune(content)
	if len(runes) <= limit {
		return content
	}
	const marker = "[TRUNCATED]\n"
	if limit <= len(marker) {
		return string(runes[len(runes)-limit:])
	}
	return marker + string(runes[len(runes)-limit+len(marker):])
}

func estimateText(text string) int {
	return max(1, llm.EstimateTokens(strings.TrimSpace(text)))
}

// EstimateMessageTokens includes text, tool-call metadata and opaque context.
func EstimateMessageTokens(m llm.Message) int {
	return estimateText(m.Content) + llm.EstimateNonTextTokens(m)
}
