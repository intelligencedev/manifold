package agentd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"manifold/internal/agent"
	"manifold/internal/agent/inputrequest"
	"manifold/internal/durable"
	"manifold/internal/fleet"
	"manifold/internal/llm"
)

type durableChatEventWriter struct {
	ctx       context.Context
	taskID    string
	sessionID string
	mu        sync.Mutex
	nextKey   int64
	prior     map[[sha256.Size]byte]struct{}
	thoughts  []*thoughtStream
	now       func() time.Time
}

func newDurableChatEventWriter(ctx context.Context, taskID, sessionID string) *durableChatEventWriter {
	writer := &durableChatEventWriter{ctx: ctx, taskID: strings.TrimSpace(taskID), sessionID: strings.TrimSpace(sessionID), prior: map[[sha256.Size]byte]struct{}{}, now: time.Now}
	tc, hasTask := durable.FromContext(ctx)
	if hasTask && tc.Store != nil {
		events, _, _, err := tc.Store.ListTaskEvents(ctx, tc.Task.UserID, tc.Task.ID, 0)
		if err == nil {
			requestFingerprints := map[string][sha256.Size]byte{}
			var unfinished unfinishedChatText
			for _, event := range events {
				if event.Sequence > writer.nextKey {
					writer.nextKey = event.Sequence
				}
				eventPayload, ok := durableChatEventPayload(event)
				if !ok {
					continue
				}
				unfinished.observe(eventPayload)
				if eventPayload["type"] == "delta" {
					continue
				}
				fingerprint := durableChatEventFingerprint(eventPayload)
				writer.prior[fingerprint] = struct{}{}
				switch durableChatPayloadString(eventPayload, "type") {
				case "input_request":
					requestFingerprints[durableChatPayloadString(eventPayload, "request_id")] = fingerprint
				case "input_request_cancelled":
					// The prompt was closed out while the run was down. Drop it
					// from the replay filter so a retried run asks again
					// instead of leaving the card cancelled and unanswerable.
					if prior, ok := requestFingerprints[durableChatPayloadString(eventPayload, "request_id")]; ok {
						delete(writer.prior, prior)
					}
				}
			}
			// An attempt that stopped mid-reply left text no checkpoint kept.
			// This attempt writes that step again, so take it back first.
			if unfinished.units > 0 {
				writer.Write(map[string]any{"type": "delta_rollback", "count": unfinished.units, "attempt": tc.Run.Attempt})
			}
		}
	}
	return writer
}

// unfinishedChatText measures the reply text streamed since the last event
// that closes a model step, in the UTF-16 code units the UI slices by. Only
// events emitted while a model call is still streaming leave it open; anything
// else (a tool call, a prompt, an added assistant message, a final) means the
// step finished and its text is kept on resume.
type unfinishedChatText struct {
	units int
}

func (u *unfinishedChatText) observe(payload map[string]any) {
	switch durableChatPayloadString(payload, "type") {
	case "delta":
		// Deltas keep their surrounding spaces; never trim them here.
		data, _ := payload["data"].(string)
		u.units += len(utf16.Encode([]rune(data)))
	case "delta_rollback":
		if count, ok := payload["count"].(float64); ok {
			u.units = max(0, u.units-int(count))
		}
	case "thought_summary", "agent_thought_summary", "run_started", "memory_context", chatRunStatusEvent:
	case "context_metrics":
		if durableChatPayloadString(payload, "phase") == agent.ContextMetricPhaseAssistantAdded {
			u.units = 0
		}
	default:
		u.units = 0
	}
}

func (w *durableChatEventWriter) Write(payload any) {
	if w == nil {
		return
	}
	eventPayload, err := encodeChatEvent(durableChatJSONSafe(payload))
	if err != nil {
		log.Warn().Msg("durable_chat_event_encoding_failed")
		return
	}
	if strings.TrimSpace(w.sessionID) != "" {
		eventPayload["session_id"] = w.sessionID
	}
	if strings.TrimSpace(w.taskID) != "" {
		eventPayload["run_id"] = w.taskID
	}
	// Keep sequence allocation and insertion in the same order.
	w.mu.Lock()
	defer w.mu.Unlock()
	if text, ok := chatThoughtText(eventPayload); ok {
		w.writeThought(eventPayload, text)
		return
	}
	w.endThoughts(eventPayload)
	w.record(eventPayload)
}

// record stores one event. The caller holds w.mu.
func (w *durableChatEventWriter) record(eventPayload map[string]any) {
	typ := durableChatPayloadString(eventPayload, "type")
	name := "chat.event"
	if typ != "" {
		name = "chat." + typ
	}
	// Distinct deltas can have identical content and must never be coalesced.
	var fingerprint [sha256.Size]byte
	if typ != "delta" {
		fingerprint = durableChatEventFingerprint(eventPayload)
		if _, ok := w.prior[fingerprint]; ok {
			return
		}
	}
	w.nextKey++
	eventKey := fmt.Sprintf("event:%012d", w.nextKey)
	if _, err := durable.RecordEventOnce(w.ctx, eventKey, name, map[string]any{"event": eventPayload}); err != nil {
		log.Warn().Msg("durable_chat_record_event_failed")
		return
	}
	// Retried final callbacks within this attempt share the replay identity.
	// Publish only after the store acknowledged the insert.
	if typ == "final" {
		w.prior[fingerprint] = struct{}{}
	}
}

func (w *durableChatEventWriter) WriteText(string) {}

type durableInputRequester struct {
	writer    *durableChatEventWriter
	session   string
	runID     string
	userID    *int64
	bus       *fleet.Bus
	onRequest func(ctx context.Context, runID string, req inputrequest.Request)
}

func (r durableInputRequester) RequestInfo(ctx context.Context, req inputrequest.Request) (inputrequest.Response, error) {
	if strings.TrimSpace(req.ToolID) != "" {
		req.ID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(r.runID+":input:"+strings.TrimSpace(req.ToolID))).String()
	}
	if strings.TrimSpace(req.ID) == "" {
		return inputrequest.Response{}, errors.New("input request id is required")
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = time.Now().UTC()
	}
	if r.onRequest != nil {
		r.onRequest(ctx, r.runID, req)
	}
	if r.writer != nil {
		r.writer.Write(inputRequestEventPayload(req, r.session, r.runID))
	}
	if r.bus != nil {
		r.bus.Publish(fleet.Event{Kind: fleet.EventInputRequest, RunID: r.runID, SessionID: r.session, CallID: req.CallID, ParentCallID: req.ParentCallID, ToolID: req.ToolID, Agent: req.Agent, Depth: req.Depth, UserID: derefInputUserID(r.userID), Data: map[string]any{"request_id": req.ID, "question": req.Question, "reason": req.Reason}})
	}
	resp, err := durable.AwaitEvent[inputrequest.Response](ctx, durableChatInputAnswerEvent(req.ID), 0)
	if err != nil {
		return inputrequest.Response{}, err
	}
	if strings.TrimSpace(resp.RequestID) == "" {
		resp.RequestID = req.ID
	}
	if resp.RespondedAt.IsZero() {
		resp.RespondedAt = time.Now().UTC()
	}
	return resp, nil
}

func durableChatInputAnswerEvent(requestID string) string {
	return "chat.input_answer." + strings.TrimSpace(requestID)
}

func durableChatStreamPayload(runID string, event durable.Event) map[string]any {
	payload, ok := durableChatEventPayload(event)
	if !ok {
		payload = durableChatPayloadMap(event.Payload)
	}
	payload["sequence"] = event.Sequence
	payload["run_id"] = runID
	return payload
}

func durableChatEventPayload(event durable.Event) (map[string]any, bool) {
	raw, ok := event.Payload["event"]
	if !ok {
		return nil, false
	}
	return durableChatPayloadMap(raw), true
}

func durableChatPayloadMap(payload any) map[string]any {
	out, err := encodeChatEvent(payload)
	if err != nil {
		return map[string]any{"type": "event"}
	}
	return out
}

func encodeChatEvent(payload any) (map[string]any, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{"type": "event", "data": string(raw)}, nil
	}
	if out == nil {
		out = map[string]any{"type": "event"}
	}
	return out, nil
}

func durableChatJSONSafe(value any) any {
	switch v := value.(type) {
	case nil:
		return nil
	case json.RawMessage:
		return durableChatSafeRawMessage(v)
	case []json.RawMessage:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, durableChatSafeRawMessage(item))
		}
		return out
	case []llm.Message:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, durableChatJSONSafe(item))
		}
		return out
	case llm.Message:
		return map[string]any{"role": v.Role, "content": v.Content, "tool_id": v.ToolID, "tool_calls": durableChatJSONSafe(v.ToolCalls), "images": v.Images, "compaction": v.Compaction, "thought_signature": v.ThoughtSignature}
	case []llm.ToolCall:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, durableChatJSONSafe(item))
		}
		return out
	case llm.ToolCall:
		return map[string]any{"name": v.Name, "args": durableChatSafeRawMessage(v.Args), "id": v.ID, "thought_signature": v.ThoughtSignature}
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = durableChatJSONSafe(item)
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, durableChatJSONSafe(item))
		}
		return out
	default:
		return value
	}
}

func durableCheckpointJSONSafe(value any) any {
	switch v := value.(type) {
	case nil:
		return nil
	case json.RawMessage:
		return durableChatSafeRawMessage(v)
	case []json.RawMessage:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, durableChatSafeRawMessage(item))
		}
		return out
	case []llm.Message:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, durableCheckpointJSONSafe(item))
		}
		return out
	case llm.Message:
		return map[string]any{"Role": v.Role, "Content": v.Content, "ToolID": v.ToolID, "ToolCalls": durableCheckpointJSONSafe(v.ToolCalls), "Images": v.Images, "Compaction": v.Compaction, "ThoughtSignature": v.ThoughtSignature}
	case []llm.ToolCall:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, durableCheckpointJSONSafe(item))
		}
		return out
	case llm.ToolCall:
		return map[string]any{"Name": v.Name, "Args": durableChatSafeRawMessage(v.Args), "ID": v.ID, "ThoughtSignature": v.ThoughtSignature}
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = durableCheckpointJSONSafe(item)
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, durableCheckpointJSONSafe(item))
		}
		return out
	default:
		return value
	}
}

func durableChatSafeRawMessage(raw json.RawMessage) any {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return map[string]any{}
	}
	if json.Valid([]byte(trimmed)) {
		var out any
		if err := json.Unmarshal([]byte(trimmed), &out); err == nil {
			return out
		}
	}
	return trimmed
}

func durableChatEventFingerprint(payload map[string]any) [sha256.Size]byte {
	clone := make(map[string]any, len(payload))
	for key, value := range payload {
		if key != "sequence" {
			clone[key] = value
		}
	}
	if typ, _ := clone["type"].(string); typ == "input_request" {
		delete(clone, "created_at")
	}
	// The replay index retains fixed-size keys, never copies of chat messages.
	raw, _ := json.Marshal(clone)
	return sha256.Sum256(raw)
}
