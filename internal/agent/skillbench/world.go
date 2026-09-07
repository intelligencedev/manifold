package skillbench

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

// ToolName is the single environment action exposed to the agent.
const ToolName = "warehouse_op"

// World holds warehouse ground truth, delivers events, and scores the actions
// taken against them. Stepping the world is what delivers the next event, so an
// agent only ever learns about the world through the consequences of its own
// actions.
type World struct {
	mu        sync.Mutex
	gen       *generator
	occupancy map[string]string
	step      int
	current   Event
	// history records the events delivered, for determinism checks.
	history    []Event
	correct    int
	actionable int
}

// NewWorld starts a world and generates its first event.
func NewWorld(cfg Config) *World {
	w := &World{
		gen:       newGenerator(cfg),
		occupancy: make(map[string]string, cfg.normalized().Shelves),
	}
	w.current = w.gen.next(0, w.occupancy)
	w.recordCurrent()
	return w
}

func (w *World) recordCurrent() {
	if w.current.Kind == EventNone {
		return
	}
	w.history = append(w.history, w.current)
	w.actionable++
}

// FirstObservation is the event the agent starts on.
func (w *World) FirstObservation() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.current.Observation()
}

// Score reports correct actions over actionable events, the paper's metric.
func (w *World) Score() float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.actionable == 0 {
		return 1
	}
	return float64(w.correct) / float64(w.actionable)
}

// Stats reports the raw counters behind Score.
func (w *World) Stats() (correct, actionable int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.correct, w.actionable
}

// Events returns the events delivered so far.
func (w *World) Events() []Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Event(nil), w.history...)
}

// Occupancy returns a copy of the true shelf assignments.
func (w *World) Occupancy() map[string]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make(map[string]string, len(w.occupancy))
	for shelf, item := range w.occupancy {
		out[shelf] = item
	}
	return out
}

// opResult is what the environment reports back after an action. It states what
// happened and delivers the next event; it never describes the world, so an
// agent that wants a world model has to build one.
type opResult struct {
	OK        bool   `json:"ok"`
	Applied   string `json:"applied,omitempty"`
	Item      string `json:"item,omitempty"`
	Shelf     string `json:"shelf,omitempty"`
	From      string `json:"from,omitempty"`
	Error     string `json:"error,omitempty"`
	NextEvent string `json:"next_event,omitempty"`
	Done      bool   `json:"done,omitempty"`
}

// Apply executes one action against ground truth, scores it against the event
// currently outstanding, and generates the next event.
func (w *World) Apply(action Action) opResult {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.current.Kind == EventNone {
		return opResult{OK: false, Error: "no further events", Done: true}
	}

	result := w.applyLocked(w.current, action)

	w.step++
	w.current = w.gen.next(w.step, w.occupancy)
	w.recordCurrent()
	if w.current.Kind == EventNone {
		result.Done = true
	} else {
		result.NextEvent = w.current.Observation()
	}
	return result
}

// applyLocked mutates ground truth and decides whether the action satisfied the
// event. Correctness is judged against the live world, not against a
// pre-computed answer: the agent chooses its own shelves, so any empty
// destination is as good as any other.
func (w *World) applyLocked(event Event, action Action) opResult {
	switch action.Kind {
	case ActionStore:
		if _, taken := w.occupancy[action.Shelf]; taken {
			return opResult{OK: false, Error: fmt.Sprintf("shelf %q is already occupied", action.Shelf)}
		}
		if action.Shelf == "" {
			return opResult{OK: false, Error: "store requires a destination shelf"}
		}
		w.occupancy[action.Shelf] = action.Item
		if event.Kind == EventReceive && action.Item == event.Item {
			w.correct++
		}
	case ActionShip:
		item, ok := w.occupancy[action.Shelf]
		if !ok {
			return opResult{OK: false, Error: fmt.Sprintf("shelf %q is empty", action.Shelf)}
		}
		if item != action.Item {
			return opResult{OK: false, Error: fmt.Sprintf("shelf %q holds %q, not %q", action.Shelf, item, action.Item)}
		}
		delete(w.occupancy, action.Shelf)
		if event.Kind == EventOrder && action.Item == event.Item {
			w.correct++
		}
	case ActionMove:
		item, ok := w.occupancy[action.From]
		if !ok {
			return opResult{OK: false, Error: fmt.Sprintf("shelf %q is empty", action.From)}
		}
		if _, taken := w.occupancy[action.Shelf]; taken {
			return opResult{OK: false, Error: fmt.Sprintf("shelf %q is already occupied", action.Shelf)}
		}
		delete(w.occupancy, action.From)
		w.occupancy[action.Shelf] = item
		if event.Kind == EventMaintenance && action.From == event.Shelf {
			w.correct++
		}
	case ActionWait:
		// A wait is never right: every generated event is answerable.
	default:
		return opResult{OK: false, Error: fmt.Sprintf("unknown op %q", action.Kind)}
	}

	return opResult{
		OK:      true,
		Applied: string(action.Kind),
		Item:    action.Item,
		Shelf:   action.Shelf,
		From:    action.From,
	}
}

// Tool exposes the world as an agent tool. Both execution modes dispatch
// through it, so the environment is identical across the comparison.
type Tool struct {
	World *World
	// Calls counts dispatches, for sanity-checking a run.
	Calls int
}

func (t *Tool) Name() string { return ToolName }

func (t *Tool) JSONSchema() map[string]any {
	return map[string]any{
		"type":        "object",
		"description": "Perform one warehouse operation and receive the next event.",
		"properties": map[string]any{
			"op": map[string]any{
				"type":        "string",
				"enum":        []any{string(ActionStore), string(ActionShip), string(ActionMove), string(ActionWait)},
				"description": "The operation to perform.",
			},
			"item":  map[string]any{"type": "string", "description": "Item identifier."},
			"shelf": map[string]any{"type": "string", "description": "Destination shelf for store and move, source shelf for ship."},
			"from":  map[string]any{"type": "string", "description": "Source shelf for a move."},
		},
		"required": []any{"op"},
	}
}

func (t *Tool) Call(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Op    string `json:"op"`
		Item  string `json:"item"`
		Shelf string `json:"shelf"`
		From  string `json:"from"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return opResult{OK: false, Error: fmt.Sprintf("invalid arguments: %v", err)}, nil
	}
	t.Calls++
	return t.World.Apply(Action{
		Kind:  ActionKind(args.Op),
		Item:  args.Item,
		Shelf: args.Shelf,
		From:  args.From,
	}), nil
}
