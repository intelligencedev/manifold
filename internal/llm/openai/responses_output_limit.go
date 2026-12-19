package openai

import (
	"strings"
	"time"

	sdk "github.com/openai/openai-go/v3"
	rs "github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"manifold/internal/llm"
)

const (
	hintConcise       = "The previous generation reached its output limit before finishing. Keep reasoning brief. Give a concise answer or make one small, complete tool call. Do not repeat completed actions."
	hintSplitCalls    = "The previous generation reached its output limit while writing tool arguments. Make one small, complete tool call now. Split large writes into several incremental changes across turns, each well under a few thousand characters. Do not repeat completed actions."
	hintLessReasoning = "The previous generation spent its whole output limit on reasoning. Decide quickly and act: give a concise answer or make one small, complete tool call. Do not repeat completed actions."
	hintMinimalStep   = "Earlier generations of this step reached the output limit. Do the smallest useful next action only: one short tool call or a brief answer, a few hundred tokens at most, with almost no deliberation. Split large writes across turns. Do not repeat completed actions."
	hintContinueText  = "Your previous reply was cut off at the output limit. Continue it exactly where it stopped. Do not repeat or summarize what you already wrote."
)

func (s *responsesStreamState) enter(phase llm.InferencePhase) {
	if s.phase == phase {
		return
	}
	s.phase = phase
	s.recovery.Phase(phase)
}

func (s *responsesStreamState) outputLimited() bool {
	return s.terminalEvent == "response.incomplete" && s.stopReason == "max_output_tokens"
}

// outputLimitError classifies where the allowance went from sizes alone.
// earlierText counts answer text delivered by earlier requests of this step.
func (s *responsesStreamState) outputLimitError(earlierText int, providerLimit bool) *llm.OutputLimitError {
	pending, argBytes := s.pendingToolOutput()
	text := s.assistantContent.Len()
	e := &llm.OutputLimitError{
		ResponseID: s.responseID, OutputTokens: s.completionTokens,
		ReasoningTokens: s.reasoningTokens, ReasoningKnown: s.reasoningTokensKnown,
		TextChars: earlierText + text, ToolArgBytes: argBytes, PendingToolCalls: pending,
		ProviderLimit: providerLimit,
	}
	switch {
	case pending > 0:
		e.Kind = llm.OutputLimitToolArguments
	case text > 0:
		e.Kind = llm.OutputLimitText
	case s.reasoningTokensKnown && s.reasoningTokens == 0 && s.completionTokens > 0:
		e.Kind = llm.OutputLimitUnknown
	default:
		// Nothing visible was produced, so only reasoning can have used it.
		e.Kind = llm.OutputLimitReasoning
	}
	return e
}

func (s *responsesStreamState) report(try int, strategy llm.RecoveryStrategy, level int, dur time.Duration) llm.AttemptReport {
	pending, argBytes := s.pendingToolOutput()
	return llm.AttemptReport{
		Try: try, Strategy: strategy, Level: level, Duration: dur,
		InputTokens: s.promptTokens, OutputTokens: s.completionTokens,
		ReasoningTokens: s.reasoningTokens, ReasoningKnown: s.reasoningTokensKnown,
		TextChars: s.assistantContent.Len(), ToolArgBytes: argBytes, PendingToolCalls: pending,
		TerminalEvent: s.terminalEvent, StopReason: s.stopReason,
		SinceLastEvent: time.Since(s.lastEventAt),
	}
}

// outputLimitUnset reports whether the request leaves the output cap to the
// provider. The cap then comes from the model, the provider or a proxy.
func (c *Client) outputLimitUnset() bool {
	for _, key := range []string{"max_output_tokens", "max_tokens", "max_completion_tokens"} {
		if _, ok := c.extra[key]; ok {
			return false
		}
	}
	return true
}

// outputRecoveryPlan tracks the output-limit failures of one model step and
// turns each into a request that differs from the one that failed.
type outputRecoveryPlan struct {
	base     rs.ResponseNewParams
	level    int
	lastKind llm.OutputLimitKind
	// text is the answer text already delivered to the caller.
	text      strings.Builder
	textChars int
}

func newOutputRecoveryPlan(rec *llm.InferenceRecovery, params rs.ResponseNewParams) *outputRecoveryPlan {
	p := &outputRecoveryPlan{base: params}
	if rec != nil {
		p.level = max(0, rec.Level)
		p.lastKind = rec.LastKind
	}
	return p
}

// resume applies the strategy reached by earlier task attempts. Their partial
// text is gone, so a text continuation falls back to a size hint.
func (p *outputRecoveryPlan) resume(params *rs.ResponseNewParams) llm.RecoveryStrategy {
	if p.level == 0 {
		return llm.RecoveryNone
	}
	kind := p.lastKind
	if kind == llm.OutputLimitText {
		kind = llm.OutputLimitUnknown
	}
	strategy, ok := llm.PlanOutputRecovery(kind, p.level)
	if !ok {
		strategy = llm.RecoveryMinimalStep
	}
	*params = p.shaped(strategy)
	return strategy
}

func (p *outputRecoveryPlan) next(limit *llm.OutputLimitError, text string) (llm.RecoveryStrategy, bool) {
	p.level++
	p.lastKind = limit.Kind
	p.text.WriteString(text)
	p.textChars = p.text.Len()
	return llm.PlanOutputRecovery(limit.Kind, p.level)
}

func (p *outputRecoveryPlan) apply(c *Client, strategy llm.RecoveryStrategy, msgs []llm.Message, tools []llm.ToolSchema, model string, policy responsesContextPolicy) rs.ResponseNewParams {
	if strategy != llm.RecoveryContinueText {
		return p.shaped(strategy)
	}
	// The input adapter replays tool calls, not assistant text, so the cut-off
	// reply is appended to the request itself.
	params := c.responsesStreamParams(msgs, tools, model, policy)
	params.Input.OfInputItemList = append(params.Input.OfInputItemList,
		rs.ResponseInputItemParamOfMessage(p.text.String(), rs.EasyInputMessageRoleAssistant),
		rs.ResponseInputItemParamOfMessage(hintContinueText, rs.EasyInputMessageRoleUser))
	return params
}

// shaped returns the original request changed for strategy. The caller's
// token limit and history stay as they are.
func (p *outputRecoveryPlan) shaped(strategy llm.RecoveryStrategy) rs.ResponseNewParams {
	params := p.base
	hint := ""
	switch strategy {
	case llm.RecoveryConcise:
		hint = hintConcise
	case llm.RecoverySplitToolCalls:
		hint = hintSplitCalls
	case llm.RecoveryReduceReasoning:
		hint = hintLessReasoning
		params.Reasoning.Effort = lowerReasoningEffort(params.Reasoning.Effort, false)
	case llm.RecoveryMinimalStep:
		hint = hintMinimalStep
		params.Reasoning.Effort = lowerReasoningEffort(params.Reasoning.Effort, true)
	}
	if hint != "" {
		params.Instructions = sdk.String(strings.TrimSpace(p.base.Instructions.Value + "\n\n" + hint))
	}
	return params
}

// lowerReasoningEffort steps a configured effort down, or to the lowest
// widely supported level. An unset effort stays unset: the model may not
// accept the parameter at all.
func lowerReasoningEffort(effort shared.ReasoningEffort, lowest bool) shared.ReasoningEffort {
	switch strings.ToLower(string(effort)) {
	case "":
		return effort
	case "xhigh":
		if !lowest {
			return shared.ReasoningEffortHigh
		}
	case "high":
		if !lowest {
			return shared.ReasoningEffortMedium
		}
	case "minimal", "none":
		return effort
	}
	return shared.ReasoningEffortLow
}
