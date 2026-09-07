package skillbench

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"manifold/internal/agent/skillstate"
	"manifold/internal/llm"
)

// The oracles below play the warehouse perfectly in either execution mode, but
// each is restricted to the information its runtime actually puts in the
// prompt: the state-mode oracle reads the execution state, and the transcript
// oracle replays the message history. Holding the policy fixed and varying only
// the runtime is what makes the token comparison meaningful -- and it doubles
// as a check that the execution state really is a sufficient statistic for the
// task, since an oracle that could not find what it needed there would score
// below 1.0.

// parsedEvent is an observation decoded back into its event.
type parsedEvent struct {
	Kind  EventKind
	Item  string
	Shelf string
	Done  bool
}

// parseObservation decodes an observation, which is either a plain event line
// (the first step) or the JSON result of the previous action carrying the next
// event.
func parseObservation(observation string) parsedEvent {
	text := strings.TrimSpace(observation)
	if strings.HasPrefix(text, "{") {
		var result opResult
		if err := json.Unmarshal([]byte(text), &result); err == nil {
			if result.Done {
				return parsedEvent{Done: true}
			}
			text = result.NextEvent
		}
	}
	return parseEventLine(text)
}

func parseEventLine(text string) parsedEvent {
	quoted := quotedTokens(text)
	switch {
	case strings.Contains(text, "shipment received"):
		if len(quoted) > 0 {
			return parsedEvent{Kind: EventReceive, Item: quoted[0]}
		}
	case strings.Contains(text, "customer order placed"):
		if len(quoted) > 0 {
			return parsedEvent{Kind: EventOrder, Item: quoted[0]}
		}
	case strings.Contains(text, "closing for maintenance"):
		if len(quoted) > 0 {
			return parsedEvent{Kind: EventMaintenance, Shelf: quoted[0]}
		}
	}
	return parsedEvent{}
}

func quotedTokens(text string) []string {
	var out []string
	rest := text
	for {
		start := strings.IndexByte(rest, '"')
		if start < 0 {
			return out
		}
		rest = rest[start+1:]
		end := strings.IndexByte(rest, '"')
		if end < 0 {
			return out
		}
		out = append(out, rest[:end])
		rest = rest[end+1:]
	}
}

// decide chooses the correct action for an event given a world model.
func decide(event parsedEvent, inventory map[string]string, shelves int) (Action, bool) {
	switch event.Kind {
	case EventReceive:
		shelf, ok := firstEmptyShelf(inventory, shelves)
		if !ok {
			return Action{Kind: ActionWait}, true
		}
		return Action{Kind: ActionStore, Item: event.Item, Shelf: shelf}, true
	case EventOrder:
		shelf, ok := shelfHolding(inventory, event.Item)
		if !ok {
			// The world model lost track of the item, which is exactly the
			// failure this benchmark is designed to expose.
			return Action{Kind: ActionWait}, false
		}
		return Action{Kind: ActionShip, Item: event.Item, Shelf: shelf}, true
	case EventMaintenance:
		item, ok := inventory[event.Shelf]
		if !ok {
			return Action{Kind: ActionWait}, false
		}
		target, ok := firstEmptyShelf(inventory, shelves)
		if !ok {
			return Action{Kind: ActionWait}, true
		}
		return Action{Kind: ActionMove, Item: item, From: event.Shelf, Shelf: target}, true
	default:
		return Action{Kind: ActionWait}, true
	}
}

func shelfHolding(inventory map[string]string, item string) (string, bool) {
	for shelf, held := range inventory {
		if held == item {
			return shelf, true
		}
	}
	return "", false
}

func firstEmptyShelf(inventory map[string]string, shelves int) (string, bool) {
	for i := range shelves {
		name := fmt.Sprintf("shelf_%d", i)
		if _, taken := inventory[name]; !taken {
			return name, true
		}
	}
	return "", false
}

// applyToInventory folds one action result into a world model.
func applyToInventory(inventory map[string]string, result opResult) {
	if !result.OK {
		return
	}
	switch ActionKind(result.Applied) {
	case ActionStore:
		inventory[result.Shelf] = result.Item
	case ActionShip:
		delete(inventory, result.Shelf)
	case ActionMove:
		delete(inventory, result.From)
		inventory[result.Shelf] = result.Item
	}
}

// StateOracle plays the warehouse from the execution state alone. It never sees
// a transcript, so everything it knows came out of a patch it wrote earlier.
type StateOracle struct {
	Shelves int
	// Steps counts model calls.
	Steps int
}

func (o *StateOracle) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	o.Steps++
	state, observation := splitStatePrompt(msgs)

	inventory := map[string]string{}
	if raw, ok := state["inventory"].(map[string]any); ok {
		for shelf, item := range raw {
			if name, ok := item.(string); ok {
				inventory[shelf] = name
			}
		}
	}

	event := parseObservation(observation)
	if event.Done {
		return stepMessage(skillstate.Step{
			Reasoning: "every event has been handled",
			Patch:     skillstate.Patch{},
			Done:      true,
			Result:    fmt.Sprintf("handled all events; %d shelves occupied", len(inventory)),
		})
	}

	action, _ := decide(event, inventory, o.Shelves)
	patch := skillstate.Patch{}
	switch action.Kind {
	case ActionStore:
		patch["inventory"] = map[string]any{action.Shelf: action.Item}
	case ActionShip:
		patch["inventory"] = map[string]any{action.Shelf: nil}
	case ActionMove:
		patch["inventory"] = map[string]any{action.From: nil, action.Shelf: action.Item}
	}
	patch["processed"] = float64(o.Steps)

	args, _ := json.Marshal(map[string]any{
		"op": string(action.Kind), "item": action.Item, "shelf": action.Shelf, "from": action.From,
	})
	return stepMessage(skillstate.Step{
		Reasoning: oracleReasoning(event, action),
		Patch:     patch,
		Action:    &skillstate.Action{Tool: ToolName, Args: args},
	})
}

func (o *StateOracle) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolSchema, model string, h llm.StreamHandler) error {
	msg, err := o.Chat(ctx, msgs, tools, model)
	if err != nil {
		return err
	}
	for _, call := range msg.ToolCalls {
		h.OnToolCall(call)
	}
	return nil
}

func stepMessage(step skillstate.Step) (llm.Message, error) {
	args, err := json.Marshal(step)
	if err != nil {
		return llm.Message{}, err
	}
	return llm.Message{
		Role:      "assistant",
		ToolCalls: []llm.ToolCall{{Name: skillstate.StepToolName, ID: "step", Args: args}},
	}, nil
}

// splitStatePrompt pulls the execution state and the latest observation back
// out of a rendered state-mode prompt.
func splitStatePrompt(msgs []llm.Message) (map[string]any, string) {
	if len(msgs) == 0 {
		return nil, ""
	}
	body := msgs[len(msgs)-1].Content
	state := map[string]any{}
	if start := strings.Index(body, "```json\n"); start >= 0 {
		rest := body[start+len("```json\n"):]
		if end := strings.Index(rest, "\n```"); end >= 0 {
			_ = json.Unmarshal([]byte(rest[:end]), &state)
		}
	}
	observation := ""
	if idx := strings.Index(body, "Latest Observation:\n"); idx >= 0 {
		observation = body[idx+len("Latest Observation:\n"):]
	}
	return state, observation
}

// TranscriptOracle plays the warehouse by replaying the whole message history,
// which is what a conversational runtime requires of a model: the world model
// has to be reconstructed from accumulated text on every single step.
type TranscriptOracle struct {
	Shelves int
	Steps   int
}

func (o *TranscriptOracle) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	o.Steps++

	inventory := map[string]string{}
	observation := ""
	if len(msgs) > 0 {
		observation = msgs[len(msgs)-1].Content
	}
	for _, msg := range msgs {
		if msg.Role != "tool" {
			continue
		}
		var result opResult
		if err := json.Unmarshal([]byte(msg.Content), &result); err != nil {
			continue
		}
		applyToInventory(inventory, result)
	}

	event := parseObservation(observation)
	if event.Done {
		return llm.Message{
			Role:    "assistant",
			Content: fmt.Sprintf("handled all events; %d shelves occupied", len(inventory)),
		}, nil
	}

	action, _ := decide(event, inventory, o.Shelves)
	args, _ := json.Marshal(map[string]any{
		"op": string(action.Kind), "item": action.Item, "shelf": action.Shelf, "from": action.From,
	})
	return llm.Message{
		Role:      "assistant",
		Content:   oracleReasoning(event, action),
		ToolCalls: []llm.ToolCall{{Name: ToolName, ID: fmt.Sprintf("call-%d", o.Steps), Args: args}},
	}, nil
}

func (o *TranscriptOracle) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolSchema, model string, h llm.StreamHandler) error {
	msg, err := o.Chat(ctx, msgs, tools, model)
	if err != nil {
		return err
	}
	if msg.Content != "" {
		h.OnDelta(msg.Content)
	}
	for _, call := range msg.ToolCalls {
		h.OnToolCall(call)
	}
	return nil
}

// oracleReasoning is deliberately verbose. Reasoning is a real cost in a
// transcript runtime, where it is retained forever, and free in state mode,
// where it is discarded after the patch is applied.
func oracleReasoning(event parsedEvent, action Action) string {
	return fmt.Sprintf(
		"Reading the event: it is a %q event concerning item %q and shelf %q. "+
			"Checking the world model for the relevant shelf assignment, confirming the shelf is in the expected condition, "+
			"and then selecting %q as the operation that satisfies this event.",
		event.Kind, event.Item, event.Shelf, action.Kind)
}
