package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// songFixture builds a small but structurally complete project: one instrument
// track whose spine exists in the graph, one MIDI clip on it, one automation
// lane, an asset and a marker. Cross-reference validation needs a document where
// the references actually resolve, so this is the base every case mutates.
func songFixture() Project {
	p := NewProject("song-1", "Fixture")

	p.Graph.Nodes = []GraphNode{
		{ID: "in-1", Type: "io.track_in", Realm: RealmRT, TrackID: "track-1"},
		{ID: "syn-1", Type: "inst.polysynth", Realm: RealmRT, TrackID: "track-1",
			Params: map[string]any{"cutoff": 1200.0}},
		{ID: "ch-1", Type: "mix.channel", Realm: RealmRT, TrackID: "track-1"},
		{ID: "master", Type: "mix.master", Realm: RealmRT},
	}
	p.Graph.Edges = []GraphEdge{
		{ID: "e1", From: Port{Node: "in-1", Port: "midi"}, To: Port{Node: "syn-1", Port: "midi"}},
		{ID: "e2", From: Port{Node: "syn-1", Port: "out"}, To: Port{Node: "ch-1", Port: "in"}},
		{ID: "e3", From: Port{Node: "ch-1", Port: "out"}, To: Port{Node: "master", Port: "in"}},
	}
	p.Tracks = []Track{{
		ID: "track-1", Name: "Lead", Color: "#88aaff", Kind: TrackInstrument,
		Nodes:   TrackNodes{Input: "in-1", Instrument: "syn-1", Channel: "ch-1"},
		Height:  96,
		Monitor: MonitorAuto,
	}}
	p.Arrangement.Clips = []Clip{{
		ID: "clip-1", TrackID: "track-1", Kind: ClipMIDI,
		StartTick: 0, LengthTick: 3840,
		MIDI: &MIDIClip{Notes: []Note{
			{ID: "n1", Tick: 0, LengthTick: 480, Pitch: 60, Velocity: 100},
			{ID: "n2", Tick: 480, LengthTick: 480, Pitch: 64, Velocity: 90},
		}},
	}}
	p.Arrangement.Automation = []AutomationLane{{
		ID: "auto-1", TrackID: "track-1", NodeID: "syn-1", Param: "cutoff",
		Points: []AutomationPoint{
			{Tick: 0, Value: 0.2, Curve: CurveLinear},
			{Tick: 1920, Value: 0.8, Curve: CurveLinear},
		},
	}}
	p.Arrangement.Markers = []Marker{{ID: "m1", Tick: 0, Name: "Intro"}}
	p.Arrangement.Sections = []Section{{ID: "s1", StartTick: 0, LengthTick: 7680, Name: "A"}}
	p.Assets = []AssetRef{{
		ID: "asset-1", SHA256: "abc123", Kind: AssetAudio, MIME: "audio/wav",
		Name: "kick.wav", Bytes: 1024,
	}}
	p.Canvas.Nodes = map[string]CanvasNode{"syn-1": {X: 10, Y: 20}}
	return p
}

func TestSongFixtureIsValid(t *testing.T) {
	t.Parallel()
	require.NoError(t, songFixture().Validate())
}

func TestValidateCrossReferences(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*Project)
		wantErr string
	}{
		{
			name:    "clip on unknown track",
			mutate:  func(p *Project) { p.Arrangement.Clips[0].TrackID = "ghost" },
			wantErr: "track",
		},
		{
			name:    "edge from unknown node",
			mutate:  func(p *Project) { p.Graph.Edges[0].From.Node = "ghost" },
			wantErr: "node",
		},
		{
			name:    "edge to unknown node",
			mutate:  func(p *Project) { p.Graph.Edges[0].To.Node = "ghost" },
			wantErr: "node",
		},
		{
			// The track spine is what makes the mixer and arrangement
			// projections work; a dangling spine would render an empty strip.
			name:    "track spine referencing a missing node",
			mutate:  func(p *Project) { p.Tracks[0].Nodes.Channel = "ghost" },
			wantErr: "channel",
		},
		{
			name:    "automation lane on unknown node",
			mutate:  func(p *Project) { p.Arrangement.Automation[0].NodeID = "ghost" },
			wantErr: "node",
		},
		{
			name:    "canvas entry for unknown node",
			mutate:  func(p *Project) { p.Canvas.Nodes["ghost"] = CanvasNode{} },
			wantErr: "canvas",
		},
		{
			name:    "duplicate node id",
			mutate:  func(p *Project) { p.Graph.Nodes[1].ID = "in-1" },
			wantErr: "duplicate",
		},
		{
			name:    "duplicate track id",
			mutate:  func(p *Project) { p.Tracks = append(p.Tracks, p.Tracks[0]) },
			wantErr: "duplicate",
		},
		{
			name:    "duplicate clip id",
			mutate:  func(p *Project) { p.Arrangement.Clips = append(p.Arrangement.Clips, p.Arrangement.Clips[0]) },
			wantErr: "duplicate",
		},
		{
			name: "folder parent that is not a folder",
			mutate: func(p *Project) {
				p.Tracks = append(p.Tracks, Track{
					ID: "track-2", Name: "Child", Kind: TrackAudio, ParentID: "track-1",
					Nodes: TrackNodes{Input: "in-1", Channel: "ch-1"},
				})
			},
			wantErr: "folder",
		},
		{
			name: "track parented to itself",
			mutate: func(p *Project) {
				p.Tracks[0].Kind = TrackFolder
				p.Tracks[0].ParentID = "track-1"
			},
			wantErr: "parent",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := songFixture()
			tt.mutate(&p)
			err := p.Validate()
			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestValidateRanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*Project)
		wantErr string
	}{
		{name: "pitch too high", mutate: func(p *Project) { p.Arrangement.Clips[0].MIDI.Notes[0].Pitch = 128 }, wantErr: "pitch"},
		{name: "pitch negative", mutate: func(p *Project) { p.Arrangement.Clips[0].MIDI.Notes[0].Pitch = -1 }, wantErr: "pitch"},
		// Velocity 0 is note-off in MIDI, so a note carrying it would be
		// silently inaudible rather than quiet.
		{name: "velocity zero", mutate: func(p *Project) { p.Arrangement.Clips[0].MIDI.Notes[0].Velocity = 0 }, wantErr: "velocity"},
		{name: "velocity too high", mutate: func(p *Project) { p.Arrangement.Clips[0].MIDI.Notes[0].Velocity = 128 }, wantErr: "velocity"},
		{name: "negative note tick", mutate: func(p *Project) { p.Arrangement.Clips[0].MIDI.Notes[0].Tick = -1 }, wantErr: "tick"},
		{name: "zero note length", mutate: func(p *Project) { p.Arrangement.Clips[0].MIDI.Notes[0].LengthTick = 0 }, wantErr: "length"},
		{name: "negative clip start", mutate: func(p *Project) { p.Arrangement.Clips[0].StartTick = -1 }, wantErr: "start"},
		{name: "zero clip length", mutate: func(p *Project) { p.Arrangement.Clips[0].LengthTick = 0 }, wantErr: "length"},
		{name: "unknown clip kind", mutate: func(p *Project) { p.Arrangement.Clips[0].Kind = "video" }, wantErr: "kind"},
		{name: "unknown track kind", mutate: func(p *Project) { p.Tracks[0].Kind = "banana" }, wantErr: "kind"},
		{name: "unknown monitor mode", mutate: func(p *Project) { p.Tracks[0].Monitor = "sometimes" }, wantErr: "monitor"},
		{name: "unknown realm", mutate: func(p *Project) { p.Graph.Nodes[0].Realm = "quantum" }, wantErr: "realm"},
		{name: "bad node id", mutate: func(p *Project) { p.Graph.Nodes[0].ID = "has space" }, wantErr: "id"},
		{name: "empty node type", mutate: func(p *Project) { p.Graph.Nodes[0].Type = "" }, wantErr: "type"},
		{
			name:    "automation points out of order",
			mutate:  func(p *Project) { p.Arrangement.Automation[0].Points[1].Tick = 0 },
			wantErr: "ascending",
		},
		{
			name:    "automation value out of range",
			mutate:  func(p *Project) { p.Arrangement.Automation[0].Points[0].Value = 1.5 },
			wantErr: "value",
		},
		{
			// An audio clip must name its asset or there is nothing to play.
			name: "audio clip without asset",
			mutate: func(p *Project) {
				p.Arrangement.Clips[0].Kind = ClipAudio
				p.Arrangement.Clips[0].MIDI = nil
			},
			wantErr: "audio",
		},
		{
			name: "midi clip without midi payload",
			mutate: func(p *Project) {
				p.Arrangement.Clips[0].MIDI = nil
			},
			wantErr: "midi",
		},
		{
			name: "audio clip referencing unknown asset",
			mutate: func(p *Project) {
				p.Arrangement.Clips[0].Kind = ClipAudio
				p.Arrangement.Clips[0].MIDI = nil
				p.Arrangement.Clips[0].Audio = &AudioClip{AssetID: "ghost", Stretch: StretchOff}
			},
			wantErr: "asset",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := songFixture()
			tt.mutate(&p)
			err := p.Validate()
			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// TestValidateAcceptsValidAudioClip is the positive counterpart: the audio path
// must be reachable, not merely rejected in its broken forms.
func TestValidateAcceptsValidAudioClip(t *testing.T) {
	t.Parallel()

	p := songFixture()
	p.Arrangement.Clips[0].Kind = ClipAudio
	p.Arrangement.Clips[0].MIDI = nil
	p.Arrangement.Clips[0].Audio = &AudioClip{AssetID: "asset-1", Stretch: StretchOff}

	require.NoError(t, p.Validate())
}

func TestValidateAcceptsFolderHierarchy(t *testing.T) {
	t.Parallel()

	p := songFixture()
	p.Tracks = append([]Track{{
		ID: "folder-1", Name: "Group", Kind: TrackFolder,
	}}, p.Tracks...)
	p.Tracks[1].ParentID = "folder-1"

	require.NoError(t, p.Validate())
}

// TestDefaultTemplateIsAudibleAndValid: a new song that produces silence gives
// no signal about whether anything works — the transport moves, the meters sit
// still, and nothing distinguishes an empty project from a broken engine.
func TestDefaultTemplateIsAudibleAndValid(t *testing.T) {
	t.Parallel()

	p := ApplyDefaultTemplate(NewProject("song-1", "New Song"))
	require.NoError(t, p.Validate())

	types := map[string]bool{}
	for _, node := range p.Graph.Nodes {
		types[node.Type] = true
	}
	require.True(t, types["inst.polysynth"], "something must make a sound")
	require.True(t, types["mix.master"], "and it must reach the output")
	require.True(t, types["io.track_in"], "notes must have somewhere to enter")

	// Every node is placed, so the canvas is not a pile at the origin.
	require.Len(t, p.Canvas.Nodes, len(p.Graph.Nodes))

	// The template is a song, not a drone: it has a track, and a clip with
	// notes in it, so pressing play produces music and releasing it produces
	// silence.
	require.Len(t, p.Tracks, 1)
	require.Len(t, p.Arrangement.Clips, 1)
	require.NotNil(t, p.Arrangement.Clips[0].MIDI)
	require.NotEmpty(t, p.Arrangement.Clips[0].MIDI.Notes)

	// The clip's notes reach the instrument through the track's spine.
	track := p.Tracks[0]
	require.Equal(t, track.ID, p.Arrangement.Clips[0].TrackID)
	require.NotEmpty(t, track.Nodes.Instrument)

	var spine bool
	for _, e := range p.Graph.Edges {
		if e.From.Node == track.Nodes.Input && e.To.Node == track.Nodes.Instrument {
			spine = true
		}
	}
	require.True(t, spine, "notes must reach the instrument from the track input")

	// And it loops, so the pattern repeats while the user edits it.
	require.True(t, p.Settings.Loop.Enabled)
	require.Greater(t, p.Settings.Loop.EndTick, 0)
}

func TestDefaultTemplateLeavesAnExistingGraphAlone(t *testing.T) {
	t.Parallel()

	existing := songFixture()
	before := len(existing.Graph.Nodes)
	// Re-applying on open must not duplicate a user's graph.
	require.Equal(t, before, len(ApplyDefaultTemplate(existing).Graph.Nodes))
}
