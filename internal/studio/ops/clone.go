package ops

import "manifold/internal/studio/model"

// clone deep-copies a project.
//
// Apply must not mutate its input: undo history holds earlier documents, and
// Go's value semantics stop at the first slice or map, so a shallow copy would
// let a later edit silently rewrite the past.
//
// This is written out rather than done by JSON round-trip. A round-trip would be
// shorter but would also mangle the two deliberately-opaque `any` fields
// (GraphNode.State and AssetRef.Provenance): numbers would come back as float64
// and struct-shaped values as map[string]any, so a save-load cycle would not be
// idempotent. Copying explicitly keeps those values untouched — they are shared
// by reference, which is safe because no operation edits inside them; the
// operations that change node state replace the whole value.
// cloneSlice copies a slice while preserving the distinction between nil and
// empty.
//
// `append([]T(nil), empty...)` returns nil, so the obvious one-liner silently
// turns an empty slice into a nil one. That difference is invisible in JSON but
// not to reflect.DeepEqual, which is what undo round-trip tests compare — so it
// would show up as "the inverse did not restore the document" with no visible
// difference in the data.
func cloneSlice[T any](in []T) []T {
	if in == nil {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}

func clone(p model.Project) model.Project {
	out := p

	// Settings is a value struct, so `out := p` copied it — but it now carries a
	// slice, and Go's value semantics stop at the first one. Without this, an
	// edit to the MIDI map would reach back into every earlier document undo
	// history holds.
	out.Settings.MidiMap = cloneSlice(p.Settings.MidiMap)

	out.TempoMap = cloneSlice(p.TempoMap)
	out.TimeSignatures = cloneSlice(p.TimeSignatures)
	out.Assets = cloneSlice(p.Assets)

	out.Tracks = cloneSlice(p.Tracks)
	for i, track := range p.Tracks {
		copied := track
		if track.Input != nil {
			input := *track.Input
			input.Channels = cloneSlice(track.Input.Channels)
			copied.Input = &input
		}
		out.Tracks[i] = copied
	}

	out.Graph.Nodes = cloneSlice(p.Graph.Nodes)
	for i, node := range p.Graph.Nodes {
		copied := node
		if node.Params != nil {
			params := make(map[string]any, len(node.Params))
			for k, v := range node.Params {
				params[k] = v
			}
			copied.Params = params
		}
		out.Graph.Nodes[i] = copied
	}

	out.Graph.Edges = cloneSlice(p.Graph.Edges)
	for i, edge := range p.Graph.Edges {
		copied := edge
		if edge.Amount != nil {
			amount := *edge.Amount
			copied.Amount = &amount
		}
		out.Graph.Edges[i] = copied
	}

	out.Arrangement.Clips = cloneSlice(p.Arrangement.Clips)
	for i, clip := range p.Arrangement.Clips {
		copied := clip
		if clip.Loop != nil {
			loop := *clip.Loop
			copied.Loop = &loop
		}
		if clip.Audio != nil {
			audio := *clip.Audio
			copied.Audio = &audio
		}
		if clip.MIDI != nil {
			midi := model.MIDIClip{
				Notes: cloneSlice(clip.MIDI.Notes),
			}
			if clip.MIDI.CC != nil {
				midi.CC = make([]model.CCLane, len(clip.MIDI.CC))
				for j, lane := range clip.MIDI.CC {
					copiedLane := lane
					copiedLane.Points = cloneSlice(lane.Points)
					midi.CC[j] = copiedLane
				}
			}
			copied.MIDI = &midi
		}
		out.Arrangement.Clips[i] = copied
	}

	out.Arrangement.Markers = cloneSlice(p.Arrangement.Markers)
	out.Arrangement.Sections = cloneSlice(p.Arrangement.Sections)

	out.Arrangement.Automation = cloneSlice(p.Arrangement.Automation)
	for i, lane := range p.Arrangement.Automation {
		copied := lane
		copied.Points = cloneSlice(lane.Points)
		out.Arrangement.Automation[i] = copied
	}

	if p.Canvas.Nodes != nil {
		nodes := make(map[string]model.CanvasNode, len(p.Canvas.Nodes))
		for k, v := range p.Canvas.Nodes {
			nodes[k] = v
		}
		out.Canvas.Nodes = nodes
	}

	return out
}
