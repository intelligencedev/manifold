// Package skillbench reproduces the SkillExecBench warehouse environment from
// "SKILL.state: Scalable Long-Horizon Agent Skills" (arXiv:2608.26263,
// Appendix B, Algorithm 2) so Manifold's execution modes can be measured
// against each other on the paper's own task.
//
// The environment is deliberately adversarial to transcript-based runtimes: it
// reports events rather than world state, so an agent that does not maintain a
// world model has to reconstruct one from the whole history.
//
// Events are generated against the live world rather than pre-computed. The
// agent chooses where to store items, so a pre-computed stream would reference
// shelves the agent never used; generating from live occupancy keeps every
// event answerable. Generation stays deterministic: the same seed and the same
// agent always produce the same run.
package skillbench

import (
	"fmt"
	rand "math/rand/v2"
	"sort"
)

// DefaultShelves matches the paper's warehouse size.
const DefaultShelves = 500

// EventKind is the type of warehouse event delivered at a step.
type EventKind string

const (
	// EventReceive delivers an item that must be stored on an empty shelf.
	EventReceive EventKind = "receive"
	// EventOrder requests an item that must be shipped from its shelf.
	EventOrder EventKind = "order"
	// EventMaintenance closes a shelf, so its item must move elsewhere.
	EventMaintenance EventKind = "maintenance"
	// EventNone is the terminal marker once the horizon is exhausted.
	EventNone EventKind = ""
)

// Event is one step's observation.
type Event struct {
	Step int
	Kind EventKind
	// Item is the item identifier for receive and order events.
	Item string
	// Shelf is the shelf under maintenance, or the shelf an ordered item
	// occupies. It is empty for receive events, where the agent picks.
	Shelf string
}

// Observation renders the event the way the environment reports it: as news,
// never as a snapshot of the world.
func (e Event) Observation() string {
	switch e.Kind {
	case EventReceive:
		return fmt.Sprintf("Event %d: shipment received. Item %q is on the dock and must be stored on an empty shelf.", e.Step, e.Item)
	case EventOrder:
		return fmt.Sprintf("Event %d: customer order placed for item %q. Ship it from whichever shelf holds it.", e.Step, e.Item)
	case EventMaintenance:
		return fmt.Sprintf("Event %d: shelf %q is closing for maintenance. Move whatever it holds to an empty shelf.", e.Step, e.Shelf)
	default:
		return fmt.Sprintf("Event %d: no action required.", e.Step)
	}
}

// ActionKind is a warehouse operation.
type ActionKind string

const (
	ActionStore ActionKind = "store"
	ActionShip  ActionKind = "ship"
	ActionMove  ActionKind = "move"
	ActionWait  ActionKind = "wait"
)

// Action is a warehouse operation an agent may take.
type Action struct {
	Kind ActionKind
	Item string
	// Shelf is the destination for store and move, and the source for ship.
	Shelf string
	// From is the source shelf for a move.
	From string
}

// Config parameterizes a warehouse run.
type Config struct {
	Seed    uint64
	Horizon int
	Shelves int
}

func (c Config) normalized() Config {
	if c.Shelves <= 0 {
		c.Shelves = DefaultShelves
	}
	if c.Horizon < 0 {
		c.Horizon = 0
	}
	return c
}

// generator produces events from live occupancy using a seeded stream.
type generator struct {
	cfg     Config
	rng     *rand.Rand
	names   []string
	itemSeq int
}

func newGenerator(cfg Config) *generator {
	cfg = cfg.normalized()
	names := make([]string, cfg.Shelves)
	for i := range cfg.Shelves {
		names[i] = fmt.Sprintf("shelf_%d", i)
	}
	return &generator{
		cfg:   cfg,
		rng:   rand.New(rand.NewPCG(cfg.Seed, cfg.Seed)),
		names: names,
	}
}

// next picks the following event given the world as it actually is. Only
// answerable events are generated, so every event counts toward the score.
func (g *generator) next(step int, occupancy map[string]string) Event {
	if step >= g.cfg.Horizon {
		return Event{Step: step, Kind: EventNone}
	}
	occupied := occupiedShelves(occupancy)
	hasEmpty := len(occupancy) < g.cfg.Shelves

	kinds := make([]EventKind, 0, 3)
	if hasEmpty {
		kinds = append(kinds, EventReceive)
	}
	if len(occupied) > 0 {
		kinds = append(kinds, EventOrder)
		// A move needs somewhere to move to.
		if hasEmpty {
			kinds = append(kinds, EventMaintenance)
		}
	}
	if len(kinds) == 0 {
		return Event{Step: step, Kind: EventNone}
	}

	switch kinds[g.rng.IntN(len(kinds))] {
	case EventReceive:
		g.itemSeq++
		return Event{Step: step, Kind: EventReceive, Item: fmt.Sprintf("item_%d", g.itemSeq)}
	case EventOrder:
		shelf := occupied[g.rng.IntN(len(occupied))]
		return Event{Step: step, Kind: EventOrder, Item: occupancy[shelf], Shelf: shelf}
	default:
		shelf := occupied[g.rng.IntN(len(occupied))]
		return Event{Step: step, Kind: EventMaintenance, Shelf: shelf}
	}
}

func occupiedShelves(occupancy map[string]string) []string {
	out := make([]string, 0, len(occupancy))
	for shelf := range occupancy {
		out = append(out, shelf)
	}
	// Sorted so a seeded run reproduces regardless of map iteration order.
	sort.Strings(out)
	return out
}
