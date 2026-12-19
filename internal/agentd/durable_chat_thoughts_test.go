package agentd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
)

// recordedThoughts lists a run's events as "type:text", for thoughts and deltas.
func recordedThoughts(t *testing.T, store durable.Store, taskID string) []string {
	t.Helper()
	events, _, _, err := store.ListTaskEvents(context.Background(), systemUserID, taskID, 0)
	require.NoError(t, err)
	var out []string
	for _, event := range events {
		payload, ok := durableChatEventPayload(event)
		if !ok {
			continue
		}
		text, isThought := chatThoughtText(payload)
		if !isThought {
			text, _ = payload["data"].(string)
		}
		out = append(out, durableChatPayloadString(payload, "type")+":"+text)
	}
	return out
}

func thoughtWriter(t *testing.T) (*durableChatEventWriter, durable.Store, string, *time.Time) {
	t.Helper()
	store := durable.NewMemoryStore()
	_, task := spawnDurableChatTestRun(t, store)
	writer := chatAttempt(t, store, task, "worker-1")
	clock := time.Unix(0, 0)
	writer.now = func() time.Time { return clock }
	return writer, store, task.ID, &clock
}

func TestDurableChatThoughtsAreRecordedAsOccasionalSnapshots(t *testing.T) {
	t.Parallel()
	writer, store, taskID, clock := thoughtWriter(t)
	var thought strings.Builder
	for range 5000 {
		thought.WriteString("word ")
		writer.Write(map[string]any{"type": "thought_summary", "data": thought.String()})
		*clock = clock.Add(5 * time.Millisecond)
	}
	writer.Write(map[string]any{"type": "delta", "data": "Answer"})

	got := recordedThoughts(t, store, taskID)
	require.Less(t, len(got), 60)
	require.Equal(t, "delta:Answer", got[len(got)-1])
	require.Equal(t, "thought_summary:"+thought.String(), got[len(got)-2], "the whole thought comes before the answer")
	total := 0
	for _, event := range got {
		total += len(event)
	}
	require.Less(t, total, 60*thought.Len())
}

func TestDurableChatThoughtsKeepEachThoughtAndAgentApart(t *testing.T) {
	t.Parallel()
	writer, store, taskID, _ := thoughtWriter(t)
	own := func(text string) { writer.Write(map[string]any{"type": "thought_summary", "data": text}) }
	agentThought := func(callID, text string) {
		writer.Write(map[string]any{"type": "agent_thought_summary", "call_id": callID, "thought_summary": text})
	}
	own("a")
	own("a b")
	agentThought("c1", "x")
	agentThought("c1", "x y")
	own("second")
	own("second thought")
	writer.Write(map[string]any{"type": "delta", "data": "hi"})
	writer.Write(map[string]any{"type": "final", "data": "hi"})

	require.Equal(t, []string{
		"thought_summary:a", "agent_thought_summary:x",
		"thought_summary:a b", "thought_summary:second", "thought_summary:second thought", "delta:hi",
		"agent_thought_summary:x y", "final:hi",
	}, recordedThoughts(t, store, taskID))
}

func TestLatestThoughtsDropsOnlySupersededSnapshots(t *testing.T) {
	t.Parallel()
	event := func(sequence int64, payload map[string]any) durable.Event {
		return durable.Event{Sequence: sequence, Name: "chat." + payload["type"].(string), Payload: map[string]any{"event": payload}}
	}
	thought := func(sequence int64, text string) durable.Event {
		return event(sequence, map[string]any{"type": "thought_summary", "data": text})
	}
	events := []durable.Event{
		thought(1, "a"), thought(2, "a b"),
		event(3, map[string]any{"type": "delta", "data": "a"}),
		event(4, map[string]any{"type": "agent_thought_summary", "call_id": "c1", "thought_summary": "new"}),
		thought(5, "new"), thought(6, "new thought"),
		event(7, map[string]any{"type": "input_request", "request_id": "r1"}),
		thought(8, "last"),
	}
	var sequences []int64
	for _, kept := range latestThoughts(events) {
		sequences = append(sequences, kept.Sequence)
	}
	require.Equal(t, []int64{2, 3, 4, 6, 7, 8}, sequences)
	require.Empty(t, latestThoughts(nil))
}
