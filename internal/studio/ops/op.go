// Package ops defines the only vocabulary by which a Studio project document
// may be mutated.
//
// Every edit — a fader drag, a note drawn in the piano roll, an agent tool call,
// an autosave, an undo — is one or more operations applied through Apply. That
// single path is what makes undo/redo, live multi-client sync and headless agent
// editing the same code rather than three implementations that must agree.
//
// The vocabulary is implemented twice, here and in
// web/agentd-ui/src/lib/studio/model/ops.ts, and both are executed against the
// shared fixtures in testdata/. A divergence between them would let an agent and
// a user produce different songs from the same edit, so the fixtures — not
// either reducer — are the real contract.
package ops

import (
	"encoding/json"
	"fmt"

	"manifold/internal/studio/model"
)

// Type names an operation. The values are dotted entity.verb strings and are
// part of the wire format; renaming one is a breaking change.
type Type string

const (
	// Project-level.
	ProjectRename      Type = "project.rename"
	ProjectSetSettings Type = "project.set_settings"

	// Tempo and meter.
	TempoSetEvent     Type = "tempo.set_event"
	TempoRemoveEvent  Type = "tempo.remove_event"
	TimeSigSetEvent   Type = "timesig.set_event"
	TimeSigRemoveEven Type = "timesig.remove_event"
	LoopSet           Type = "loop.set"

	// Tracks.
	TrackAdd    Type = "track.add"
	TrackRemove Type = "track.remove"
	TrackUpdate Type = "track.update"
	TrackMove   Type = "track.move"

	// Graph.
	GraphNodeAdd       Type = "graph.node.add"
	GraphNodeRemove    Type = "graph.node.remove"
	GraphNodeSetParams Type = "graph.node.set_params"
	GraphNodeSetBypass Type = "graph.node.set_bypass"
	GraphNodeRename    Type = "graph.node.rename"
	GraphEdgeAdd       Type = "graph.edge.add"
	GraphEdgeRemove    Type = "graph.edge.remove"

	// Canvas (layout only; never affects sound).
	CanvasNodeMove Type = "canvas.node.move"
	// CanvasNodeClear removes a node's recorded position. It exists so undoing
	// the first move of a node restores "no recorded position" exactly, rather
	// than leaving an entry at the origin behind.
	CanvasNodeClear Type = "canvas.node.clear"

	// Clips.
	ClipAdd    Type = "clip.add"
	ClipRemove Type = "clip.remove"
	ClipMove   Type = "clip.move"
	ClipUpdate Type = "clip.update"

	// Notes.
	NotesAdd    Type = "notes.add"
	NotesRemove Type = "notes.remove"
	NotesUpdate Type = "notes.update"

	// Markers.
	MarkerAdd    Type = "marker.add"
	MarkerRemove Type = "marker.remove"

	// Composite.
	Batch Type = "ops.batch"
)

// Op is one operation: a type plus its arguments. Arguments stay as raw JSON so
// the envelope can be decoded, logged and replayed without every consumer
// needing to know every operation's shape.
type Op struct {
	Type Type            `json:"op"`
	Args json.RawMessage `json:"args,omitempty"`
}

// NewOp builds an operation, marshalling its arguments.
func NewOp(t Type, args any) (Op, error) {
	if args == nil {
		return Op{Type: t}, nil
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return Op{}, fmt.Errorf("marshal %s args: %w", t, err)
	}
	return Op{Type: t, Args: raw}, nil
}

// mustOp is for building inverses, where the arguments are values this package
// just produced and marshalling cannot fail for any reason a caller could cause.
func mustOp(t Type, args any) Op {
	op, err := NewOp(t, args)
	if err != nil {
		panic(fmt.Sprintf("studio/ops: building inverse for %s: %v", t, err))
	}
	return op
}

func decode(op Op, target any) error {
	if len(op.Args) == 0 {
		return fmt.Errorf("%s requires args", op.Type)
	}
	if err := json.Unmarshal(op.Args, target); err != nil {
		return fmt.Errorf("decode %s args: %w", op.Type, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Argument shapes.
//
// Pointer fields on the *Update shapes are deliberate: they distinguish "leave
// this field alone" from "set it to the zero value". A plain bool could not
// express muting a clip versus not mentioning mute at all, and undo depends on
// that distinction.
// ---------------------------------------------------------------------------

type RenameArgs struct {
	Name string `json:"name"`
}

type SettingsArgs struct {
	Settings model.Settings `json:"settings"`
}

type TempoEventArgs struct {
	Event model.TempoEvent `json:"event"`
}

type TickArgs struct {
	Tick int `json:"tick"`
}

type TimeSignatureArgs struct {
	Signature model.TimeSignature `json:"signature"`
}

type BarArgs struct {
	Bar int `json:"bar"`
}

type LoopArgs struct {
	Loop model.Loop `json:"loop"`
}

type TrackAddArgs struct {
	Track model.Track `json:"track"`
	// Index is where to insert. A nil index appends, which is what "add a
	// track" means; an explicit index is what undoing a removal needs.
	Index *int `json:"index,omitempty"`
}

type IDArgs struct {
	ID string `json:"id"`
}

type TrackUpdateArgs struct {
	ID        string             `json:"id"`
	Name      *string            `json:"name,omitempty"`
	Color     *string            `json:"color,omitempty"`
	Height    *int               `json:"height,omitempty"`
	Collapsed *bool              `json:"collapsed,omitempty"`
	Armed     *bool              `json:"armed,omitempty"`
	Solo      *bool              `json:"solo,omitempty"`
	Monitor   *model.MonitorMode `json:"monitor,omitempty"`
	ParentID  *string            `json:"parent_id,omitempty"`
}

type MoveArgs struct {
	ID    string `json:"id"`
	Index int    `json:"index"`
}

type GraphNodeAddArgs struct {
	Node  model.GraphNode `json:"node"`
	Index *int            `json:"index,omitempty"`
}

type GraphNodeParamsArgs struct {
	ID string `json:"id"`
	// Params is a partial patch: only the named parameters change. A full
	// replacement would make a single knob turn carry the whole parameter set
	// into the undo history.
	Params map[string]any `json:"params"`
}

type GraphNodeBypassArgs struct {
	ID     string `json:"id"`
	Bypass bool   `json:"bypass"`
}

type GraphNodeRenameArgs struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type GraphEdgeAddArgs struct {
	Edge  model.GraphEdge `json:"edge"`
	Index *int            `json:"index,omitempty"`
}

type CanvasNodeMoveArgs struct {
	ID string  `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
}

type ClipAddArgs struct {
	Clip  model.Clip `json:"clip"`
	Index *int       `json:"index,omitempty"`
}

type ClipMoveArgs struct {
	ID string `json:"id"`
	// TrackID moves the clip between tracks. Empty leaves it where it is.
	TrackID   string `json:"track_id,omitempty"`
	StartTick int    `json:"start_tick"`
}

type ClipUpdateArgs struct {
	ID         string   `json:"id"`
	Name       *string  `json:"name,omitempty"`
	Color      *string  `json:"color,omitempty"`
	Muted      *bool    `json:"muted,omitempty"`
	GainDB     *float64 `json:"gain_db,omitempty"`
	LengthTick *int     `json:"length_tick,omitempty"`
	OffsetTick *int     `json:"offset_tick,omitempty"`
	FadeIn     *int     `json:"fade_in,omitempty"`
	FadeOut    *int     `json:"fade_out,omitempty"`
}

type NotesAddArgs struct {
	ClipID string       `json:"clip_id"`
	Notes  []model.Note `json:"notes"`
	// At gives the insertion index of each note in Notes, and is how undoing a
	// removal puts notes back where they were instead of appending them.
	// Removed notes are often non-contiguous, so this is per-note rather than a
	// single block index. Empty means append, which is what drawing a note does.
	At []int `json:"at,omitempty"`
}

type NotesRemoveArgs struct {
	ClipID string   `json:"clip_id"`
	IDs    []string `json:"ids"`
}

type NotesUpdateArgs struct {
	ClipID string       `json:"clip_id"`
	Notes  []NoteChange `json:"notes"`
}

// NoteChange patches one note. Every field is optional so dragging a selection
// of notes vertically records only the pitch change.
type NoteChange struct {
	ID          string   `json:"id"`
	Tick        *int     `json:"tick,omitempty"`
	LengthTick  *int     `json:"length_tick,omitempty"`
	Pitch       *int     `json:"pitch,omitempty"`
	Velocity    *int     `json:"velocity,omitempty"`
	Channel     *int     `json:"channel,omitempty"`
	Probability *float64 `json:"probability,omitempty"`
}

type MarkerAddArgs struct {
	Marker model.Marker `json:"marker"`
	Index  *int         `json:"index,omitempty"`
}

type BatchArgs struct {
	// Label names the batch in the undo history ("Move 12 notes").
	Label string `json:"label,omitempty"`
	Ops   []Op   `json:"ops"`
}
