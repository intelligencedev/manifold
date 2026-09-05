package budget

import (
	"fmt"
	"strings"
)

// DefaultToolOutputTokenLimit is the per-result token budget applied to tool
// output exactly once, when the tool message is created. It matches the limit
// used by comparable coding agents and is approximated at ApproxCharsPerToken.
const DefaultToolOutputTokenLimit = 10_000

// ApproxCharsPerToken is the rune-to-token heuristic shared by the tool output
// clip and EstimateTokens.
const ApproxCharsPerToken = 4

// ToolOutputCharBudget converts a token limit to the rune budget used by
// ClipToolOutput. A non-positive limit falls back to the default.
func ToolOutputCharBudget(tokenLimit int) int {
	if tokenLimit <= 0 {
		tokenLimit = DefaultToolOutputTokenLimit
	}
	return tokenLimit * ApproxCharsPerToken
}

// ClipToolOutput bounds a tool result to tokenLimit tokens (approximated in
// runes). Oversized content keeps its head and tail in equal parts and
// replaces the middle with a marker stating how much was removed, so the
// model sees both the start of the output and the trailing errors or summary
// lines that usually matter most. It reports whether anything was removed.
func ClipToolOutput(content string, tokenLimit int) (string, bool) {
	maxRunes := ToolOutputCharBudget(tokenLimit)
	out, removed := TruncateMiddle(content, maxRunes, func(removedRunes int) string {
		tokens := (removedRunes + ApproxCharsPerToken - 1) / ApproxCharsPerToken
		return fmt.Sprintf("\n…[~%d tokens truncated from the middle of this tool output; narrow the request or paginate to see more]…\n", tokens)
	})
	return out, removed > 0
}

// TruncateMiddle keeps at most maxRunes runes of content, split evenly between
// the head and the tail, and inserts marker(removedRunes) between them. It
// returns the possibly shortened string and the number of runes removed (0 when
// the content already fits). A non-positive maxRunes disables clipping.
func TruncateMiddle(content string, maxRunes int, marker func(removedRunes int) string) (string, int) {
	if maxRunes <= 0 {
		return content, 0
	}
	runes := []rune(content)
	if len(runes) <= maxRunes {
		return content, 0
	}
	head := maxRunes / 2
	tail := maxRunes - head
	removed := len(runes) - head - tail
	var b strings.Builder
	b.Grow(maxRunes + 96)
	b.WriteString(string(runes[:head]))
	if marker != nil {
		b.WriteString(marker(removed))
	}
	b.WriteString(string(runes[len(runes)-tail:]))
	return b.String(), removed
}
