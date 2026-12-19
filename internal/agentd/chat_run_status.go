package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/agent"
	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/signals"
)

// chatRunStatusEvent is the chat stream event that says what a run is doing
// between its visible outputs. It never carries generated content.
const chatRunStatusEvent = "run_status"

// Phases the host adds to those the engine reports.
const (
	chatRunPhasePausedSleep = "paused_sleep"
	chatRunPhaseReclaimed   = "reclaimed"
)

// buildChatRunStatusPayload stamps each status so a repeated phase in a later
// attempt is a new event rather than a replay of the earlier one.
func buildChatRunStatusPayload(status agent.InferenceStatus) map[string]any {
	payload := map[string]any{"type": chatRunStatusEvent, "phase": status.Phase, "step": status.Step, "at": time.Now().UTC().Format(time.RFC3339Nano)}
	if status.Try > 0 {
		payload["try"] = status.Try
	}
	if status.MaxTries > 0 {
		payload["max_tries"] = status.MaxTries
	}
	for key, value := range map[string]string{"strategy": status.Strategy, "kind": status.Kind, "reason": status.Reason} {
		if value != "" {
			payload[key] = value
		}
	}
	if status.Interrupted > 0 {
		payload["interrupted"] = status.Interrupted
	}
	return payload
}

// chatRunErrorPayload is the terminal error event of a failed run. A code
// tells the UI which recovery controls apply; the text is shown as is.
func chatRunErrorPayload(err error) map[string]any {
	payload := map[string]any{"type": "error", "data": "(error) " + err.Error(), "recoverable": true}
	var exhausted *agent.RecoveryExhaustedError
	switch {
	case errors.As(err, &exhausted):
		payload["code"] = "recovery_exhausted"
		payload["reason"] = exhausted.Reason
		if exhausted.Kind != "" {
			payload["kind"] = string(exhausted.Kind)
		}
		payload["tries"] = exhausted.Tries
	default:
		if llm.LocalNetworkBlocked(err) {
			payload["data"] = "(error) " + err.Error() + ". " + llm.LocalNetworkAdvice
		}
		if limit, ok := llm.AsOutputLimit(err); ok {
			payload["code"] = "output_limit"
			payload["kind"] = string(limit.Kind)
		}
	}
	return payload
}

// isOutputLimitFailure classifies a stored task error. The typed error is
// gone by the time the terminal transition is observed.
func isOutputLimitFailure(text string) bool {
	return strings.Contains(text, "max_output_tokens") || strings.Contains(text, "output limit")
}

func interruptReason(reason string) (signals.InterruptReason, string) {
	switch reason {
	case durable.RunErrorPaused:
		return signals.InterruptSystemSleep, chatRunPhasePausedSleep
	case durable.RunErrorWorkerStopped:
		return signals.InterruptWorkerStopped, chatRunPhaseReclaimed
	default:
		return signals.InterruptLeaseExpired, chatRunPhaseReclaimed
	}
}

// observeDurableInterrupt records a run that stopped without ending and tells
// the chat stream, so the UI can show a pause instead of silent "working".
func (a *app) observeDurableInterrupt(ctx context.Context, task durable.Task, reason string) {
	if !isDesktopChatRoot(task) {
		return
	}
	kind, phase := interruptReason(reason)
	if a.recorder != nil {
		c := signals.CorrelationFrom(ctx)
		c.RunID, c.TaskID, c.Operation = task.ID, task.ID, signals.OperationChat
		if c.SpanID == "" {
			c = c.ChildSpan()
		}
		a.recorder.Record(signals.WithCorrelation(ctx, c), signals.RunInterrupted{Reason: kind})
	}
	if a.durableStore == nil {
		return
	}
	metadata := durableChatTaskMetadataFromTask(task)
	event := map[string]any{"type": chatRunStatusEvent, "phase": phase, "reason": string(kind), "attempt": task.Attempt, "run_id": task.ID, "session_id": metadata.sessionID, "at": time.Now().UTC().Format(time.RFC3339Nano)}
	// The handler of this run is not writing: it has returned, or has not
	// started. A controller context appends outside any claim.
	if _, err := a.durableStore.AppendTaskEvent(context.WithoutCancel(controllerContext(ctx)), task.ID, "chat."+chatRunStatusEvent, map[string]any{"event": event}); err != nil {
		log.Warn().Err(err).Str("task_id", task.ID).Msg("durable_chat_interrupt_event_failed")
	}
}

// controllerContext drops the task claim from ctx so a write is checked as a
// manual control event, not as the interrupted run.
func controllerContext(ctx context.Context) context.Context {
	return durable.WithoutTaskContext(ctx)
}

// grantRecoveryBudget marks an explicit resume. The engine reads the epoch and
// gives each model step a new, smaller recovery budget instead of refusing
// again at once.
func (a *app) grantRecoveryBudget(ctx context.Context, taskID string) {
	replacer, ok := a.durableStore.(durable.CheckpointReplacer)
	if !ok {
		return
	}
	var epoch struct {
		N int `json:"n"`
	}
	if raw, found, err := a.durableStore.GetCheckpoint(ctx, taskID, "recovery:epoch"); err == nil && found {
		_ = json.Unmarshal(raw, &epoch)
	}
	epoch.N++
	raw, _ := json.Marshal(epoch)
	if err := replacer.ReplaceCheckpoint(ctx, taskID, "recovery:epoch", raw); err != nil {
		log.Warn().Err(err).Str("task_id", taskID).Msg("durable_chat_recovery_grant_failed")
	}
}
