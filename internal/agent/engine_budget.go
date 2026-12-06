package agent

import (
	"context"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/observability"
)

// enforceContextBudget is the last line of defense before dispatching a
// request to the model: it truncates pathological per-message blobs (typically
// tool outputs) and, if the total still exceeds the model context window minus
// a reserve buffer, drops the oldest non-essential messages.
//
// This complements maybeSummarize, which decides what to summarize but always
// keeps a configured tail. A single oversized tool message in that tail can
// still overflow the provider; this helper guarantees it cannot.
//
// schemas are the tool definitions sent with the same request; their size is
// taken out of the message budget.
func (e *Engine) enforceContextBudget(ctx context.Context, msgs []llm.Message, schemas []llm.ToolSchema) []llm.Message {
	if len(msgs) == 0 {
		return msgs
	}

	ctxSize := e.ContextWindowTokens
	if ctxSize <= 0 {
		if sz, _ := llm.ContextSize(e.model()); sz > 0 {
			ctxSize = sz
		}
	}
	if ctxSize <= 0 {
		return msgs
	}

	reserve := e.SummaryReserveBufferTokens
	if reserve <= 0 {
		reserve = budget.DefaultReserveBuffer
	}
	// Clamp so the reserve stays a minority share of the window; the 25k default
	// would otherwise leave a 32k model almost no conversation budget.
	reserve = budget.EffectiveReserve(ctxSize, reserve)

	// Summary chunk sizing is not a limit on live tool results.
	perMsgRunes := 0

	schemaTokens := llm.EstimateToolSchemaTokens(schemas)
	before := budget.EstimateTokens(msgs)
	// Leave fitting requests verbatim, including large recent messages.
	if before+schemaTokens <= budget.UsableInput(ctxSize, reserve, 0) {
		return msgs
	}
	out := budget.FitWithProtectedPrefix(msgs, budgetProtectedPrefixEnd(msgs), ctxSize, reserve, schemaTokens, perMsgRunes)
	after := budget.EstimateTokens(out)

	if after < before {
		observability.LoggerWithTrace(ctx).Warn().
			Int("messages_before", len(msgs)).
			Int("messages_after", len(out)).
			Int("tokens_before", before).
			Int("tokens_after", after).
			Int("context_window", ctxSize).
			Int("reserve_buffer", reserve).
			Int("tool_schema_tokens", schemaTokens).
			Int("per_msg_runes", perMsgRunes).
			Msg("context_budget_enforced")
	}
	return out
}

// toolSchemas returns the tool definitions the next model request will carry.
func (e *Engine) toolSchemas() []llm.ToolSchema {
	if e.Tools == nil {
		return nil
	}
	return e.Tools.Schemas()
}

// budgetProtectedPrefixEnd extends the static prompt prefix over a
// conversation summary that directly follows it. The summary is the only
// record of everything before it, so eviction must not treat it as the oldest
// expendable message.
func budgetProtectedPrefixEnd(msgs []llm.Message) int {
	end := cacheBoundaryPrefixEnd(msgs)
	for end < len(msgs) && (msgs[end].Compaction != nil || isSummaryMessage(msgs[end])) {
		end++
	}
	return end
}
