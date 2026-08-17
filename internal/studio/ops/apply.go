package ops

import (
	"fmt"
	"sort"

	"manifold/internal/studio/model"
)

// Apply runs a sequence of operations atomically and returns the new document
// plus the inverse sequence that undoes it.
//
// Three properties callers depend on:
//
//   - Atomic. If any operation fails, the input document is returned unchanged
//     and no partial edit is visible. A half-applied batch would corrupt a song
//     in a way undo could not repair.
//   - Pure. The input is deep-copied first, so a caller's document is never
//     mutated — including the slices and maps inside it. Undo history holds
//     references to previous documents, and aliasing would silently rewrite the
//     past.
//   - Validated. The result must satisfy model.Validate, so no operation can
//     produce a document that later code has to defend against.
//
// The returned inverse is ordered for replay: applying it undoes this call.
func Apply(doc model.Project, operations ...Op) (model.Project, []Op, error) {
	next := clone(doc)
	inverses := make([]Op, 0, len(operations))

	for i, op := range operations {
		inverse, err := applyOne(&next, op)
		if err != nil {
			return doc, nil, fmt.Errorf("op %d (%s): %w", i, op.Type, err)
		}
		inverses = append(inverses, inverse)
	}

	if err := next.Validate(); err != nil {
		return doc, nil, fmt.Errorf("result is invalid: %w", err)
	}

	// Undo replays in reverse: the last edit must be undone first.
	reverse(inverses)
	return next, inverses, nil
}

func reverse(ops []Op) {
	for i, j := 0, len(ops)-1; i < j; i, j = i+1, j-1 {
		ops[i], ops[j] = ops[j], ops[i]
	}
}

// would hide the one-to-one mapping between operation and handler that makes it
// reviewable against the vocabulary.
//
//nolint:gocyclo // A reducer is a dispatch table; splitting it by category
func applyOne(doc *model.Project, op Op) (Op, error) {
	switch op.Type {
	case ProjectRename:
		var args RenameArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		if args.Name == "" {
			return Op{}, fmt.Errorf("name must not be empty")
		}
		prev := doc.Name
		doc.Name = args.Name
		return mustOp(ProjectRename, RenameArgs{Name: prev}), nil

	case ProjectSetSettings:
		var args SettingsArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		prev := doc.Settings
		doc.Settings = args.Settings
		return mustOp(ProjectSetSettings, SettingsArgs{Settings: prev}), nil

	case TempoSetEvent:
		var args TempoEventArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return setTempoEvent(doc, args.Event)

	case TempoRemoveEvent:
		var args TickArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return removeTempoEvent(doc, args.Tick)

	case TimeSigSetEvent:
		var args TimeSignatureArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return setTimeSignature(doc, args.Signature)

	case TimeSigRemoveEven:
		var args BarArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return removeTimeSignature(doc, args.Bar)

	case LoopSet:
		var args LoopArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		prev := doc.Settings.Loop
		doc.Settings.Loop = args.Loop
		return mustOp(LoopSet, LoopArgs{Loop: prev}), nil

	case TrackAdd:
		var args TrackAddArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return addTrack(doc, args)

	case TrackRemove:
		var args IDArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return removeTrack(doc, args.ID)

	case TrackUpdate:
		var args TrackUpdateArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return updateTrack(doc, args)

	case TrackMove:
		var args MoveArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return moveTrack(doc, args)

	case GraphNodeAdd:
		var args GraphNodeAddArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return addNode(doc, args)

	case GraphNodeRemove:
		var args IDArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return removeNode(doc, args.ID)

	case GraphNodeSetParams:
		var args GraphNodeParamsArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return setNodeParams(doc, args)

	case GraphNodeSetBypass:
		var args GraphNodeBypassArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		node, err := findNode(doc, args.ID)
		if err != nil {
			return Op{}, err
		}
		prev := node.Bypass
		node.Bypass = args.Bypass
		return mustOp(GraphNodeSetBypass, GraphNodeBypassArgs{ID: args.ID, Bypass: prev}), nil

	case GraphNodeRename:
		var args GraphNodeRenameArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		node, err := findNode(doc, args.ID)
		if err != nil {
			return Op{}, err
		}
		prev := node.Title
		node.Title = args.Title
		return mustOp(GraphNodeRename, GraphNodeRenameArgs{ID: args.ID, Title: prev}), nil

	case GraphEdgeAdd:
		var args GraphEdgeAddArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return addEdge(doc, args)

	case GraphEdgeRemove:
		var args IDArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return removeEdge(doc, args.ID)

	case CanvasNodeMove:
		var args CanvasNodeMoveArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return moveCanvasNode(doc, args)

	case CanvasNodeClear:
		var args IDArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return clearCanvasNode(doc, args.ID)

	case ClipAdd:
		var args ClipAddArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return addClip(doc, args)

	case ClipRemove:
		var args IDArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return removeClip(doc, args.ID)

	case ClipMove:
		var args ClipMoveArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return moveClip(doc, args)

	case ClipUpdate:
		var args ClipUpdateArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return updateClip(doc, args)

	case NotesAdd:
		var args NotesAddArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return addNotes(doc, args)

	case NotesRemove:
		var args NotesRemoveArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return removeNotes(doc, args)

	case NotesUpdate:
		var args NotesUpdateArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return updateNotes(doc, args)

	case MarkerAdd:
		var args MarkerAddArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return addMarker(doc, args)

	case MarkerRemove:
		var args IDArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		return removeMarker(doc, args.ID)

	case Batch:
		var args BatchArgs
		if err := decode(op, &args); err != nil {
			return Op{}, err
		}
		inner := make([]Op, 0, len(args.Ops))
		for i, sub := range args.Ops {
			inverse, err := applyOne(doc, sub)
			if err != nil {
				return Op{}, fmt.Errorf("nested op %d (%s): %w", i, sub.Type, err)
			}
			inner = append(inner, inverse)
		}
		reverse(inner)
		return mustOp(Batch, BatchArgs{Label: args.Label, Ops: inner}), nil

	default:
		return Op{}, fmt.Errorf("unknown operation %q", op.Type)
	}
}

// --- tempo & meter -----------------------------------------------------------

func setTempoEvent(doc *model.Project, event model.TempoEvent) (Op, error) {
	if event.BPM <= 0 {
		return Op{}, fmt.Errorf("bpm must be positive (got %v)", event.BPM)
	}
	for i, existing := range doc.TempoMap {
		if existing.Tick == event.Tick {
			doc.TempoMap[i] = event
			return mustOp(TempoSetEvent, TempoEventArgs{Event: existing}), nil
		}
	}
	doc.TempoMap = insertSorted(doc.TempoMap, event, func(e model.TempoEvent) int { return e.Tick })
	return mustOp(TempoRemoveEvent, TickArgs{Tick: event.Tick}), nil
}

func removeTempoEvent(doc *model.Project, tick int) (Op, error) {
	// The tempo at tick 0 defines the whole song's timebase; removing it would
	// leave the transport with no tempo at all.
	if tick == 0 {
		return Op{}, fmt.Errorf("the tempo event at tick 0 cannot be removed")
	}
	for i, existing := range doc.TempoMap {
		if existing.Tick == tick {
			doc.TempoMap = append(doc.TempoMap[:i:i], doc.TempoMap[i+1:]...)
			return mustOp(TempoSetEvent, TempoEventArgs{Event: existing}), nil
		}
	}
	return Op{}, fmt.Errorf("no tempo event at tick %d", tick)
}

func setTimeSignature(doc *model.Project, sig model.TimeSignature) (Op, error) {
	if sig.Numerator <= 0 || sig.Denominator <= 0 {
		return Op{}, fmt.Errorf("time signature must be positive (got %d/%d)", sig.Numerator, sig.Denominator)
	}
	if sig.Bar < 1 {
		return Op{}, fmt.Errorf("bar must be >= 1 (got %d)", sig.Bar)
	}
	for i, existing := range doc.TimeSignatures {
		if existing.Bar == sig.Bar {
			doc.TimeSignatures[i] = sig
			return mustOp(TimeSigSetEvent, TimeSignatureArgs{Signature: existing}), nil
		}
	}
	doc.TimeSignatures = insertSorted(doc.TimeSignatures, sig, func(s model.TimeSignature) int { return s.Bar })
	return mustOp(TimeSigRemoveEven, BarArgs{Bar: sig.Bar}), nil
}

func removeTimeSignature(doc *model.Project, bar int) (Op, error) {
	if bar == 1 {
		return Op{}, fmt.Errorf("the time signature at bar 1 cannot be removed")
	}
	for i, existing := range doc.TimeSignatures {
		if existing.Bar == bar {
			doc.TimeSignatures = append(doc.TimeSignatures[:i:i], doc.TimeSignatures[i+1:]...)
			return mustOp(TimeSigSetEvent, TimeSignatureArgs{Signature: existing}), nil
		}
	}
	return Op{}, fmt.Errorf("no time signature at bar %d", bar)
}

// --- tracks ------------------------------------------------------------------

func addTrack(doc *model.Project, args TrackAddArgs) (Op, error) {
	if indexOfTrack(doc, args.Track.ID) >= 0 {
		return Op{}, fmt.Errorf("track %q already exists", args.Track.ID)
	}
	at := len(doc.Tracks)
	if args.Index != nil {
		at = *args.Index
		if at < 0 || at > len(doc.Tracks) {
			return Op{}, fmt.Errorf("index %d out of range", at)
		}
	}
	doc.Tracks = insertAt(doc.Tracks, at, args.Track)
	return mustOp(TrackRemove, IDArgs{ID: args.Track.ID}), nil
}

func removeTrack(doc *model.Project, id string) (Op, error) {
	i := indexOfTrack(doc, id)
	if i < 0 {
		return Op{}, fmt.Errorf("no track %q", id)
	}
	// Clips reference tracks, so removing a track that still owns clips would
	// leave them dangling. The caller removes the clips first, in the same
	// batch, which keeps the inverse able to restore both.
	for _, clip := range doc.Arrangement.Clips {
		if clip.TrackID == id {
			return Op{}, fmt.Errorf("track %q still has clips; remove them first", id)
		}
	}
	for _, track := range doc.Tracks {
		if track.ParentID == id {
			return Op{}, fmt.Errorf("track %q still has children; reparent them first", id)
		}
	}
	removed := doc.Tracks[i]
	doc.Tracks = append(doc.Tracks[:i:i], doc.Tracks[i+1:]...)
	return mustOp(TrackAdd, TrackAddArgs{Track: removed, Index: &i}), nil
}

func updateTrack(doc *model.Project, args TrackUpdateArgs) (Op, error) {
	i := indexOfTrack(doc, args.ID)
	if i < 0 {
		return Op{}, fmt.Errorf("no track %q", args.ID)
	}
	track := &doc.Tracks[i]
	// The inverse carries the previous value of exactly the fields this
	// operation touched, so undo restores the edit rather than the whole track.
	inverse := TrackUpdateArgs{ID: args.ID}

	if args.Name != nil {
		prev := track.Name
		inverse.Name = &prev
		track.Name = *args.Name
	}
	if args.Color != nil {
		prev := track.Color
		inverse.Color = &prev
		track.Color = *args.Color
	}
	if args.Height != nil {
		prev := track.Height
		inverse.Height = &prev
		track.Height = *args.Height
	}
	if args.Collapsed != nil {
		prev := track.Collapsed
		inverse.Collapsed = &prev
		track.Collapsed = *args.Collapsed
	}
	if args.Armed != nil {
		prev := track.Armed
		inverse.Armed = &prev
		track.Armed = *args.Armed
	}
	if args.Monitor != nil {
		prev := track.Monitor
		inverse.Monitor = &prev
		track.Monitor = *args.Monitor
	}
	if args.ParentID != nil {
		prev := track.ParentID
		inverse.ParentID = &prev
		track.ParentID = *args.ParentID
	}
	return mustOp(TrackUpdate, inverse), nil
}

func moveTrack(doc *model.Project, args MoveArgs) (Op, error) {
	from := indexOfTrack(doc, args.ID)
	if from < 0 {
		return Op{}, fmt.Errorf("no track %q", args.ID)
	}
	if args.Index < 0 || args.Index >= len(doc.Tracks) {
		return Op{}, fmt.Errorf("index %d out of range", args.Index)
	}
	tracks := append([]model.Track(nil), doc.Tracks...)
	moved := tracks[from]
	tracks = append(tracks[:from], tracks[from+1:]...)
	tracks = insertAt(tracks, args.Index, moved)
	doc.Tracks = tracks
	return mustOp(TrackMove, MoveArgs{ID: args.ID, Index: from}), nil
}

// --- graph -------------------------------------------------------------------

func addNode(doc *model.Project, args GraphNodeAddArgs) (Op, error) {
	if indexOfNode(doc, args.Node.ID) >= 0 {
		return Op{}, fmt.Errorf("node %q already exists", args.Node.ID)
	}
	at := len(doc.Graph.Nodes)
	if args.Index != nil {
		at = *args.Index
		if at < 0 || at > len(doc.Graph.Nodes) {
			return Op{}, fmt.Errorf("index %d out of range", at)
		}
	}
	doc.Graph.Nodes = insertAt(doc.Graph.Nodes, at, args.Node)
	return mustOp(GraphNodeRemove, IDArgs{ID: args.Node.ID}), nil
}

func removeNode(doc *model.Project, id string) (Op, error) {
	i := indexOfNode(doc, id)
	if i < 0 {
		return Op{}, fmt.Errorf("no node %q", id)
	}
	for _, edge := range doc.Graph.Edges {
		if edge.From.Node == id || edge.To.Node == id {
			return Op{}, fmt.Errorf("node %q still has edges; remove them first", id)
		}
	}
	for _, track := range doc.Tracks {
		if track.Nodes.Input == id || track.Nodes.Channel == id || track.Nodes.Instrument == id {
			return Op{}, fmt.Errorf("node %q is part of track %q's spine", id, track.ID)
		}
	}
	removed := doc.Graph.Nodes[i]
	doc.Graph.Nodes = append(doc.Graph.Nodes[:i:i], doc.Graph.Nodes[i+1:]...)
	return mustOp(GraphNodeAdd, GraphNodeAddArgs{Node: removed, Index: &i}), nil
}

func setNodeParams(doc *model.Project, args GraphNodeParamsArgs) (Op, error) {
	node, err := findNode(doc, args.ID)
	if err != nil {
		return Op{}, err
	}
	if node.Params == nil {
		node.Params = map[string]any{}
	}
	// The inverse restores only the touched keys. A key that did not exist is
	// recorded as nil so undo deletes it again rather than leaving it behind.
	prev := make(map[string]any, len(args.Params))
	for key, value := range args.Params {
		if existing, ok := node.Params[key]; ok {
			prev[key] = existing
		} else {
			prev[key] = nil
		}
		if value == nil {
			delete(node.Params, key)
			continue
		}
		node.Params[key] = value
	}
	return mustOp(GraphNodeSetParams, GraphNodeParamsArgs{ID: args.ID, Params: prev}), nil
}

func addEdge(doc *model.Project, args GraphEdgeAddArgs) (Op, error) {
	if indexOfEdge(doc, args.Edge.ID) >= 0 {
		return Op{}, fmt.Errorf("edge %q already exists", args.Edge.ID)
	}
	at := len(doc.Graph.Edges)
	if args.Index != nil {
		at = *args.Index
		if at < 0 || at > len(doc.Graph.Edges) {
			return Op{}, fmt.Errorf("index %d out of range", at)
		}
	}
	doc.Graph.Edges = insertAt(doc.Graph.Edges, at, args.Edge)
	return mustOp(GraphEdgeRemove, IDArgs{ID: args.Edge.ID}), nil
}

func removeEdge(doc *model.Project, id string) (Op, error) {
	i := indexOfEdge(doc, id)
	if i < 0 {
		return Op{}, fmt.Errorf("no edge %q", id)
	}
	removed := doc.Graph.Edges[i]
	doc.Graph.Edges = append(doc.Graph.Edges[:i:i], doc.Graph.Edges[i+1:]...)
	return mustOp(GraphEdgeAdd, GraphEdgeAddArgs{Edge: removed, Index: &i}), nil
}

func moveCanvasNode(doc *model.Project, args CanvasNodeMoveArgs) (Op, error) {
	if indexOfNode(doc, args.ID) < 0 {
		return Op{}, fmt.Errorf("no node %q", args.ID)
	}
	if doc.Canvas.Nodes == nil {
		doc.Canvas.Nodes = map[string]model.CanvasNode{}
	}
	prev, existed := doc.Canvas.Nodes[args.ID]
	entry := prev
	entry.X = args.X
	entry.Y = args.Y
	doc.Canvas.Nodes[args.ID] = entry

	if !existed {
		// Undo must restore "no recorded position". Moving back to the origin
		// would look right on screen but leave an entry behind, and the
		// document would no longer equal the one before the edit.
		return mustOp(CanvasNodeClear, IDArgs{ID: args.ID}), nil
	}
	return mustOp(CanvasNodeMove, CanvasNodeMoveArgs{ID: args.ID, X: prev.X, Y: prev.Y}), nil
}

func clearCanvasNode(doc *model.Project, id string) (Op, error) {
	prev, ok := doc.Canvas.Nodes[id]
	if !ok {
		return Op{}, fmt.Errorf("no canvas entry for node %q", id)
	}
	delete(doc.Canvas.Nodes, id)
	return mustOp(CanvasNodeMove, CanvasNodeMoveArgs{ID: id, X: prev.X, Y: prev.Y}), nil
}

// --- clips -------------------------------------------------------------------

func addClip(doc *model.Project, args ClipAddArgs) (Op, error) {
	if indexOfClip(doc, args.Clip.ID) >= 0 {
		return Op{}, fmt.Errorf("clip %q already exists", args.Clip.ID)
	}
	at := len(doc.Arrangement.Clips)
	if args.Index != nil {
		at = *args.Index
		if at < 0 || at > len(doc.Arrangement.Clips) {
			return Op{}, fmt.Errorf("index %d out of range", at)
		}
	}
	doc.Arrangement.Clips = insertAt(doc.Arrangement.Clips, at, args.Clip)
	return mustOp(ClipRemove, IDArgs{ID: args.Clip.ID}), nil
}

func removeClip(doc *model.Project, id string) (Op, error) {
	i := indexOfClip(doc, id)
	if i < 0 {
		return Op{}, fmt.Errorf("no clip %q", id)
	}
	removed := doc.Arrangement.Clips[i]
	doc.Arrangement.Clips = append(doc.Arrangement.Clips[:i:i], doc.Arrangement.Clips[i+1:]...)
	return mustOp(ClipAdd, ClipAddArgs{Clip: removed, Index: &i}), nil
}

func moveClip(doc *model.Project, args ClipMoveArgs) (Op, error) {
	i := indexOfClip(doc, args.ID)
	if i < 0 {
		return Op{}, fmt.Errorf("no clip %q", args.ID)
	}
	clip := &doc.Arrangement.Clips[i]
	prev := ClipMoveArgs{ID: args.ID, TrackID: clip.TrackID, StartTick: clip.StartTick}

	if args.StartTick < 0 {
		return Op{}, fmt.Errorf("start_tick must not be negative")
	}
	clip.StartTick = args.StartTick
	if args.TrackID != "" {
		clip.TrackID = args.TrackID
	}
	return mustOp(ClipMove, prev), nil
}

func updateClip(doc *model.Project, args ClipUpdateArgs) (Op, error) {
	i := indexOfClip(doc, args.ID)
	if i < 0 {
		return Op{}, fmt.Errorf("no clip %q", args.ID)
	}
	clip := &doc.Arrangement.Clips[i]
	inverse := ClipUpdateArgs{ID: args.ID}

	if args.Name != nil {
		prev := clip.Name
		inverse.Name = &prev
		clip.Name = *args.Name
	}
	if args.Color != nil {
		prev := clip.Color
		inverse.Color = &prev
		clip.Color = *args.Color
	}
	if args.Muted != nil {
		prev := clip.Muted
		inverse.Muted = &prev
		clip.Muted = *args.Muted
	}
	if args.GainDB != nil {
		prev := clip.GainDB
		inverse.GainDB = &prev
		clip.GainDB = *args.GainDB
	}
	if args.LengthTick != nil {
		prev := clip.LengthTick
		inverse.LengthTick = &prev
		clip.LengthTick = *args.LengthTick
	}
	if args.OffsetTick != nil {
		prev := clip.OffsetTick
		inverse.OffsetTick = &prev
		clip.OffsetTick = *args.OffsetTick
	}
	if args.FadeIn != nil {
		prev := clip.FadeIn
		inverse.FadeIn = &prev
		clip.FadeIn = *args.FadeIn
	}
	if args.FadeOut != nil {
		prev := clip.FadeOut
		inverse.FadeOut = &prev
		clip.FadeOut = *args.FadeOut
	}
	return mustOp(ClipUpdate, inverse), nil
}

// --- notes -------------------------------------------------------------------

func midiClip(doc *model.Project, clipID string) (*model.MIDIClip, error) {
	i := indexOfClip(doc, clipID)
	if i < 0 {
		return nil, fmt.Errorf("no clip %q", clipID)
	}
	clip := &doc.Arrangement.Clips[i]
	if clip.Kind != model.ClipMIDI || clip.MIDI == nil {
		return nil, fmt.Errorf("clip %q is not a midi clip", clipID)
	}
	return clip.MIDI, nil
}

func addNotes(doc *model.Project, args NotesAddArgs) (Op, error) {
	midi, err := midiClip(doc, args.ClipID)
	if err != nil {
		return Op{}, err
	}
	existing := make(map[string]struct{}, len(midi.Notes))
	for _, note := range midi.Notes {
		existing[note.ID] = struct{}{}
	}
	ids := make([]string, 0, len(args.Notes))
	for _, note := range args.Notes {
		if _, dup := existing[note.ID]; dup {
			return Op{}, fmt.Errorf("note %q already exists in clip %q", note.ID, args.ClipID)
		}
		existing[note.ID] = struct{}{}
		ids = append(ids, note.ID)
	}
	notes := cloneSlice(midi.Notes)
	if len(args.At) == 0 {
		notes = append(notes, args.Notes...)
	} else {
		if len(args.At) != len(args.Notes) {
			return Op{}, fmt.Errorf("at has %d entries for %d notes", len(args.At), len(args.Notes))
		}
		// Ascending order so each recorded index still refers to the same slot
		// once the earlier notes have been put back.
		order := make([]int, len(args.Notes))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(a, b int) bool { return args.At[order[a]] < args.At[order[b]] })
		for _, idx := range order {
			at := args.At[idx]
			if at < 0 || at > len(notes) {
				return Op{}, fmt.Errorf("note index %d out of range", at)
			}
			notes = insertAt(notes, at, args.Notes[idx])
		}
	}
	midi.Notes = notes
	return mustOp(NotesRemove, NotesRemoveArgs{ClipID: args.ClipID, IDs: ids}), nil
}

func removeNotes(doc *model.Project, args NotesRemoveArgs) (Op, error) {
	midi, err := midiClip(doc, args.ClipID)
	if err != nil {
		return Op{}, err
	}
	doomed := make(map[string]struct{}, len(args.IDs))
	for _, id := range args.IDs {
		doomed[id] = struct{}{}
	}
	kept := make([]model.Note, 0, len(midi.Notes))
	removed := make([]model.Note, 0, len(args.IDs))
	at := make([]int, 0, len(args.IDs))
	for i, note := range midi.Notes {
		if _, drop := doomed[note.ID]; drop {
			removed = append(removed, note)
			at = append(at, i)
			continue
		}
		kept = append(kept, note)
	}
	if len(removed) != len(doomed) {
		return Op{}, fmt.Errorf("clip %q does not contain every note to remove", args.ClipID)
	}
	midi.Notes = kept
	return mustOp(NotesAdd, NotesAddArgs{ClipID: args.ClipID, Notes: removed, At: at}), nil
}

func updateNotes(doc *model.Project, args NotesUpdateArgs) (Op, error) {
	midi, err := midiClip(doc, args.ClipID)
	if err != nil {
		return Op{}, err
	}
	index := make(map[string]int, len(midi.Notes))
	for i, note := range midi.Notes {
		index[note.ID] = i
	}

	inverse := make([]NoteChange, 0, len(args.Notes))
	for _, change := range args.Notes {
		i, ok := index[change.ID]
		if !ok {
			return Op{}, fmt.Errorf("no note %q in clip %q", change.ID, args.ClipID)
		}
		note := &midi.Notes[i]
		undo := NoteChange{ID: change.ID}

		if change.Tick != nil {
			prev := note.Tick
			undo.Tick = &prev
			note.Tick = *change.Tick
		}
		if change.LengthTick != nil {
			prev := note.LengthTick
			undo.LengthTick = &prev
			note.LengthTick = *change.LengthTick
		}
		if change.Pitch != nil {
			prev := note.Pitch
			undo.Pitch = &prev
			note.Pitch = *change.Pitch
		}
		if change.Velocity != nil {
			prev := note.Velocity
			undo.Velocity = &prev
			note.Velocity = *change.Velocity
		}
		if change.Channel != nil {
			prev := note.Channel
			undo.Channel = &prev
			note.Channel = *change.Channel
		}
		if change.Probability != nil {
			prev := note.Probability
			undo.Probability = &prev
			note.Probability = *change.Probability
		}
		inverse = append(inverse, undo)
	}
	return mustOp(NotesUpdate, NotesUpdateArgs{ClipID: args.ClipID, Notes: inverse}), nil
}

// --- markers -----------------------------------------------------------------

func addMarker(doc *model.Project, args MarkerAddArgs) (Op, error) {
	for _, marker := range doc.Arrangement.Markers {
		if marker.ID == args.Marker.ID {
			return Op{}, fmt.Errorf("marker %q already exists", args.Marker.ID)
		}
	}
	at := len(doc.Arrangement.Markers)
	if args.Index != nil {
		at = *args.Index
		if at < 0 || at > len(doc.Arrangement.Markers) {
			return Op{}, fmt.Errorf("index %d out of range", at)
		}
	}
	doc.Arrangement.Markers = insertAt(doc.Arrangement.Markers, at, args.Marker)
	return mustOp(MarkerRemove, IDArgs{ID: args.Marker.ID}), nil
}

func removeMarker(doc *model.Project, id string) (Op, error) {
	for i, marker := range doc.Arrangement.Markers {
		if marker.ID == id {
			doc.Arrangement.Markers = append(doc.Arrangement.Markers[:i:i], doc.Arrangement.Markers[i+1:]...)
			return mustOp(MarkerAdd, MarkerAddArgs{Marker: marker, Index: &i}), nil
		}
	}
	return Op{}, fmt.Errorf("no marker %q", id)
}

// --- lookup helpers ----------------------------------------------------------

func findNode(doc *model.Project, id string) (*model.GraphNode, error) {
	i := indexOfNode(doc, id)
	if i < 0 {
		return nil, fmt.Errorf("no node %q", id)
	}
	return &doc.Graph.Nodes[i], nil
}

func indexOfTrack(doc *model.Project, id string) int {
	for i, track := range doc.Tracks {
		if track.ID == id {
			return i
		}
	}
	return -1
}

func indexOfNode(doc *model.Project, id string) int {
	for i, node := range doc.Graph.Nodes {
		if node.ID == id {
			return i
		}
	}
	return -1
}

func indexOfEdge(doc *model.Project, id string) int {
	for i, edge := range doc.Graph.Edges {
		if edge.ID == id {
			return i
		}
	}
	return -1
}

func indexOfClip(doc *model.Project, id string) int {
	for i, clip := range doc.Arrangement.Clips {
		if clip.ID == id {
			return i
		}
	}
	return -1
}

func insertAt[T any](items []T, index int, value T) []T {
	out := make([]T, 0, len(items)+1)
	out = append(out, items[:index]...)
	out = append(out, value)
	return append(out, items[index:]...)
}

// insertSorted keeps tempo and time-signature maps ordered by their key, which
// both the engine and the validator rely on.
func insertSorted[T any](items []T, value T, key func(T) int) []T {
	at := len(items)
	for i, item := range items {
		if key(item) > key(value) {
			at = i
			break
		}
	}
	return insertAt(items, at, value)
}
