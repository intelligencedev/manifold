package agent

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/observability"
)

// SetSkipInitialSummarization configures the template before dispatch. When
// chat memory has already summarized history, only the next preparation skips.
func (e *Engine) SetSkipInitialSummarization(skip bool) {
	e.skipSummary = nil
	if skip {
		e.skipSummary = new(atomic.Bool)
		e.skipSummary.Store(true)
	}
}

func (e *Engine) consumeSkipInitialSummarization() bool {
	return e.skipSummary != nil && e.skipSummary.Swap(false)
}

func (e *Engine) maybeSummarize(ctx context.Context, msgs []llm.Message) []llm.Message {
	if len(msgs) == 0 {
		return msgs
	}

	cfg := e.summaryBudget()
	// The next model request also carries the tool schemas.
	schemas := e.toolSchemas()
	if e.Tools != nil && archiveFrom(ctx) != nil {
		schemas = e.resultRegistry(ctx).Schemas()
	}
	inputTokens := e.countMessagesTokens(ctx, msgs) + llm.EstimateToolSchemaTokens(schemas)
	if inputTokens <= cfg.tokenBudget {
		return msgs
	}
	logSummarizationTriggered(ctx, msgs, inputTokens, cfg)

	start := cacheBoundaryPrefixEnd(msgs)
	for start < len(msgs) && msgs[start].Compaction != nil {
		start++
	}
	prefix := make([]llm.Message, start)
	copy(prefix, msgs[:start])
	cutIndex := e.summaryCutIndex(ctx, msgs, start, cfg)
	recent := msgs[cutIndex:]
	toSummarize := msgs[start:cutIndex]
	if !hasUnsummarizedHistory(toSummarize) {
		// A single long tool loop can put the latest user at the beginning.
		if latestUserMessageIndex(msgs) == start && len(msgs)-start > cfg.minTail+2 {
			if next, ok := e.summarizeLongTurn(ctx, msgs); ok {
				return next
			}
		}
		// Only an earlier summary may sit before the kept tail. Summarizing it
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
	tokenBudget := budget.UsableInput(contextSize, reserveBuffer, e.SummaryInputTokenCeiling)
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

func (e *Engine) summaryCutIndex(ctx context.Context, msgs []llm.Message, start int, cfg summaryBudget) int {
	overhead := e.countMessagesTokens(ctx, msgs[:start]) + llm.EstimateToolSchemaTokens(e.toolSchemas())
	chunkLimit := e.SummaryMaxSummaryChunkTokens
	if chunkLimit <= 0 {
		chunkLimit = 4096
	}
	remaining := budget.SummaryTailTokens(cfg.tokenBudget, overhead, min(chunkLimit, cfg.tokenBudget/10), e.SummaryPostCompactionPercent)
	cut := len(msgs)
	for cut > start {
		msg := msgs[cut-1]
		tokens := e.countTokens(ctx, msg.Content) + llm.EstimateToolCallTokens(msg.ToolCalls) + llm.EstimateImageTokens(msg.Images)
		if len(msgs)-cut >= cfg.minTail && tokens > remaining {
			break
		}
		cut--
		remaining -= tokens
	}
	cut = e.adjustCutIndexForLatestUser(msgs, start, cut)
	return budget.ToolSafeCut(msgs, start, cut)
}

func (e *Engine) emitSummaryTriggered(inputTokens, tokenBudget, messageCount, summarizeCount int) {
	if e.OnSummaryTriggered != nil {
		e.OnSummaryTriggered(inputTokens, tokenBudget, messageCount, summarizeCount)
	}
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
	sections := make([]string, 0, len(toSummarize))
	for _, msg := range toSummarize {
		sections = append(sections, memory.SummarySection(msg))
	}
	summaryCtx, cancel := memory.AuxiliarySummaryContext(ctx, e.summaryCallTimeout())
	defer cancel()
	cfg := e.summaryBudget()
	summaryText, err := memory.ReduceSummary(summaryCtx, sections, e.SummaryMaxSummaryChunkTokens,
		cfg.contextSize-cfg.reserveBuffer, e.SummaryInstructions.Snapshot(), e.countMessagesTokens,
		func(ctx context.Context, msgs []llm.Message) (string, error) {
			msg, err := e.LLM.Chat(ctx, msgs, nil, e.model())
			return msg.Content, err
		})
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

	summaryContent := summaryPrefix + " " + summaryText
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

func (e *Engine) summaryCallTimeout() time.Duration {
	if e != nil && e.SummaryCallTimeout > 0 {
		return e.SummaryCallTimeout
	}
	return 0
}

// augmentWithMemory appends evolving memory context to the current request (ExpRAG or ExpRecent).
