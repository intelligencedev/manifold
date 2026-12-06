package memory

import (
	"context"
	"fmt"
	"strings"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
)

const (
	maxSummaryCalls  = 256
	maxSummaryRounds = 8
)

// SummarySection renders one message, including its complete tool calls, as text
// for a portable summary.
func SummarySection(msg llm.Message) string {
	var section strings.Builder
	fmt.Fprintf(&section, "Role: %s\n", msg.Role)
	if msg.ToolID != "" {
		fmt.Fprintf(&section, "Tool ID: %s\n", msg.ToolID)
	}
	for _, call := range msg.ToolCalls {
		fmt.Fprintf(&section, "[tool call %s] ID: %s args=%s\n", call.Name, call.ID, call.Args)
	}
	section.WriteString(msg.Content)
	return section.String()
}

// ReduceSummary submits every section in bounded prompts, then reduces the
// intermediate summaries in order. It returns an error if the reduction cannot
// complete within the context or call limits.
func ReduceSummary(ctx context.Context, sections []string, chunkLimit, promptLimit int, build func([]string) []llm.Message, count func(context.Context, []llm.Message) int, summarize func(context.Context, []llm.Message) (string, error)) (string, error) {
	if chunkLimit <= 0 {
		chunkLimit = maxSummarizeChunkSize
	}
	// Each intermediate result must leave room for the others in the merge.
	buildPrompt := build
	build = func(sections []string) []llm.Message {
		msgs := buildPrompt(sections)
		if len(msgs) > 0 {
			msgs[0].Content += fmt.Sprintf("\nKeep this compaction within approximately %d output tokens.", max(16, min(1_024, chunkLimit/4)))
		}
		return msgs
	}
	overhead := count(ctx, build(nil))
	chunkLimit = min(chunkLimit, promptLimit-overhead-4)
	if chunkLimit <= 0 || len(sections) == 0 {
		return "", fmt.Errorf("no room for summary material")
	}

	promptLimit = min(promptLimit, overhead+chunkLimit+4)
	calls := 0
	for range maxSummaryRounds {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		chunks, err := summaryBatches(ctx, sections, chunkLimit, promptLimit, build, count)
		if err != nil {
			return "", err
		}
		if calls+len(chunks) > maxSummaryCalls {
			return "", fmt.Errorf("summary exceeded %d calls", maxSummaryCalls)
		}
		next := make([]string, 0, len(chunks))
		for _, prompt := range chunks {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			result, err := summarize(ctx, prompt)
			if err != nil {
				return "", fmt.Errorf("summarize conversation: %w", err)
			}
			calls++
			result = strings.TrimSpace(result)
			if result == "" {
				return "", fmt.Errorf("empty summary returned")
			}
			if llm.EstimateTokens(result) > promptLimit-overhead {
				return "", fmt.Errorf("summary response exceeds its available context")
			}
			next = append(next, result)
		}
		if len(next) == 1 && llm.EstimateTokens(next[0]) <= chunkLimit {
			return next[0], nil
		}
		if summaryMaterialTokens(next) >= summaryMaterialTokens(sections) {
			return "", fmt.Errorf("summary reduction did not shrink its input")
		}
		sections = next
	}
	return "", fmt.Errorf("summary reduction exceeded %d rounds", maxSummaryRounds)
}

func summaryMaterialTokens(sections []string) int {
	total := 0
	for _, section := range sections {
		total += llm.EstimateTokens(section)
	}
	return total
}

func summaryBatches(ctx context.Context, sections []string, chunkLimit, promptLimit int, build func([]string) []llm.Message, count func(context.Context, []llm.Message) int) ([][]llm.Message, error) {
	var batches [][]llm.Message
	var current []string
	remaining := chunkLimit
	appendPrompt := func() ([][]llm.Message, error) {
		return fitSummaryBatch(ctx, batches, strings.Join(current, "\n\n"), promptLimit, build, count)
	}
	for _, section := range sections {
		runes := []rune(section)
		for len(runes) > 0 {
			size := min(len(runes), max(1, (chunkLimit-1)*budget.ApproxCharsPerToken))
			text := string(runes[:size])
			tokens := llm.EstimateTokens(text) + 1
			if len(current) > 0 && tokens > remaining {
				var err error
				batches, err = appendPrompt()
				if err != nil {
					return nil, err
				}
				current = current[:0]
				remaining = chunkLimit
			}
			current = append(current, text)
			remaining -= tokens
			runes = runes[size:]
		}
	}
	if len(current) > 0 {
		return appendPrompt()
	}
	return batches, nil
}

func fitSummaryBatch(ctx context.Context, batches [][]llm.Message, material string, limit int, build func([]string) []llm.Message, count func(context.Context, []llm.Message) int) ([][]llm.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(batches) >= maxSummaryCalls {
		return nil, fmt.Errorf("summary exceeded %d input batches", maxSummaryCalls)
	}
	prompt := build([]string{material})
	if count(ctx, prompt) <= limit {
		return append(batches, prompt), nil
	}
	runes := []rune(material)
	if len(runes) < 2 {
		return nil, fmt.Errorf("summary prompt exceeds its context")
	}
	mid := len(runes) / 2
	left, err := fitSummaryBatch(ctx, batches, string(runes[:mid]), limit, build, count)
	if err != nil {
		return nil, err
	}
	return fitSummaryBatch(ctx, left, string(runes[mid:]), limit, build, count)
}
