package tools

import (
	"context"
	"errors"
	"strings"
	"time"

	"manifold/internal/durable"
	"manifold/internal/signals"
)

func toolClass(name string) signals.ToolClass {
	switch {
	case strings.HasPrefix(name, "terminal_"):
		return signals.ToolTerminal
	case strings.HasPrefix(name, "file_"):
		return signals.ToolFiles
	case strings.HasPrefix(name, "rag_") || strings.HasPrefix(name, "codeqa_"):
		return signals.ToolRetrieval
	case name == "ask_agent" || name == "agent_call" || name == "delegate_to_team":
		return signals.ToolDelegation
	default:
		return signals.ToolOther
	}
}

func observeDispatch(ctx context.Context, t Tool) func(error) {
	r := signals.RecorderFrom(ctx)
	if r == nil {
		return nil
	}
	name := t.Name()
	// Browser drivers count at execution. A refusal or verified replay does not execute.
	if name == "browser" || name == "multi_tool_use_parallel" || name == "multi_tool_use.parallel" {
		return nil
	}
	start := time.Now()
	return func(err error) {
		if errors.Is(err, durable.ErrSuspended) {
			return
		}
		event := signals.ToolEnded{Class: toolClass(name), Duration: time.Since(start), Outcome: signals.OutcomeSuccess}
		switch {
		case errors.Is(err, context.Canceled):
			event.Outcome = signals.OutcomeCancelled
		case errors.Is(err, context.DeadlineExceeded):
			event.Outcome = signals.OutcomeTimeout
		case err != nil:
			event.Outcome = signals.OutcomeFailed
			event.Error = signals.ErrUnknown
		}
		r.Record(ctx, event)
	}
}
