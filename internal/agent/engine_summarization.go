package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/prompts"
	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/observability"
)

func (e *Engine) consumeSkipInitialSummarization() bool {
	if !e.SkipInitialSummarization {
		return false
	}
	e.SkipInitialSummarization = false
	return true
}

func (e *Engine) maybeSummarize(ctx context.Context, msgs []llm.Message) []llm.Message {
	if len(msgs) == 0 {
		return msgs
	}

	cfg := e.summaryBudget()
	// The next model request also carries the tool schemas.
	inputTokens := e.countMessagesTokens(ctx, msgs) + llm.EstimateToolSchemaTokens(e.toolSchemas())
	if inputTokens <= cfg.tokenBudget {
		return msgs
	}
	logSummarizationTriggered(ctx, msgs, inputTokens, cfg)

	start := cacheBoundaryPrefixEnd(msgs)
	prefix := make([]llm.Message, start)
	copy(prefix, msgs[:start])
	recent := e.recentSummaryTail(ctx, msgs, start, cfg)
	cutIndex := e.summaryCutIndex(msgs, start, recent)
	recent = msgs[cutIndex:]
	toSummarize := msgs[start:cutIndex]
	if !hasUnsummarizedHistory(toSummarize) {
		// Only an earlier summary sits before the kept tail. Summarizing it
		// again cannot shrink the request and would degrade it on every step;
		// enforceContextBudget handles any remaining overflow.
		return msgs
	}
	e.emitSummaryTriggered(inputTokens, cfg.tokenBudget, len(msgs), len(toSummarize))
	e.emitContextMetrics(ctx, msgs, ContextMetricPhaseSummarizing, nil, len(toSummarize))
	return e.buildSummarizedMessages(ctx, prefix, toSummarize, recent, len(recent))
}

type summaryBudget struct {
	contextSize   int
	reserveBuffer int
	tokenBudget   int
	minTail       int
}

func (e *Engine) summaryBudget() summaryBudget {
	contextSize := e.ContextWindowTokens
	if contextSize <= 0 {
		if size, _ := llm.ContextSize(e.model()); size > 0 {
			contextSize = size
		}
	}
	if contextSize <= 0 {
		contextSize = 128_000
	}
	reserveBuffer := e.SummaryReserveBufferTokens
	if reserveBuffer <= 0 {
		reserveBuffer = budget.DefaultReserveBuffer
	}
	// Use the same clamped reserve as enforceContextBudget. The unclamped 25k
	// default left a 32k model a 7k trigger, so summarization fired while the
	// request still fit comfortably.
	reserveBuffer = budget.EffectiveReserve(contextSize, reserveBuffer)
	minTail := e.SummaryMinKeepLastMessages
	if minTail <= 0 {
		minTail = 4
	}
	tokenBudget := contextSize - reserveBuffer
	if tokenBudget <= 0 {
		tokenBudget = contextSize / 2
	}
	return summaryBudget{contextSize: contextSize, reserveBuffer: reserveBuffer, tokenBudget: tokenBudget, minTail: minTail}
}

func logSummarizationTriggered(ctx context.Context, msgs []llm.Message, inputTokens int, cfg summaryBudget) {
	observability.LoggerWithTrace(ctx).Info().
		Int("messages", len(msgs)).
		Int("input_tokens", inputTokens).
		Int("token_budget", cfg.tokenBudget).
		Int("context_window", cfg.contextSize).
		Int("reserve_buffer", cfg.reserveBuffer).
		Msg("summarization_triggered")
}

func (e *Engine) recentSummaryTail(ctx context.Context, msgs []llm.Message, start int, cfg summaryBudget) []llm.Message {
	recent := make([]llm.Message, 0, len(msgs))
	remaining := cfg.tokenBudget / 2
	for i := len(msgs) - 1; i >= start; i-- {
		msgTokens := e.countTokens(ctx, msgs[i].Content) + llm.EstimateToolCallTokens(msgs[i].ToolCalls)
		if len(recent) >= cfg.minTail && remaining-msgTokens <= 0 {
			break
		}
		recent = append(recent, msgs[i])
		remaining -= msgTokens
		if remaining <= 0 {
			break
		}
	}
	reverseMessages(recent)
	return recent
}

func reverseMessages(msgs []llm.Message) {
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
}

func (e *Engine) summaryCutIndex(msgs []llm.Message, start int, recent []llm.Message) int {
	cutIndex := max(len(msgs)-len(recent), start)
	cutIndex = e.adjustCutIndexForToolDeps(msgs, start, cutIndex)
	return max(e.adjustCutIndexForLatestUser(msgs, start, cutIndex), start)
}

func (e *Engine) emitSummaryTriggered(inputTokens, tokenBudget, messageCount, summarizeCount int) {
	if e.OnSummaryTriggered != nil {
		e.OnSummaryTriggered(inputTokens, tokenBudget, messageCount, summarizeCount)
	}
}

// adjustCutIndexForToolDeps ensures that if the kept "recent" tail includes any
// tool response messages, it also includes the preceding assistant message(s)
// that contain the corresponding ToolCalls.
//
// This matters for providers like Gemini 3 where tool responses may need to
// echo provider-specific metadata (e.g., thought signatures) that are carried on
// the original ToolCall message. Summarization must not split that chain.
func (e *Engine) adjustCutIndexForToolDeps(msgs []llm.Message, start, cutIndex int) int {
	if cutIndex <= start || cutIndex >= len(msgs) {
		return cutIndex
	}

	required := make(map[string]struct{})
	for i := cutIndex; i < len(msgs); i++ {
		if msgs[i].Role == "tool" {
			id := strings.TrimSpace(msgs[i].ToolID)
			if id != "" {
				required[id] = struct{}{}
			}
		}
	}
	if len(required) == 0 {
		return cutIndex
	}

	earliestNeeded := cutIndex
	for toolID := range required {
		foundIdx := -1
		for i := cutIndex - 1; i >= start; i-- {
			if msgs[i].Role != "assistant" {
				continue
			}
			for _, tc := range msgs[i].ToolCalls {
				if strings.TrimSpace(tc.ID) == toolID {
					foundIdx = i
					break
				}
			}
			if foundIdx != -1 {
				break
			}
		}
		if foundIdx != -1 && foundIdx < earliestNeeded {
			earliestNeeded = foundIdx
		}
	}

	return earliestNeeded
}

// adjustCutIndexForLatestUser ensures the kept "recent" tail contains at least
// one user message when one exists. Some model/provider prompt templates expect
// a user query to be present and can fail when the tail contains only
// assistant/tool turns after summarization.
func (e *Engine) adjustCutIndexForLatestUser(msgs []llm.Message, start, cutIndex int) int {
	if cutIndex <= start || cutIndex >= len(msgs) {
		return cutIndex
	}

	latestUserIdx := -1
	for i := len(msgs) - 1; i >= start; i-- {
		if msgs[i].Role == "user" {
			latestUserIdx = i
			break
		}
	}

	if latestUserIdx == -1 || latestUserIdx >= cutIndex {
		return cutIndex
	}

	return latestUserIdx
}

// buildSummarizedMessages constructs a summary prompt, calls the LLM, and
// returns the new message list (static prefix + [summary] + recent).
func (e *Engine) buildSummarizedMessages(
	ctx context.Context,
	prefix []llm.Message,
	toSummarize []llm.Message,
	recent []llm.Message,
	keep int,
) []llm.Message {
	maxChunkTokens := e.SummaryMaxSummaryChunkTokens
	if maxChunkTokens <= 0 {
		maxChunkTokens = 4096
	}

	summReq := prompts.BuildConversationSummaryMessages(e.summaryTranscript(ctx, toSummarize, maxChunkTokens))
	summReq = e.enforceContextBudget(ctx, summReq, nil)
	summaryCtx, cancel := memory.AuxiliarySummaryContext(ctx, e.summaryCallTimeout())
	defer cancel()
	sumMsg, err := e.LLM.Chat(summaryCtx, summReq, nil, e.model())
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			observability.LoggerWithTrace(ctx).Warn().Err(err).Msg("summary_cancelled")
		} else {
			observability.LoggerWithTrace(ctx).Error().Err(err).Msg("summary_failed")
		}
		newMsgs := make([]llm.Message, 0, len(prefix)+len(toSummarize)+len(recent))
		newMsgs = append(newMsgs, prefix...)
		newMsgs = append(newMsgs, toSummarize...)
		newMsgs = append(newMsgs, recent...)
		return newMsgs
	}

	summaryContent := summaryPrefix + " " + strings.TrimSpace(sumMsg.Content)
	summary := llm.Message{Role: "assistant", Content: summaryContent}

	newMsgs := make([]llm.Message, 0, len(prefix)+keep+2)
	newMsgs = append(newMsgs, prefix...)
	newMsgs = append(newMsgs, summary)
	newMsgs = append(newMsgs, recent...)
	e.emitContextMetrics(ctx, newMsgs, ContextMetricPhaseSummarized, nil, len(toSummarize))

	observability.LoggerWithTrace(ctx).Info().
		Int("orig_messages", len(toSummarize)+len(recent)).
		Int("new_messages", len(newMsgs)).
		Msg("history_summarized")
	return newMsgs
}

const (
	// summaryMessageOverheadTokens approximates the "Role: ..." framing added
	// per message in the summary transcript.
	summaryMessageOverheadTokens = 8
	// summaryMinMessageTokens is the smallest useful excerpt of a message;
	// below this the transcript stops and records what it left out.
	summaryMinMessageTokens = 64
)

// summaryPrefix marks the assistant message that holds a conversation summary.
const summaryPrefix = "[SUMMARY]"

func isSummaryMessage(m llm.Message) bool {
	return m.Role == "assistant" && strings.HasPrefix(strings.TrimSpace(m.Content), summaryPrefix)
}

// hasUnsummarizedHistory reports whether msgs holds anything besides earlier
// summaries.
func hasUnsummarizedHistory(msgs []llm.Message) bool {
	for _, m := range msgs {
		if !isSummaryMessage(m) {
			return true
		}
	}
	return false
}

// summaryTranscriptContent renders a message's content together with any tool
// calls it made, so the summary can record which actions were taken.
func summaryTranscriptContent(m llm.Message) string {
	var b strings.Builder
	b.WriteString(m.Content)
	for _, call := range m.ToolCalls {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "[tool call %s] %s", call.Name, call.Args)
	}
	return b.String()
}

// summaryTranscript renders the messages being summarized into a transcript
// that fits maxChunkTokens. A message that is too large keeps its head and
// tail (split on rune boundaries) instead of ending the transcript, and no
// single message may take more than a quarter of the budget, so one large
// tool result cannot starve the rest. An earlier summary is exempt from that
// cap: it already condenses everything before it, and cutting its middle
// would drop facts on every re-summarization. Messages that no longer fit are
// counted in a trailing note so the summarizer knows the transcript is
// incomplete.
func (e *Engine) summaryTranscript(ctx context.Context, msgs []llm.Message, maxChunkTokens int) string {
	perMessageCap := max(maxChunkTokens/4, summaryMinMessageTokens)
	remaining := maxChunkTokens
	var b strings.Builder
	for i, m := range msgs {
		available := remaining - summaryMessageOverheadTokens
		if !isSummaryMessage(m) {
			available = min(available, perMessageCap)
		}
		if available < summaryMinMessageTokens {
			fmt.Fprintf(&b, "[%d later messages omitted from this transcript]\n", len(msgs)-i)
			break
		}
		content := summaryTranscriptContent(m)
		tokens := e.countTokens(ctx, content)
		if tokens > available {
			content, _ = budget.TruncateMiddle(content, available*budget.ApproxCharsPerToken, func(removedRunes int) string {
				return fmt.Sprintf("\n…[~%d tokens truncated]…\n", (removedRunes+budget.ApproxCharsPerToken-1)/budget.ApproxCharsPerToken)
			})
			tokens = e.countTokens(ctx, content)
		}
		b.WriteString("Role: ")
		b.WriteString(m.Role)
		b.WriteString("\n")
		b.WriteString(content)
		b.WriteString("\n\n")
		remaining -= tokens + summaryMessageOverheadTokens
	}
	return b.String()
}

func (e *Engine) summaryCallTimeout() time.Duration {
	if e != nil && e.SummaryCallTimeout > 0 {
		return e.SummaryCallTimeout
	}
	return 0
}

// augmentWithMemory appends evolving memory context to the current request (ExpRAG or ExpRecent).
