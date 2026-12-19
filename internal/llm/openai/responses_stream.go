package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/ssestream"
	rs "github.com/openai/openai-go/v3/responses"
	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"manifold/internal/llm"
	"manifold/internal/observability"
)

const responsesStreamMaxAttempts = 3

// chatStreamResponses streams output via the Responses API.
func (c *Client) chatStreamResponses(ctx context.Context, msgs []llm.Message, tools []llm.ToolSchema, model string, h llm.StreamHandler) error {
	effectiveModel := firstNonEmpty(model, c.model)
	ctx, span := llm.StartRequestSpan(ctx, "OpenAI Responses ChatStream", effectiveModel, len(tools), len(msgs))
	h = llm.ObserveDeltas(ctx, h)
	defer span.End()
	log := observability.LoggerWithTrace(ctx)

	policy := c.responsesContextPolicy(effectiveModel)
	if llm.HasOverflowRecovery(ctx) {
		policy.OverflowRetries = 1
	}
	managedMsgs := c.trimResponsesMessagesToBudget(ctx, msgs, effectiveModel, policy)

	var lastErr error
	for overflowAttempt := 0; overflowAttempt < policy.OverflowRetries; overflowAttempt++ {
		params := c.responsesStreamParams(managedMsgs, tools, effectiveModel, policy)
		completed, err := c.runResponsesStreamAttempts(ctx, params, managedMsgs, tools, effectiveModel, h, policy, overflowAttempt, log, span)
		if completed {
			return nil
		}
		lastErr = err
		if policy.Enabled && isContextLengthExceededErr(lastErr) && overflowAttempt+1 < policy.OverflowRetries {
			managedMsgs = trimOldestNonSystem(managedMsgs, policy.OverflowRetryTrim)
			continue
		}
		if lastErr != nil {
			span.RecordError(lastErr)
			span.SetStatus(codes.Error, lastErr.Error())
			return lastErr
		}
	}

	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("responses_stream failed after context retries")
}

func (c *Client) responsesStreamParams(managedMsgs []llm.Message, tools []llm.ToolSchema, effectiveModel string, policy responsesContextPolicy) rs.ResponseNewParams {
	params := rs.ResponseNewParams{Model: rs.ResponsesModel(effectiveModel)}
	in, instr := adaptResponsesInputWithLimit(managedMsgs, policy.ToolOutputMaxChars)
	if len(in) > 0 {
		params.Input.OfInputItemList = in
	}
	if strings.TrimSpace(instr) != "" {
		params.Instructions = sdk.String(instr)
	}
	if len(tools) > 0 {
		if c.codexAccount {
			params.Tools = adaptCodexAccountResponsesTools(tools)
		} else if c.isSelfHosted() {
			params.Tools = adaptResponsesTools(sanitizeToolSchemas(tools))
		} else {
			params.Tools = adaptResponsesTools(tools)
		}
	}
	applyResponsesStreamExtraFields(&params, c.extra, len(tools))
	return params
}

func applyResponsesStreamExtraFields(params *rs.ResponseNewParams, extra map[string]any, toolCount int) {
	merged := map[string]any{}
	if len(extra) > 0 {
		merged = make(map[string]any, len(extra))
		maps.Copy(merged, extra)
	}
	if len(merged) > 0 {
		if toolCount == 0 {
			delete(merged, "parallel_tool_calls")
		}
		if effort, ok := extractReasoningEffort(merged); ok {
			params.Reasoning.Effort = effort
		}
	}
	if summary, ok := extractReasoningSummary(merged); ok {
		params.Reasoning.Summary = summary
	}
	if len(merged) > 0 {
		params.SetExtraFields(sanitizeExtraFields(merged))
	}
}

func (c *Client) runResponsesStreamAttempts(
	ctx context.Context,
	params rs.ResponseNewParams,
	managedMsgs []llm.Message,
	tools []llm.ToolSchema,
	effectiveModel string,
	h llm.StreamHandler,
	policy responsesContextPolicy,
	overflowAttempt int,
	log *zerolog.Logger,
	span trace.Span,
) (bool, error) {
	var lastErr error
	rec := llm.InferenceRecoveryFrom(ctx)
	plan := newOutputRecoveryPlan(rec, params)
	maxAttempts := responsesStreamMaxAttempts
	if rec != nil && rec.Attempts > 0 {
		maxAttempts = min(maxAttempts, rec.Attempts)
	}
	// An earlier task attempt already failed at this step. Start from the
	// strategy it had reached instead of repeating the same request.
	strategy := plan.resume(&params)
	for attempt := range maxAttempts {
		if attempt > 0 {
			if err := waitResponsesStreamRetry(ctx, time.Second<<uint(attempt-1)); err != nil {
				state := newResponsesStreamState()
				_ = state.streamError(ctx, err)
				state.recordOutcome(span)
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
				log.Warn().Err(err).Int("attempt", attempt+1).Msg("responses_stream_retry_canceled")
				return false, err
			}
		}
		switch {
		case strategy != llm.RecoveryNone:
			rec.Phase(llm.PhaseRecoveringOutput)
		case attempt > 0:
			rec.Phase(llm.PhaseRetrying)
		default:
			rec.Phase(llm.PhaseWaitingProvider)
		}
		state, err, dur := c.runResponsesStreamOnce(ctx, params, h, rec)
		state.recordOutcome(span)
		span.SetAttributes(attribute.Int("llm.stream.retry_count", attempt))
		span.AddEvent("responses_stream_attempt", trace.WithAttributes(
			attribute.Int("attempt", attempt+1),
			attribute.String("response_id", state.responseID),
			attribute.String("stop_reason", state.stopReason),
			attribute.String("last_event", state.lastEvent),
			attribute.String("recovery_strategy", string(strategy)),
			attribute.Int64("duration_ms", dur.Milliseconds()),
		))
		base := state.logger(log, effectiveModel, len(tools), dur)
		base = base.With().Int("attempt", attempt+1).Int("max_attempts", maxAttempts).Str("recovery_strategy", string(strategy)).Logger()
		report := state.report(attempt+1, strategy, plan.level, dur)
		if err != nil {
			lastErr = err
			llm.RecordTokenMetricsFromContext(ctx, effectiveModel, state.promptTokens, state.completionTokens)
			if state.outputLimited() {
				limit := state.outputLimitError(plan.textChars, c.outputLimitUnset())
				// Complete tool calls were already delivered. Keep them and let
				// the next step produce whatever the cut-off remainder held.
				if state.sawToolCall {
					report.Strategy = llm.RecoveryAcceptCompleted
					report.OutputLimit = limit
					rec.Report(report)
					llm.RecordAttemptDetail(ctx, span, report)
					c.recordResponsesStreamSuccess(ctx, span, managedMsgs, effectiveModel, state)
					span.SetAttributes(attribute.Bool("llm.stream.recovered", true), attribute.Bool("llm.stream.truncated_accepted", true))
					base.Warn().Msg("responses_stream_output_limit_accepted_completed_calls")
					return true, nil
				}
				lastErr = limit
				next, ok := plan.next(limit, state.assistantContent.String())
				retry := ok && attempt+1 < maxAttempts && ctx.Err() == nil
				report.OutputLimit, report.Err, report.WillRetry = limit, limit, retry
				if retry {
					report.NextStrategy = next
				}
				rec.Report(report)
				llm.RecordAttemptDetail(ctx, span, report)
				span.RecordError(limit)
				if retry {
					strategy = next
					params = plan.apply(c, next, managedMsgs, tools, effectiveModel, policy)
					base.Warn().Err(limit).Str("output_limit_kind", string(limit.Kind)).Str("next_strategy", string(next)).Msg("responses_stream_output_limit_retry")
					continue
				}
				base.Error().Err(limit).Str("output_limit_kind", string(limit.Kind)).Msg("responses_stream_output_limit")
				span.SetStatus(codes.Error, limit.Error())
				return false, limit
			}
			report.Err = err
			if attempt+1 < maxAttempts && state.shouldRetryStream(ctx, attempt, err) {
				report.WillRetry, report.NextStrategy = true, strategy
				rec.Report(report)
				llm.RecordAttemptDetail(ctx, span, report)
				span.RecordError(err)
				base.Warn().Err(err).Dur("retry_delay", time.Second<<uint(attempt)).Msg("responses_stream_retry")
				continue
			}
			rec.Report(report)
			llm.RecordAttemptDetail(ctx, span, report)
			if policy.Enabled && isContextLengthExceededErr(err) {
				base.Warn().Err(err).Int("overflow_attempt", overflowAttempt+1).Msg("responses_stream_context_overflow")
				return false, err
			}
			base.Error().Err(err).Msg("responses_stream_error")
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			return false, err
		}
		rec.Report(report)
		llm.RecordAttemptDetail(ctx, span, report)
		c.recordResponsesStreamSuccess(ctx, span, managedMsgs, effectiveModel, state)
		span.SetAttributes(attribute.Bool("llm.stream.recovered", attempt > 0))
		base.Debug().Msg("responses_stream_ok")
		return true, nil
	}
	return false, lastErr
}

// llama-server sends comment-only SSE blocks during prompt evaluation. The SDK
// decoder returns those as events with no data. Skip them before JSON decoding.
type responsesDataDecoder struct{ ssestream.Decoder }

func (d responsesDataDecoder) Next() bool {
	for d.Decoder.Next() {
		if len(d.Event().Data) > 0 {
			return true
		}
	}
	return false
}

func (c *Client) runResponsesStreamOnce(ctx context.Context, params rs.ResponseNewParams, h llm.StreamHandler, rec *llm.InferenceRecovery) (*responsesStreamState, error, time.Duration) {
	start := time.Now()
	state := newResponsesStreamState()
	state.recovery = rec
	state.lastEventAt = start
	var raw *http.Response
	_, err := c.sdk.Responses.New(ctx, params, option.WithJSONSet("stream", true), option.WithResponseBodyInto(&raw))
	err = normalizeOverflowError(err)
	if err != nil {
		return state, state.streamError(ctx, err), time.Since(start)
	}
	stream := ssestream.NewStream[rs.ResponseStreamEventUnion](responsesDataDecoder{ssestream.NewDecoder(raw)}, nil)
	for stream.Next() {
		state.handleEvent(stream.Current(), h)
		if state.terminalEvent != "" {
			break
		}
	}
	err = state.streamError(ctx, stream.Err())
	_ = stream.Close()
	return state, err, time.Since(start)
}

type responsesStreamCallAcc struct {
	name string
	id   string
	args strings.Builder
	done bool
}

type deferredArguments struct {
	index int64
	args  string
}

type responsesStreamState struct {
	deferred              []deferredArguments
	acc                   map[int64]*responsesStreamCallAcc
	promptTokens          int
	completionTokens      int
	totalTokens           int
	assistantContent      strings.Builder
	reasoningText         strings.Builder
	reasoningOutputIndex  int64
	reasoningContentIndex int64
	summaryIndex          int64
	summaryText           strings.Builder
	sawDelta              bool
	sawToolCall           bool
	sawSummary            bool
	reasoningSignature    string
	responseID            string
	responseStatus        string
	terminalEvent         string
	lastEvent             string
	stopReason            string
	terminalErr           error
	eventCount            int
	eventTypes            map[string]int
	reasoningTokens       int
	reasoningTokensKnown  bool
	recovery              *llm.InferenceRecovery
	phase                 llm.InferencePhase
	lastEventAt           time.Time
}

func newResponsesStreamState() *responsesStreamState {
	return &responsesStreamState{acc: make(map[int64]*responsesStreamCallAcc), summaryIndex: -1, eventTypes: make(map[string]int)}
}

func (s *responsesStreamState) handleEvent(ev rs.ResponseStreamEventUnion, h llm.StreamHandler) {
	s.eventCount++
	s.eventTypes[ev.Type]++
	s.lastEvent = ev.Type
	s.lastEventAt = time.Now()
	switch v := ev.AsAny().(type) {
	case rs.ResponseCreatedEvent:
		s.captureResponse(v.Response)
	case rs.ResponseTextDeltaEvent:
		s.handleTextDelta(v, h)
	case rs.ResponseReasoningTextDeltaEvent:
		s.enter(llm.PhaseReasoning)
		if v.Delta != "" && !s.sawSummary {
			if v.OutputIndex != s.reasoningOutputIndex || v.ContentIndex != s.reasoningContentIndex {
				s.reasoningText.Reset()
				s.reasoningOutputIndex = v.OutputIndex
				s.reasoningContentIndex = v.ContentIndex
			}
			s.reasoningText.WriteString(v.Delta)
			h.OnThoughtSummary(s.reasoningText.String())
		}
	case rs.ResponseReasoningSummaryTextDeltaEvent:
		s.handleSummaryDelta(v, h)
	case rs.ResponseReasoningSummaryTextDoneEvent:
		s.handleSummaryDone(v, h)
	case rs.ResponseOutputItemAddedEvent:
		s.handleOutputItemAdded(v)
	case rs.ResponseOutputItemDoneEvent:
		s.handleOutputItemDone(v, h)
	case rs.ResponseFunctionCallArgumentsDeltaEvent:
		s.enter(llm.PhaseGeneratingToolArg)
		s.callAcc(v.OutputIndex).args.WriteString(v.Delta)
	case rs.ResponseFunctionCallArgumentsDoneEvent:
		s.finishFunctionCall(v.OutputIndex, v.Arguments, h)
	case rs.ResponseCustomToolCallInputDeltaEvent:
		s.enter(llm.PhaseGeneratingToolArg)
		s.callAcc(v.OutputIndex).args.WriteString(v.Delta)
	case rs.ResponseCustomToolCallInputDoneEvent:
		s.finishToolCall(v.OutputIndex, v.Input, h)
	case rs.ResponseCompletedEvent:
		s.terminalEvent = ev.Type
		s.stopReason = "completed"
		s.captureResponse(v.Response)
		s.captureCompletedReasoning(v, h)
		for _, call := range s.deferred {
			s.finishToolCall(call.index, call.args, h)
		}
	case rs.ResponseFailedEvent:
		s.terminalEvent = ev.Type
		s.captureResponse(v.Response)
		s.stopReason = firstNonEmpty(string(v.Response.Error.Code), "provider_failed")
		s.terminalErr = fmt.Errorf("responses stream failed (%s): %s: %s", s.responseID, s.stopReason, v.Response.Error.Message)
	case rs.ResponseIncompleteEvent:
		s.terminalEvent = ev.Type
		s.captureResponse(v.Response)
		s.stopReason = firstNonEmpty(v.Response.IncompleteDetails.Reason, "unknown")
		s.terminalErr = fmt.Errorf("responses stream incomplete (%s): %s", s.responseID, s.stopReason)
	case rs.ResponseErrorEvent:
		s.terminalEvent = ev.Type
		s.stopReason = firstNonEmpty(v.Code, "provider_error")
		s.terminalErr = fmt.Errorf("responses stream error (%s): %s: %s", s.responseID, s.stopReason, v.Message)
	}
}

func (s *responsesStreamState) captureResponse(response rs.Response) {
	s.responseID = firstNonEmpty(response.ID, s.responseID)
	s.responseStatus = string(response.Status)
	s.promptTokens = int(response.Usage.InputTokens)
	s.completionTokens = int(response.Usage.OutputTokens)
	s.totalTokens = int(response.Usage.TotalTokens)
	s.reasoningTokens = int(response.Usage.OutputTokensDetails.ReasoningTokens)
	s.reasoningTokensKnown = response.Usage.OutputTokensDetails.JSON.ReasoningTokens.Valid()
}

// A clean transport EOF is not a successful Responses API completion. In
// particular, a proxy can close an HTTP 200 stream without an SDK error.
func (s *responsesStreamState) streamError(ctx context.Context, err error) error {
	if s.terminalErr != nil {
		return s.terminalErr
	}
	if ctx.Err() != nil {
		s.stopReason = "canceled"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			s.stopReason = "deadline_exceeded"
		}
		return ctx.Err()
	}
	if err != nil {
		s.stopReason = "stream_error"
		return err
	}
	if s.terminalEvent != "response.completed" {
		s.stopReason = "missing_terminal_event"
		return fmt.Errorf("responses stream ended without response.completed (response_id=%q, last_event=%q): %w", s.responseID, s.lastEvent, io.ErrUnexpectedEOF)
	}
	return nil
}

func (s *responsesStreamState) recordOutcome(span trace.Span) {
	pendingCalls, argumentBytes := s.pendingToolOutput()
	eventTypes, _ := json.Marshal(s.eventTypes)
	span.SetAttributes(
		attribute.String("llm.response_id", s.responseID),
		attribute.String("llm.response_status", s.responseStatus),
		attribute.String("llm.stop_reason", s.stopReason),
		attribute.String("llm.stream.terminal_event", s.terminalEvent),
		attribute.String("llm.stream.last_event", s.lastEvent),
		attribute.Int("llm.stream.event_count", s.eventCount),
		attribute.String("llm.stream.event_types", string(eventTypes)),
		attribute.Int("llm.stream.pending_tool_calls", pendingCalls),
		attribute.Int("llm.stream.tool_argument_bytes", argumentBytes),
		attribute.Int("llm.reasoning_tokens", s.reasoningTokens),
		attribute.Bool("llm.reasoning_tokens_reported", s.reasoningTokensKnown),
		attribute.Bool("llm.stream.saw_text", s.sawDelta),
		attribute.Bool("llm.stream.saw_tool_call", s.sawToolCall),
		attribute.Bool("llm.stream.saw_summary", s.sawSummary),
	)
	llm.RecordTokenAttributes(span, s.promptTokens, s.completionTokens, s.totalTokens)
}

func (s *responsesStreamState) handleOutputItemDone(v rs.ResponseOutputItemDoneEvent, h llm.StreamHandler) {
	switch v.Item.Type {
	case "reasoning":
		s.captureReasoningSignature(v.Item.AsReasoning())
	case "function_call":
		fn := v.Item.AsFunctionCall()
		if fn.Status != "completed" {
			return
		}
		s.startToolCall(v.OutputIndex, fn.Name, firstNonEmpty(fn.CallID, fn.ID), "")
		s.finishFunctionCall(v.OutputIndex, fn.Arguments, h)
	}
}

func (s *responsesStreamState) captureCompletedReasoning(v rs.ResponseCompletedEvent, h llm.StreamHandler) {
	// A signature belongs only to the accepted attempt. An incomplete
	// generation must not attach its signature to the next assistant turn.
	if s.reasoningSignature == "" {
		for _, item := range v.Response.Output {
			if item.Type == "reasoning" {
				s.captureReasoningSignature(item.AsReasoning())
				if s.reasoningSignature != "" {
					break
				}
			}
		}
	}
	if s.reasoningSignature != "" {
		h.OnThoughtSignature(s.reasoningSignature)
	}
}

func (s *responsesStreamState) captureReasoningSignature(reasoning rs.ResponseReasoningItem) {
	if s.reasoningSignature != "" || strings.TrimSpace(reasoning.EncryptedContent) == "" {
		return
	}
	raw := strings.TrimSpace(reasoning.RawJSON())
	if raw == "" {
		return
	}
	s.reasoningSignature = raw
}

func (s *responsesStreamState) handleTextDelta(v rs.ResponseTextDeltaEvent, h llm.StreamHandler) {
	if v.Delta == "" {
		return
	}
	s.sawDelta = true
	s.enter(llm.PhaseGeneratingText)
	h.OnDelta(v.Delta)
	s.assistantContent.WriteString(v.Delta)
}

func (s *responsesStreamState) handleSummaryDelta(v rs.ResponseReasoningSummaryTextDeltaEvent, h llm.StreamHandler) {
	s.enter(llm.PhaseReasoning)
	if s.summaryIndex != v.SummaryIndex {
		s.summaryIndex = v.SummaryIndex
		s.summaryText.Reset()
	}
	if v.Delta != "" {
		s.sawSummary = true
		s.summaryText.WriteString(v.Delta)
		h.OnThoughtSummary(s.summaryText.String())
	}
}

func (s *responsesStreamState) handleSummaryDone(v rs.ResponseReasoningSummaryTextDoneEvent, h llm.StreamHandler) {
	if s.summaryIndex != v.SummaryIndex {
		s.summaryIndex = v.SummaryIndex
	}
	s.summaryText.Reset()
	if v.Text != "" {
		s.sawSummary = true
		s.summaryText.WriteString(v.Text)
		h.OnThoughtSummary(s.summaryText.String())
	}
}

func (s *responsesStreamState) handleOutputItemAdded(v rs.ResponseOutputItemAddedEvent) {
	switch v.Item.Type {
	case "reasoning":
		s.enter(llm.PhaseReasoning)
	case "function_call":
		s.enter(llm.PhaseGeneratingToolArg)
		fn := v.Item.AsFunctionCall()
		s.startToolCall(v.OutputIndex, fn.Name, firstNonEmpty(fn.CallID, fn.ID), fn.Arguments)
	case "mcp_call":
		ct := v.Item.AsMcpCall()
		s.startToolCall(v.OutputIndex, ct.Name, ct.ID, ct.Arguments)
	}
}

func (s *responsesStreamState) startToolCall(outputIndex int64, name string, id string, args string) {
	ca := s.callAcc(outputIndex)
	ca.name = name
	ca.id = id
	if args != "" && ca.args.Len() == 0 {
		ca.args.WriteString(args)
	}
}

func (s *responsesStreamState) callAcc(outputIndex int64) *responsesStreamCallAcc {
	ca := s.acc[outputIndex]
	if ca == nil {
		ca = &responsesStreamCallAcc{}
		s.acc[outputIndex] = ca
	}
	return ca
}

// Some providers end the argument stream even when the response itself is
// truncated. Keep invalid JSON local until a corrected item arrives or the
// provider confirms completion, when normal tool validation should handle it.
func (s *responsesStreamState) finishFunctionCall(index int64, args string, h llm.StreamHandler) {
	call := s.acc[index]
	if call == nil || call.done {
		return
	}
	if args == "" {
		args = call.args.String()
	}
	if !json.Valid([]byte(args)) {
		s.deferred = append(s.deferred, deferredArguments{index: index, args: args})
		return
	}
	s.finishToolCall(index, args, h)
}

func (s *responsesStreamState) finishToolCall(outputIndex int64, args string, h llm.StreamHandler) {
	ca := s.acc[outputIndex]
	if ca == nil || ca.done {
		return
	}
	if args == "" {
		args = ca.args.String()
	}
	ca.done = true
	s.sawToolCall = true
	h.OnToolCall(llm.ToolCall{Name: ca.name, Args: json.RawMessage(args), ID: ca.id})
}

func (s *responsesStreamState) logger(log *zerolog.Logger, model string, toolCount int, dur time.Duration) zerolog.Logger {
	pendingCalls, argumentBytes := s.pendingToolOutput()
	return log.With().Str("model", model).Int("tools", toolCount).Dur("duration", dur).
		Str("response_id", s.responseID).
		Str("response_status", s.responseStatus).
		Str("stop_reason", s.stopReason).
		Str("terminal_event", s.terminalEvent).
		Str("last_event", s.lastEvent).
		Int("event_count", s.eventCount).
		Interface("event_types", s.eventTypes).
		Int("pending_tool_calls", pendingCalls).
		Int("tool_argument_bytes", argumentBytes).
		Int("reasoning_tokens", s.reasoningTokens).
		Bool("reasoning_tokens_reported", s.reasoningTokensKnown).
		Bool("saw_text", s.sawDelta).
		Bool("saw_tool_call", s.sawToolCall).
		Bool("saw_summary", s.sawSummary).
		Int("prompt_tokens", s.promptTokens).
		Int("completion_tokens", s.completionTokens).
		Int("total_tokens", s.totalTokens).
		Logger()
}

func (s *responsesStreamState) shouldRetryStream(ctx context.Context, attempt int, err error) bool {
	// Never replay an answer or tool call delivered to the caller. Output
	// limits are handled before this, with their own strategies.
	if attempt+1 >= responsesStreamMaxAttempts || ctx.Err() != nil || err == nil ||
		s.sawDelta || s.sawToolCall || s.terminalEvent != "" {
		return false
	}
	if s.sawSummary || s.reasoningText.Len() > 0 || s.reasoningSignature != "" {
		return false
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || isConnectionReset(err)
}

func waitResponsesStreamRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func (c *Client) recordResponsesStreamSuccess(ctx context.Context, span trace.Span, managedMsgs []llm.Message, effectiveModel string, state *responsesStreamState) {
	if c.isSelfHosted() {
		p := c.tokenizeCount(ctx, buildPromptText(managedMsgs))
		a := c.tokenizeCount(ctx, state.assistantContent.String())
		llm.MarkUsageEstimated(span)
		llm.RecordTokenAttributes(span, p, a, p+a)
		if p > 0 || a > 0 {
			llm.RecordTokenMetricsFromContext(ctx, effectiveModel, p, a)
		}

		return
	}
	llm.RecordTokenAttributes(span, state.promptTokens, state.completionTokens, state.totalTokens)
	if state.promptTokens > 0 || state.completionTokens > 0 {
		llm.RecordTokenMetricsFromContext(ctx, effectiveModel, state.promptTokens, state.completionTokens)
	}

}

func isConnectionReset(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && errors.Is(opErr.Err, syscall.ECONNRESET) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "connection reset by peer")
}

// pendingToolOutput describes generated arguments without logging their contents.
func (s *responsesStreamState) pendingToolOutput() (pendingCalls, argumentBytes int) {
	for _, call := range s.acc {
		argumentBytes += call.args.Len()
		if !call.done {
			pendingCalls++
		}
	}
	return pendingCalls, argumentBytes
}
