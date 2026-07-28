package agentd

import (
	"context"
	"strings"

	"github.com/rs/zerolog/log"

	"manifold/internal/durable"
)

// openDurableChatInputRequest identifies an approval prompt a durable run
// emitted but never resolved.
type openDurableChatInputRequest struct {
	requestID string
	sessionID string
}

// cancelOpenDurableChatInputRequests records an input_request_cancelled event
// for every prompt of a run that was never answered. A durable run suspends
// instead of blocking, so unlike the in-process requester there is no goroutine
// left holding the request to notice that the run went away; without this the
// client card stays on "Response required" forever.
func (a *app) cancelOpenDurableChatInputRequests(ctx context.Context, userID int64, runID, reason string) {
	if a == nil || a.durableStore == nil {
		return
	}
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return
	}
	open, err := a.openDurableChatInputRequests(ctx, userID, runID)
	if err != nil {
		log.Warn().Err(err).Str("run_id", runID).Msg("durable_chat_open_input_requests_failed")
		return
	}
	if reason = strings.TrimSpace(reason); reason == "" {
		reason = "Request cancelled"
	}
	for _, request := range open {
		payload := map[string]any{"type": "input_request_cancelled", "request_id": request.requestID, "error": reason, "run_id": runID}
		if request.sessionID != "" {
			payload["session_id"] = request.sessionID
		}
		if _, err := a.durableStore.AppendTaskEventOnce(ctx, runID, durableChatInputCancelEventKey(request.requestID), "chat.input_request_cancelled", map[string]any{"event": payload}); err != nil {
			log.Warn().Err(err).Str("run_id", runID).Str("request_id", request.requestID).Msg("durable_chat_cancel_input_request_failed")
		}
	}
}

// openDurableChatInputRequests replays a run's event log and returns the
// approval prompts that are still outstanding: emitted, not already cancelled,
// and without a stored answer.
func (a *app) openDurableChatInputRequests(ctx context.Context, userID int64, runID string) ([]openDurableChatInputRequest, error) {
	events, _, found, err := a.durableStore.ListTaskEvents(ctx, userID, runID, 0)
	if err != nil || !found {
		return nil, err
	}
	order := make([]string, 0, len(events))
	open := map[string]openDurableChatInputRequest{}
	for _, event := range events {
		payload, ok := durableChatEventPayload(event)
		if !ok {
			continue
		}
		requestID := durableChatPayloadString(payload, "request_id")
		if requestID == "" {
			continue
		}
		switch durableChatPayloadString(payload, "type") {
		case "input_request":
			if _, seen := open[requestID]; !seen {
				order = append(order, requestID)
			}
			open[requestID] = openDurableChatInputRequest{requestID: requestID, sessionID: durableChatPayloadString(payload, "session_id")}
		case "input_request_cancelled":
			delete(open, requestID)
		}
	}
	out := make([]openDurableChatInputRequest, 0, len(open))
	for _, requestID := range order {
		request, ok := open[requestID]
		if !ok {
			continue
		}
		answered, err := a.durableChatInputAnswered(ctx, runID, requestID)
		if err != nil {
			return nil, err
		}
		if !answered {
			out = append(out, request)
		}
	}
	return out, nil
}

// durableChatInputAnswered reports whether an answer for the request has
// already been checkpointed, in which case the run resumes with it rather than
// waiting on the prompt.
func (a *app) durableChatInputAnswered(ctx context.Context, runID, requestID string) (bool, error) {
	_, found, err := a.durableStore.GetCheckpoint(ctx, runID, durable.EventCheckpointKey(durableChatInputAnswerEvent(requestID)))
	return found, err
}

func durableChatInputCancelEventKey(requestID string) string {
	return "input-cancelled:" + strings.TrimSpace(requestID)
}

func durableChatPayloadString(payload map[string]any, key string) string {
	value, _ := payload[key].(string)
	return strings.TrimSpace(value)
}
