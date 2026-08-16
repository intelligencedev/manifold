package model

import "fmt"

// nodeIDPattern constrains graph, track, clip and note identifiers. They travel
// through JSON, agent tool arguments and (for some) filesystem-adjacent code, so
// they stay conservative rather than accepting arbitrary text.
var nodeIDPattern = projectIDPattern

// validateStructure checks the parts of the document that reference each other.
// It runs after the scalar checks in Validate, so it can assume tempo and time
// signature maps are already sane.
//
// The order matters: identifier sets are built first, then every reference is
// resolved against them. A dangling reference is the failure mode that produces
// the most confusing downstream symptoms — a clip on a missing track simply does
// not render, with nothing to indicate why — so it is rejected at the door.
func (p Project) validateStructure() error {
	nodeIDs, err := collectNodeIDs(p.Graph.Nodes)
	if err != nil {
		return err
	}
	trackIDs, err := collectTrackIDs(p.Tracks)
	if err != nil {
		return err
	}
	assetIDs, err := collectAssetIDs(p.Assets)
	if err != nil {
		return err
	}

	if err := validateTracks(p.Tracks, trackIDs, nodeIDs); err != nil {
		return err
	}
	if err := validateEdges(p.Graph.Edges, nodeIDs); err != nil {
		return err
	}
	if err := validateClips(p.Arrangement.Clips, trackIDs, assetIDs); err != nil {
		return err
	}
	if err := validateAutomation(p.Arrangement.Automation, trackIDs, nodeIDs); err != nil {
		return err
	}
	if err := validateMarkersAndSections(p.Arrangement); err != nil {
		return err
	}
	for nodeID := range p.Canvas.Nodes {
		if _, ok := nodeIDs[nodeID]; !ok {
			return fmt.Errorf("canvas references unknown node %q", nodeID)
		}
	}
	return nil
}

func collectNodeIDs(nodes []GraphNode) (map[string]GraphNode, error) {
	out := make(map[string]GraphNode, len(nodes))
	for i, node := range nodes {
		if !nodeIDPattern.MatchString(node.ID) {
			return nil, fmt.Errorf("graph.nodes[%d].id must match %s (got %q)", i, nodeIDPattern, node.ID)
		}
		if _, dup := out[node.ID]; dup {
			return nil, fmt.Errorf("graph.nodes[%d].id %q is duplicate", i, node.ID)
		}
		if node.Type == "" {
			return nil, fmt.Errorf("graph.nodes[%d].type is required", i)
		}
		if node.Realm != RealmRT && node.Realm != RealmJob {
			return nil, fmt.Errorf("graph.nodes[%d].realm must be rt or job (got %q)", i, node.Realm)
		}
		out[node.ID] = node
	}
	return out, nil
}

func collectTrackIDs(tracks []Track) (map[string]Track, error) {
	out := make(map[string]Track, len(tracks))
	for i, track := range tracks {
		if !nodeIDPattern.MatchString(track.ID) {
			return nil, fmt.Errorf("tracks[%d].id must match %s (got %q)", i, nodeIDPattern, track.ID)
		}
		if _, dup := out[track.ID]; dup {
			return nil, fmt.Errorf("tracks[%d].id %q is duplicate", i, track.ID)
		}
		out[track.ID] = track
	}
	return out, nil
}

func collectAssetIDs(assets []AssetRef) (map[string]struct{}, error) {
	out := make(map[string]struct{}, len(assets))
	for i, asset := range assets {
		if asset.ID == "" {
			return nil, fmt.Errorf("assets[%d].id is required", i)
		}
		if _, dup := out[asset.ID]; dup {
			return nil, fmt.Errorf("assets[%d].id %q is duplicate", i, asset.ID)
		}
		if asset.SHA256 == "" {
			return nil, fmt.Errorf("assets[%d].sha256 is required", i)
		}
		switch asset.Kind {
		case AssetAudio, AssetMIDI, AssetPreset, AssetIR, AssetSoundfont, AssetSFZ:
		default:
			return nil, fmt.Errorf("assets[%d].kind %q is unknown", i, asset.Kind)
		}
		out[asset.ID] = struct{}{}
	}
	return out, nil
}

func validateTracks(tracks []Track, trackIDs map[string]Track, nodeIDs map[string]GraphNode) error {
	for i, track := range tracks {
		if track.Name == "" {
			return fmt.Errorf("tracks[%d].name is required", i)
		}
		switch track.Kind {
		case TrackInstrument, TrackAudio, TrackBus, TrackReturn, TrackMaster, TrackFolder:
		default:
			return fmt.Errorf("tracks[%d].kind %q is unknown", i, track.Kind)
		}
		switch track.Monitor {
		case "", MonitorOff, MonitorIn, MonitorAuto:
		default:
			return fmt.Errorf("tracks[%d].monitor %q is unknown", i, track.Monitor)
		}

		if track.ParentID != "" {
			if track.ParentID == track.ID {
				return fmt.Errorf("tracks[%d] %q is its own parent", i, track.ID)
			}
			parent, ok := trackIDs[track.ParentID]
			if !ok {
				return fmt.Errorf("tracks[%d].parent_id references unknown track %q", i, track.ParentID)
			}
			if parent.Kind != TrackFolder {
				return fmt.Errorf("tracks[%d].parent_id %q is not a folder track", i, track.ParentID)
			}
		}

		// A folder groups other tracks and carries no signal, so it has no spine.
		if track.Kind == TrackFolder {
			continue
		}
		if _, ok := nodeIDs[track.Nodes.Input]; !ok {
			return fmt.Errorf("tracks[%d].nodes.input references unknown node %q", i, track.Nodes.Input)
		}
		if _, ok := nodeIDs[track.Nodes.Channel]; !ok {
			return fmt.Errorf("tracks[%d].nodes.channel references unknown node %q", i, track.Nodes.Channel)
		}
		if track.Nodes.Instrument != "" {
			if _, ok := nodeIDs[track.Nodes.Instrument]; !ok {
				return fmt.Errorf("tracks[%d].nodes.instrument references unknown node %q", i, track.Nodes.Instrument)
			}
		}
	}
	return nil
}

func validateEdges(edges []GraphEdge, nodeIDs map[string]GraphNode) error {
	seen := make(map[string]struct{}, len(edges))
	for i, edge := range edges {
		if edge.ID == "" {
			return fmt.Errorf("graph.edges[%d].id is required", i)
		}
		if _, dup := seen[edge.ID]; dup {
			return fmt.Errorf("graph.edges[%d].id %q is duplicate", i, edge.ID)
		}
		seen[edge.ID] = struct{}{}

		if _, ok := nodeIDs[edge.From.Node]; !ok {
			return fmt.Errorf("graph.edges[%d].from references unknown node %q", i, edge.From.Node)
		}
		if _, ok := nodeIDs[edge.To.Node]; !ok {
			return fmt.Errorf("graph.edges[%d].to references unknown node %q", i, edge.To.Node)
		}
		if edge.From.Port == "" || edge.To.Port == "" {
			return fmt.Errorf("graph.edges[%d] must name both ports", i)
		}
	}
	return nil
}

func validateClips(clips []Clip, trackIDs map[string]Track, assetIDs map[string]struct{}) error {
	seen := make(map[string]struct{}, len(clips))
	for i, clip := range clips {
		if !nodeIDPattern.MatchString(clip.ID) {
			return fmt.Errorf("arrangement.clips[%d].id must match %s (got %q)", i, nodeIDPattern, clip.ID)
		}
		if _, dup := seen[clip.ID]; dup {
			return fmt.Errorf("arrangement.clips[%d].id %q is duplicate", i, clip.ID)
		}
		seen[clip.ID] = struct{}{}

		if _, ok := trackIDs[clip.TrackID]; !ok {
			return fmt.Errorf("arrangement.clips[%d] references unknown track %q", i, clip.TrackID)
		}
		if clip.StartTick < 0 {
			return fmt.Errorf("arrangement.clips[%d].start_tick must not be negative", i)
		}
		if clip.LengthTick <= 0 {
			return fmt.Errorf("arrangement.clips[%d].length_tick must be positive", i)
		}
		if clip.OffsetTick < 0 {
			return fmt.Errorf("arrangement.clips[%d].offset_tick must not be negative", i)
		}
		if clip.FadeIn < 0 || clip.FadeOut < 0 {
			return fmt.Errorf("arrangement.clips[%d] fades must not be negative", i)
		}
		if clip.Loop != nil && clip.Loop.LengthTick <= 0 {
			return fmt.Errorf("arrangement.clips[%d].loop.length_tick must be positive", i)
		}

		switch clip.Kind {
		case ClipAudio:
			if clip.Audio == nil {
				return fmt.Errorf("arrangement.clips[%d] is kind audio but has no audio payload", i)
			}
			if clip.MIDI != nil {
				return fmt.Errorf("arrangement.clips[%d] is kind audio but carries a midi payload", i)
			}
			if _, ok := assetIDs[clip.Audio.AssetID]; !ok {
				return fmt.Errorf("arrangement.clips[%d].audio references unknown asset %q", i, clip.Audio.AssetID)
			}
			switch clip.Audio.Stretch {
			case StretchOff, StretchRepitch, StretchOffline:
			default:
				return fmt.Errorf("arrangement.clips[%d].audio.stretch %q is unknown", i, clip.Audio.Stretch)
			}
		case ClipMIDI:
			if clip.MIDI == nil {
				return fmt.Errorf("arrangement.clips[%d] is kind midi but has no midi payload", i)
			}
			if clip.Audio != nil {
				return fmt.Errorf("arrangement.clips[%d] is kind midi but carries an audio payload", i)
			}
			if err := validateNotes(i, clip.MIDI.Notes); err != nil {
				return err
			}
			if err := validateCC(i, clip.MIDI.CC); err != nil {
				return err
			}
		default:
			return fmt.Errorf("arrangement.clips[%d].kind %q is unknown", i, clip.Kind)
		}
	}
	return nil
}

func validateNotes(clipIndex int, notes []Note) error {
	seen := make(map[string]struct{}, len(notes))
	for j, note := range notes {
		if note.ID == "" {
			return fmt.Errorf("arrangement.clips[%d].midi.notes[%d].id is required", clipIndex, j)
		}
		if _, dup := seen[note.ID]; dup {
			return fmt.Errorf("arrangement.clips[%d].midi.notes[%d].id %q is duplicate", clipIndex, j, note.ID)
		}
		seen[note.ID] = struct{}{}

		if note.Tick < 0 {
			return fmt.Errorf("arrangement.clips[%d].midi.notes[%d].tick must not be negative", clipIndex, j)
		}
		if note.LengthTick <= 0 {
			return fmt.Errorf("arrangement.clips[%d].midi.notes[%d].length_tick must be positive", clipIndex, j)
		}
		if note.Pitch < 0 || note.Pitch > 127 {
			return fmt.Errorf("arrangement.clips[%d].midi.notes[%d].pitch must be 0..127 (got %d)", clipIndex, j, note.Pitch)
		}
		// Velocity 0 is note-off in MIDI, so a stored note carrying it would be
		// silently inaudible rather than merely quiet.
		if note.Velocity < 1 || note.Velocity > 127 {
			return fmt.Errorf("arrangement.clips[%d].midi.notes[%d].velocity must be 1..127 (got %d)", clipIndex, j, note.Velocity)
		}
		if note.Probability < 0 || note.Probability > 1 {
			return fmt.Errorf("arrangement.clips[%d].midi.notes[%d].probability must be 0..1", clipIndex, j)
		}
	}
	return nil
}

func validateCC(clipIndex int, lanes []CCLane) error {
	for j, lane := range lanes {
		if lane.Controller < 0 || lane.Controller > 127 {
			return fmt.Errorf("arrangement.clips[%d].midi.cc[%d].controller must be 0..127", clipIndex, j)
		}
		for k, point := range lane.Points {
			if point.Tick < 0 {
				return fmt.Errorf("arrangement.clips[%d].midi.cc[%d].points[%d].tick must not be negative", clipIndex, j, k)
			}
			if point.Value < 0 || point.Value > 127 {
				return fmt.Errorf("arrangement.clips[%d].midi.cc[%d].points[%d].value must be 0..127", clipIndex, j, k)
			}
			if k > 0 && point.Tick < lane.Points[k-1].Tick {
				return fmt.Errorf("arrangement.clips[%d].midi.cc[%d] points must be in ascending tick order", clipIndex, j)
			}
		}
	}
	return nil
}

func validateAutomation(lanes []AutomationLane, trackIDs map[string]Track, nodeIDs map[string]GraphNode) error {
	seen := make(map[string]struct{}, len(lanes))
	for i, lane := range lanes {
		if lane.ID == "" {
			return fmt.Errorf("arrangement.automation[%d].id is required", i)
		}
		if _, dup := seen[lane.ID]; dup {
			return fmt.Errorf("arrangement.automation[%d].id %q is duplicate", i, lane.ID)
		}
		seen[lane.ID] = struct{}{}

		if _, ok := nodeIDs[lane.NodeID]; !ok {
			return fmt.Errorf("arrangement.automation[%d] references unknown node %q", i, lane.NodeID)
		}
		if lane.Param == "" {
			return fmt.Errorf("arrangement.automation[%d].param is required", i)
		}
		if lane.TrackID != "" {
			if _, ok := trackIDs[lane.TrackID]; !ok {
				return fmt.Errorf("arrangement.automation[%d] references unknown track %q", i, lane.TrackID)
			}
		}
		for j, point := range lane.Points {
			if point.Tick < 0 {
				return fmt.Errorf("arrangement.automation[%d].points[%d].tick must not be negative", i, j)
			}
			// Values are normalized; the node manifest maps them onto the
			// parameter's real range, so a lane survives a range change.
			if point.Value < 0 || point.Value > 1 {
				return fmt.Errorf("arrangement.automation[%d].points[%d].value must be 0..1 (got %v)", i, j, point.Value)
			}
			switch point.Curve {
			case "", CurveStep, CurveLinear:
			default:
				return fmt.Errorf("arrangement.automation[%d].points[%d].curve %q is unknown", i, j, point.Curve)
			}
			if j > 0 && point.Tick <= lane.Points[j-1].Tick {
				return fmt.Errorf("arrangement.automation[%d].points must be in ascending tick order (index %d)", i, j)
			}
		}
	}
	return nil
}

func validateMarkersAndSections(arrangement Arrangement) error {
	seen := make(map[string]struct{}, len(arrangement.Markers))
	for i, marker := range arrangement.Markers {
		if marker.ID == "" {
			return fmt.Errorf("arrangement.markers[%d].id is required", i)
		}
		if _, dup := seen[marker.ID]; dup {
			return fmt.Errorf("arrangement.markers[%d].id %q is duplicate", i, marker.ID)
		}
		seen[marker.ID] = struct{}{}
		if marker.Tick < 0 {
			return fmt.Errorf("arrangement.markers[%d].tick must not be negative", i)
		}
	}

	sectionIDs := make(map[string]struct{}, len(arrangement.Sections))
	for i, section := range arrangement.Sections {
		if section.ID == "" {
			return fmt.Errorf("arrangement.sections[%d].id is required", i)
		}
		if _, dup := sectionIDs[section.ID]; dup {
			return fmt.Errorf("arrangement.sections[%d].id %q is duplicate", i, section.ID)
		}
		sectionIDs[section.ID] = struct{}{}
		if section.StartTick < 0 {
			return fmt.Errorf("arrangement.sections[%d].start_tick must not be negative", i)
		}
		if section.LengthTick <= 0 {
			return fmt.Errorf("arrangement.sections[%d].length_tick must be positive", i)
		}
	}
	return nil
}
