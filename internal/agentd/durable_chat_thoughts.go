package agentd

import (
	"slices"
	"strings"
	"time"

	"manifold/internal/durable"
)

// A thought event carries the whole thought so far, and providers send one per
// token. Recording each of them makes a run's history grow with the square of
// its thinking: one 95 second thought filled 258 MB, and replaying that froze
// the window. Snapshots are therefore recorded at most this often, and only
// once the thought has grown by a fixed share, which bounds the total to a
// multiple of the finished thought however long it gets. The event stream
// polls at the same interval, so a live view loses nothing.
const (
	thoughtSnapshotInterval    = 500 * time.Millisecond
	thoughtSnapshotGrowthShare = 50
)

// thoughtStream is one agent's thought in progress.
type thoughtStream struct {
	callID     string
	recorded   string
	recordedAt time.Time
	// pending is the newest snapshot not recorded yet, or nil.
	pending     map[string]any
	pendingText string
}

func (s *thoughtStream) latest() string {
	if s.pending != nil {
		return s.pendingText
	}
	return s.recorded
}

// due reports whether text is worth another snapshot.
func (s *thoughtStream) due(text string, now time.Time) bool {
	return now.Sub(s.recordedAt) >= thoughtSnapshotInterval &&
		(len(text)-len(s.recorded))*thoughtSnapshotGrowthShare >= len(text)
}

// chatThoughtText returns the thought an event carries, if it is one.
func chatThoughtText(payload map[string]any) (string, bool) {
	var text string
	switch durableChatPayloadString(payload, "type") {
	case "thought_summary":
		text, _ = payload["data"].(string)
	case "agent_thought_summary":
		text, _ = payload["thought_summary"].(string)
	default:
		return "", false
	}
	return text, true
}

// writeThought records a snapshot when one is due and otherwise holds it until
// the next one or until the thought ends. The caller holds w.mu.
func (w *durableChatEventWriter) writeThought(payload map[string]any, text string) {
	callID := durableChatPayloadString(payload, "call_id")
	now := w.now()
	index := slices.IndexFunc(w.thoughts, func(s *thoughtStream) bool { return s.callID == callID })
	if index < 0 {
		w.thoughts = append(w.thoughts, &thoughtStream{callID: callID, recorded: text, recordedAt: now})
		w.record(payload)
		return
	}
	stream := w.thoughts[index]
	if strings.HasPrefix(text, stream.latest()) {
		if !stream.due(text, now) {
			stream.pending, stream.pendingText = payload, text
			return
		}
	} else if stream.pending != nil {
		// A new thought began. Keep the end of the one before it.
		w.record(stream.pending)
	}
	stream.pending, stream.pendingText = nil, ""
	stream.recorded, stream.recordedAt = text, now
	w.record(payload)
}

// endThoughts records what is held for the agent an event belongs to, so a
// thought is complete before whatever follows it. The run's own final or error
// ends every thought. The caller holds w.mu.
func (w *durableChatEventWriter) endThoughts(payload map[string]any) {
	typ := durableChatPayloadString(payload, "type")
	callID := durableChatPayloadString(payload, "call_id")
	w.thoughts = slices.DeleteFunc(w.thoughts, func(stream *thoughtStream) bool {
		if stream.callID != callID && typ != "final" && typ != "error" {
			return false
		}
		if stream.pending != nil {
			w.record(stream.pending)
		}
		return true
	})
}

// latestThoughts drops each thought snapshot that a later one in events
// extends. Runs recorded before snapshots were limited hold thousands of them,
// and a client shows only the last. The final event is always kept, so the
// sequence a client has reached is unchanged.
func latestThoughts(events []durable.Event) []durable.Event {
	later := map[string]string{}
	kept := make([]durable.Event, 0, len(events))
	for _, event := range slices.Backward(events) {
		if event.Name == "chat.thought_summary" || event.Name == "chat.agent_thought_summary" {
			payload, _ := event.Payload["event"].(map[string]any)
			if text, ok := chatThoughtText(payload); ok {
				key := event.Name + "\x00" + durableChatPayloadString(payload, "call_id")
				if next, seen := later[key]; seen && strings.HasPrefix(next, text) {
					continue
				}
				later[key] = text
			}
		}
		kept = append(kept, event)
	}
	slices.Reverse(kept)
	return kept
}
