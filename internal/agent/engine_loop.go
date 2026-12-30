package agent

import (
	"context"
	"manifold/internal/llm"
	"manifold/internal/observability"
)

func (e *Engine) runLoop(ctx context.Context, msgs []llm.Message) (string, error) {
	ctx = e.inferenceContext(ctx)
	log := observability.LoggerWithTrace(ctx)
	var final string
	finalSet := false

	for step := 0; e.stepAllowed(step); step++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		log.Debug().Int("step", step).Int("history", len(msgs)).Msg("engine_step_start")

		// Re-summarize if context has grown too large during tool execution
		msgs = compactScreenshots(ctx, msgs)
		if e.SummaryEnabled && step > 0 {
			msgs = e.maybeSummarize(ctx, msgs)
		}

		// Capture tool schemas once per step so we can log what the model sees.
		schemas := e.resultRegistry(ctx).Schemas()
		toolNames := make([]string, len(schemas))
		for i, s := range schemas {
			toolNames[i] = s.Name
		}
		log.Info().Strs("tools_sent_to_llm", toolNames).Msg("engine_tools_before_chat")

		msgs = e.enforceContextBudget(ctx, msgs, schemas)

		var (
			msg llm.Message
			err error
		)
		if found, err := e.loadCheckpoint(ctx, assistantCheckpointKey(step), &msg); err != nil {
			return "", err
		} else if found {
			log.Info().Int("step", step).Msg("engine_step_replay_assistant_checkpoint")
		} else {
			var requestID string
			err = e.withInferenceRecovery(ctx, step, func(ctx context.Context) error {
				providerMsgs, est := e.providerToolView(ctx, msgs, schemas)
				requestID = e.emitLLMRequest(ctx, providerMsgs, schemas, e.model())
				var err error
				msg, err = e.LLM.Chat(withComposition(ctx, est), providerMsgs, schemas, e.model())
				if next, ok := e.recoverOverflow(ctx, msgs, err); ok {
					msgs = next
					providerMsgs, est = e.providerToolView(ctx, msgs, schemas)
					requestID = e.emitLLMRequest(ctx, providerMsgs, schemas, e.model())
					msg, err = e.LLM.Chat(withComposition(ctx, est), providerMsgs, schemas, e.model())
				}
				return err
			})
			if err != nil {
				log.Error().Err(err).Int("step", step).Msg("engine_step_error")
				return "", err
			}
			msg.ToolCalls = llm.NormalizeToolCalls(msg.ToolCalls)
			msg.ToolCalls = e.ensureToolCallIDs(msgs, msg.ToolCalls)
			if requestID != "" && e.AgentTracer != nil {
				e.AgentTracer.Trace(AgentTrace{Type: "llm_request", Agent: e.AgentRole, Model: e.model(), Depth: e.AgentDepth, LLMRequestID: requestID})
			}
			if err := e.saveCheckpoint(ctx, assistantCheckpointKey(step), msg); err != nil {
				return "", err
			}
		}

		msgs = append(msgs, msg)
		if e.OnAssistant != nil {
			e.OnAssistant(browserSafeEvent(msg))
		}
		if e.OnTurnMessage != nil {
			e.OnTurnMessage(browserSafeEvent(msg))
		}
		e.emitContextMetrics(ctx, msgs, ContextMetricPhaseAssistantAdded, nil, 0)

		if len(msg.ToolCalls) == 0 {
			log.Info().Int("step", step).Int("final_len", len(msg.Content)).Msg("engine_final")
			final = msg.Content
			finalSet = true
			break
		}

		log.Info().Int("step", step).Int("tool_calls", len(msg.ToolCalls)).Msg("engine_tool_calls")
		msgs, err = e.dispatchToolsAtStep(ctx, msgs, msg.ToolCalls, step)
		if err != nil {
			return "", err
		}
		e.emitContextMetrics(ctx, msgs, ContextMetricPhaseToolAdded, nil, 0)
	}

	if !finalSet {
		return "", MaxStepsExceededError{MaxSteps: e.MaxSteps}
	}

	return final, nil
}

// runStreamLoop contains the core streaming agent step loop shared by RunStream.
// It returns the final assistant content or an error.
func (e *Engine) runStreamLoop(ctx context.Context, msgs []llm.Message) (string, error) {
	ctx = e.inferenceContext(ctx)
	var final string
	finalSet := false

	for step := 0; e.stepAllowed(step); step++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		msgs = compactScreenshots(ctx, msgs)
		if e.SummaryEnabled && step > 0 {
			msgs = e.maybeSummarize(ctx, msgs)
		}
		nextMsgs, content, done, err := e.runStreamStep(ctx, msgs, step)
		if err != nil {
			return "", err
		}
		msgs = nextMsgs
		if done {
			final = content
			finalSet = true
			break
		}
	}

	if !finalSet {
		return "", MaxStepsExceededError{MaxSteps: e.MaxSteps}
	}

	return final, nil
}

func (e *Engine) runStreamStep(ctx context.Context, msgs []llm.Message, step int) ([]llm.Message, string, bool, error) {
	log := observability.LoggerWithTrace(ctx)
	acc := newStreamAccumulator(e)

	log.Debug().Int("step", step).Int("history", len(msgs)).Msg("engine_stream_step_start")
	schemas := e.resultRegistry(ctx).Schemas()
	log.Info().Strs("tools_sent_to_llm_stream", toolSchemaNames(schemas)).Msg("engine_tools_before_stream")

	msgs = e.enforceContextBudget(ctx, msgs, schemas)

	var msg llm.Message
	if found, err := e.loadCheckpoint(ctx, assistantCheckpointKey(step), &msg); err != nil {
		return nil, "", false, err
	} else if found {
		log.Info().Int("step", step).Msg("engine_stream_step_replay_assistant_checkpoint")
	} else {
		var requestID string
		err := e.withInferenceRecovery(ctx, step, func(ctx context.Context) error {
			providerMsgs, est := e.providerToolView(ctx, msgs, schemas)
			requestID = e.emitLLMRequest(ctx, providerMsgs, schemas, e.model())
			err := e.LLM.ChatStream(withComposition(ctx, est), providerMsgs, schemas, e.model(), acc.handler())
			if !acc.started {
				if next, ok := e.recoverOverflow(ctx, msgs, err); ok {
					msgs = next
					providerMsgs, est = e.providerToolView(ctx, msgs, schemas)
					requestID = e.emitLLMRequest(ctx, providerMsgs, schemas, e.model())
					err = e.LLM.ChatStream(withComposition(ctx, est), providerMsgs, schemas, e.model(), acc.handler())
				}
			}
			return err
		})
		if err != nil {
			log.Error().Err(err).Int("step", step).Msg("engine_stream_step_error")
			return nil, "", false, err
		}
		msg = acc.message(e, msgs)
		if requestID != "" && e.AgentTracer != nil {
			e.AgentTracer.Trace(AgentTrace{Type: "llm_request", Agent: e.AgentRole, Model: e.model(), Depth: e.AgentDepth, LLMRequestID: requestID})
		}
		if err := e.saveCheckpoint(ctx, assistantCheckpointKey(step), msg); err != nil {
			return nil, "", false, err
		}
	}

	msgs = append(msgs, msg)
	e.emitAssistantMessage(msg)
	e.emitContextMetrics(ctx, msgs, ContextMetricPhaseAssistantAdded, nil, 0)
	if len(msg.ToolCalls) == 0 {
		log.Info().Int("step", step).Int("final_len", len(msg.Content)).Msg("engine_stream_final")
		return msgs, msg.Content, true, nil
	}

	log.Info().Int("step", step).Int("tool_calls", len(msg.ToolCalls)).Msg("engine_stream_tool_calls")
	msgs, err := e.dispatchToolsAtStep(ctx, msgs, msg.ToolCalls, step)
	if err != nil {
		return nil, "", false, err
	}
	e.emitContextMetrics(ctx, msgs, ContextMetricPhaseToolAdded, nil, 0)
	return msgs, "", false, nil
}

func toolSchemaNames(schemas []llm.ToolSchema) []string {
	toolNames := make([]string, len(schemas))
	for i, s := range schemas {
		toolNames[i] = s.Name
	}
	return toolNames
}

type streamAccumulator struct {
	started          bool
	engine           *Engine
	content          string
	toolCalls        []llm.ToolCall
	images           []llm.GeneratedImage
	videos           []llm.GeneratedVideo
	thoughtSignature string
}

func newStreamAccumulator(e *Engine) *streamAccumulator {
	return &streamAccumulator{engine: e}
}

func (a *streamAccumulator) handler() *streamHandler {
	return &streamHandler{
		onDelta:            a.onDelta,
		onThoughtSummary:   a.onThoughtSummary,
		onThoughtSignature: a.onThoughtSignature,
		onToolCall:         a.onToolCall,
		onImage:            a.onImage,
		onVideo:            a.onVideo,
	}
}

func (a *streamAccumulator) onDelta(content string) {
	a.started = true
	a.content += content
	if a.engine.OnDelta != nil {
		a.engine.OnDelta(content)
	}
}

func (a *streamAccumulator) onThoughtSummary(summary string) {
	a.started = true
	if a.engine.OnThoughtSummary != nil {
		a.engine.OnThoughtSummary(summary)
	}
}

func (a *streamAccumulator) onThoughtSignature(sig string) {
	a.started = true
	a.thoughtSignature = sig
}

func (a *streamAccumulator) onToolCall(tc llm.ToolCall) {
	a.started = true
	a.toolCalls = append(a.toolCalls, tc)
}

func (a *streamAccumulator) onImage(img llm.GeneratedImage) {
	a.started = true
	a.images = append(a.images, img)
}

func (a *streamAccumulator) onVideo(video llm.GeneratedVideo) {
	a.started = true
	a.videos = append(a.videos, video)
}

func (a *streamAccumulator) message(e *Engine, msgs []llm.Message) llm.Message {
	toolCalls := llm.NormalizeToolCalls(a.toolCalls)
	toolCalls = e.ensureToolCallIDs(msgs, toolCalls)
	return llm.Message{
		Role:             "assistant",
		Content:          a.content,
		ToolCalls:        toolCalls,
		Images:           a.images,
		Videos:           a.videos,
		ThoughtSignature: a.thoughtSignature,
	}
}

func (e *Engine) emitAssistantMessage(msg llm.Message) {
	if e.OnAssistant != nil {
		e.OnAssistant(browserSafeEvent(msg))
	}
	if e.OnTurnMessage != nil {
		e.OnTurnMessage(browserSafeEvent(msg))
	}
}
