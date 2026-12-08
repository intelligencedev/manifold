package agent

import (
	"context"
	"manifold/internal/llm"
	"manifold/internal/observability"
)

func (e *Engine) runWithReMem(ctx context.Context, userInput string, history []llm.Message, stream bool) (string, []string, error) {
	log := observability.LoggerWithTrace(ctx)
	var reasoningTrace []string
	if !e.DisableEvolvingMemory && e.ReMemController != nil {
		var err error
		_, reasoningTrace, err = e.ReMemController.Execute(ctx, userInput, nil)
		if err != nil {
			log.Warn().Err(err).Msg("remem_failed_continuing_with_main_loop")
		}
	}
	msgs, err := e.prepareRunMessages(ctx, userInput, history, stream)
	if err != nil {
		return "", reasoningTrace, err
	}
	if e.HarnessEnabled {
		cfg := e.effectiveHarnessConfig()
		log.Info().Str("mode", string(cfg.Mode)).Bool("stream", stream).Msg("remem_continuing_with_harness_loop")
		var final string
		var err error
		if stream {
			final, err = e.runHarnessStreamLoop(ctx, msgs)
		} else {
			final, err = e.runHarnessLoop(ctx, msgs)
		}
		if err != nil {
			return "", reasoningTrace, err
		}
		return final, reasoningTrace, nil
	}

	// ReMem historically uses the streaming final provider call even for Run.
	final, err := e.runStreamLoop(ctx, msgs)
	return final, reasoningTrace, err
}
