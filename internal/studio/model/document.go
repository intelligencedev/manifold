// Package model defines the Studio project document: the single canonical
// representation of a song.
//
// Every panel in the UI — timeline, piano roll, mixer, graph canvas — is a
// projection of this document, and every user action is an operation applied to
// it. The Go types here and the TypeScript types in
// web/agentd-ui/src/types/studio/ are mirrors of one wire format, so the JSON
// tags are part of the contract rather than an implementation detail.
//
// Phase 0 defines the document envelope: identity, settings, tempo and time
// signature maps, and empty collections. Phase 1 fills in tracks, graph,
// arrangement and assets along with the operation vocabulary that mutates them.
package model

import (
	"fmt"
	"regexp"
)

// SchemaVersion is the document format version. It is bumped only for a
// breaking change, and a document carrying any other value is rejected rather
// than guessed at.
const SchemaVersion = 1

// PPQ is the timing resolution in ticks per quarter note. It is fixed rather
// than configurable so that tick values are comparable across projects and
// between the Go and TypeScript implementations. 960 divides cleanly by 2, 3, 4,
// 5, 6 and 8, which keeps triplets and quintuplets exact.
const PPQ = 960

// projectIDPattern matches the same identifier shape the workflow engine uses.
// IDs reach filesystem paths and URLs, so they stay conservative.
var projectIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// supportedSampleRates are the rates the engine will run at. The realtime host
// uses whatever the audio device provides; this is the rate offline renders and
// exports are produced at.
var supportedSampleRates = map[int]struct{}{
	44100: {}, 48000: {}, 88200: {}, 96000: {},
}

// Curve selects how a tempo value is reached from the previous event.
type Curve string

const (
	// CurveStep jumps to the new tempo at the event tick.
	CurveStep Curve = "step"
	// CurveLinear ramps from the previous tempo to this one.
	CurveLinear Curve = "linear"
)

// Project is the canonical song document.
type Project struct {
	Schema int    `json:"schema"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	// ManifoldProjectID links to the owning Manifold project of kind "studio",
	// which provides the directory that holds assets, renders and exports.
	ManifoldProjectID string `json:"manifold_project_id"`

	Settings Settings `json:"settings"`
	// TempoMap is ordered by tick and always defines a tempo at tick 0.
	TempoMap []TempoEvent `json:"tempo_map"`
	// TimeSignatures is ordered by bar and always defines a signature at bar 1.
	TimeSignatures []TimeSignature `json:"time_signatures"`

	// Tracks, Graph, Arrangement and Assets are populated in Phase 1. They are
	// present now so the wire shape does not change when they fill in.
	Tracks      []Track     `json:"tracks"`
	Graph       Graph       `json:"graph"`
	Arrangement Arrangement `json:"arrangement"`
	Assets      []AssetRef  `json:"assets"`
	// Canvas is a layout sidecar. It never affects what the project sounds like.
	Canvas Canvas `json:"canvas"`
	Meta   Meta   `json:"meta"`
}

// Settings holds project-wide playback and editing settings.
type Settings struct {
	SampleRate int  `json:"sample_rate"`
	PPQ        int  `json:"ppq"`
	Key        Key  `json:"key"`
	Loop       Loop `json:"loop"`
	// MidiMap binds hardware controllers to parameters and transport actions.
	//
	// Song-level rather than a user preference: a mapping names a specific node
	// and parameter in this graph, so it is meaningless in another song. The
	// choice of which physical controller sends CC 74 is the user's and belongs
	// in preferences; what CC 74 does here belongs to the song.
	MidiMap []MidiMapping `json:"midi_map,omitempty"`
}

// MidiMapping binds one controller message to something it changes.
type MidiMapping struct {
	ID string `json:"id"`
	// Controller is the CC number, 0-127.
	Controller int `json:"controller"`
	// Channel restricts the mapping to one MIDI channel; nil accepts any.
	Channel *int `json:"channel,omitempty"`
	// Target is what the controller drives.
	Target MidiTarget `json:"target"`
	// Min and Max scale the controller's 0-127 into the parameter's range.
	// Both zero means the parameter's own declared range is used.
	Min float64 `json:"min,omitempty"`
	Max float64 `json:"max,omitempty"`
}

// MidiTarget names what a mapping drives: either a node parameter or a
// transport action.
type MidiTarget struct {
	// Kind is "param" or "transport".
	Kind string `json:"kind"`
	// Node and Param are set when Kind is "param".
	Node  string `json:"node,omitempty"`
	Param string `json:"param,omitempty"`
	// Action is set when Kind is "transport": "play", "stop" or "record".
	Action string `json:"action,omitempty"`
}

// Key is the project key, used for scale highlighting and to constrain
// generated material.
type Key struct {
	// Root is a pitch class, 0 = C through 11 = B.
	Root int `json:"root"`
	// Scale names the scale, for example "major" or "minor".
	Scale string `json:"scale"`
}

// Loop is the loop region in ticks.
type Loop struct {
	StartTick int  `json:"start_tick"`
	EndTick   int  `json:"end_tick"`
	Enabled   bool `json:"enabled"`
}

// TempoEvent sets the tempo from a tick onward.
type TempoEvent struct {
	Tick  int     `json:"tick"`
	BPM   float64 `json:"bpm"`
	Curve Curve   `json:"curve"`
}

// TimeSignature sets the meter from a bar onward.
type TimeSignature struct {
	Bar         int `json:"bar"`
	Numerator   int `json:"numerator"`
	Denominator int `json:"denominator"`
}

// Realm selects where a node executes.
type Realm string

const (
	// RealmRT runs in the audio engine, every block.
	RealmRT Realm = "rt"
	// RealmJob runs offline on the WARPP engine or in a browser worker.
	RealmJob Realm = "job"
)

// TrackKind classifies a track.
type TrackKind string

const (
	TrackInstrument TrackKind = "instrument"
	TrackAudio      TrackKind = "audio"
	TrackBus        TrackKind = "bus"
	TrackReturn     TrackKind = "return"
	TrackMaster     TrackKind = "master"
	TrackFolder     TrackKind = "folder"
)

// MonitorMode selects input monitoring behavior.
type MonitorMode string

const (
	MonitorOff  MonitorMode = "off"
	MonitorIn   MonitorMode = "in"
	MonitorAuto MonitorMode = "auto"
)

// ClipKind distinguishes audio from MIDI regions.
type ClipKind string

const (
	ClipAudio ClipKind = "audio"
	ClipMIDI  ClipKind = "midi"
)

// StretchMode selects how an audio clip follows the tempo map.
type StretchMode string

const (
	// StretchOff plays at the recorded rate, ignoring tempo.
	StretchOff StretchMode = "off"
	// StretchRepitch varispeeds, changing pitch with tempo.
	StretchRepitch StretchMode = "repitch"
	// StretchOffline renders a derived asset at the target tempo (Phase 11).
	StretchOffline StretchMode = "offline"
)

// AssetKind classifies a referenced asset.
type AssetKind string

const (
	AssetAudio     AssetKind = "audio"
	AssetMIDI      AssetKind = "midi"
	AssetPreset    AssetKind = "preset"
	AssetIR        AssetKind = "ir"
	AssetSoundfont AssetKind = "soundfont"
	AssetSFZ       AssetKind = "sfz"
)

// Track is a projection of a chain of graph nodes: the spine
// io.track_in -> [midi.*] -> inst.* -> [fx.*] -> mix.channel -> bus|master.
// The mixer renders the channel node, the arrangement renders clips whose
// track_id resolves here, and the graph canvas renders the whole chain.
type Track struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Color string    `json:"color,omitempty"`
	Kind  TrackKind `json:"kind"`
	// ParentID names a folder track, or is empty for a top-level track.
	ParentID string     `json:"parent_id,omitempty"`
	Nodes    TrackNodes `json:"nodes"`

	Height    int  `json:"height,omitempty"`
	Collapsed bool `json:"collapsed,omitempty"`
	Armed     bool `json:"armed,omitempty"`
	// Solo silences every track that is not soloed. It lives on the track
	// rather than on the channel node because it is not a property a channel
	// can know about itself: it depends on whether any *other* track is soloed.
	// Mute has no field here — it is the channel node's own `mute` parameter,
	// because a track is a projection of its channel and the engine already
	// reads it.
	Solo    bool        `json:"solo,omitempty"`
	Monitor MonitorMode `json:"monitor,omitempty"`
	Input   *TrackInput `json:"input,omitempty"`
}

// TrackNodes names the graph nodes forming a track's spine.
type TrackNodes struct {
	Input string `json:"input"`
	// Instrument is empty for audio, bus, return and folder tracks.
	Instrument string `json:"instrument,omitempty"`
	Channel    string `json:"channel"`
}

// TrackInput selects a hardware input for recording.
type TrackInput struct {
	DeviceID string `json:"device_id,omitempty"`
	Channels []int  `json:"channels,omitempty"`
}

// Graph is the typed-port node graph: the truth for signal flow and for AI
// pipelines. Every other view is derived from it.
type Graph struct {
	Nodes []GraphNode `json:"nodes"`
	Edges []GraphEdge `json:"edges"`
}

// GraphNode is one node. Params are declared by the node type's manifest;
// State is an opaque per-node blob (sampler zones, sequencer patterns, wavetables)
// that the model deliberately does not interpret.
type GraphNode struct {
	ID      string         `json:"id"`
	Type    string         `json:"type"`
	Title   string         `json:"title,omitempty"`
	TrackID string         `json:"track_id,omitempty"`
	Params  map[string]any `json:"params,omitempty"`
	Bypass  bool           `json:"bypass,omitempty"`
	State   any            `json:"state,omitempty"`
	Realm   Realm          `json:"realm"`
}

// Port addresses one side of an edge.
type Port struct {
	Node string `json:"node"`
	Port string `json:"port"`
}

// GraphEdge connects two ports. Amount applies to control-to-parameter edges,
// where it is the modulation depth.
type GraphEdge struct {
	ID     string   `json:"id"`
	From   Port     `json:"from"`
	To     Port     `json:"to"`
	Amount *float64 `json:"amount,omitempty"`
}

// Arrangement holds everything positioned on the timeline.
type Arrangement struct {
	Clips      []Clip           `json:"clips"`
	Markers    []Marker         `json:"markers"`
	Sections   []Section        `json:"sections"`
	Automation []AutomationLane `json:"automation"`
}

// Clip is an audio or MIDI region on a track. Exactly one of Audio or MIDI is
// set, matching Kind.
type Clip struct {
	ID      string   `json:"id"`
	TrackID string   `json:"track_id"`
	Kind    ClipKind `json:"kind"`

	StartTick  int `json:"start_tick"`
	LengthTick int `json:"length_tick"`
	// OffsetTick is how far into the source material playback begins.
	OffsetTick int       `json:"offset_tick,omitempty"`
	Loop       *ClipLoop `json:"loop,omitempty"`

	Name  string `json:"name,omitempty"`
	Color string `json:"color,omitempty"`
	Muted bool   `json:"muted,omitempty"`

	GainDB  float64 `json:"gain_db,omitempty"`
	FadeIn  int     `json:"fade_in,omitempty"`
	FadeOut int     `json:"fade_out,omitempty"`

	Audio *AudioClip `json:"audio,omitempty"`
	MIDI  *MIDIClip  `json:"midi,omitempty"`
}

// ClipLoop repeats a clip's content within its length.
type ClipLoop struct {
	LengthTick int  `json:"length_tick"`
	Enabled    bool `json:"enabled"`
}

// AudioClip is the audio payload of a clip.
type AudioClip struct {
	AssetID string      `json:"asset_id"`
	Stretch StretchMode `json:"stretch"`
	// Rate is the playback rate multiplier for repitch mode.
	Rate    float64 `json:"rate,omitempty"`
	Reverse bool    `json:"reverse,omitempty"`
}

// MIDIClip is the MIDI payload of a clip.
type MIDIClip struct {
	Notes []Note   `json:"notes"`
	CC    []CCLane `json:"cc,omitempty"`
}

// Note is one MIDI note. Ticks are relative to the clip.
type Note struct {
	ID         string `json:"id"`
	Tick       int    `json:"tick"`
	LengthTick int    `json:"length_tick"`
	Pitch      int    `json:"pitch"`
	Velocity   int    `json:"velocity"`

	ReleaseVelocity int `json:"release_velocity,omitempty"`
	Channel         int `json:"channel,omitempty"`
	// Probability is the chance the note fires, 0..1. Zero means unset, which
	// is treated as certain.
	Probability float64 `json:"probability,omitempty"`
}

// CCLane holds continuous-controller points for one controller number.
type CCLane struct {
	Controller int       `json:"controller"`
	Points     []CCPoint `json:"points"`
}

// CCPoint is one controller value at a tick.
type CCPoint struct {
	Tick  int `json:"tick"`
	Value int `json:"value"`
}

// Marker is a named position on the timeline.
type Marker struct {
	ID   string `json:"id"`
	Tick int    `json:"tick"`
	Name string `json:"name"`
}

// Section is a named range, used for arrangement structure and as a render range.
type Section struct {
	ID         string `json:"id"`
	StartTick  int    `json:"start_tick"`
	LengthTick int    `json:"length_tick"`
	Name       string `json:"name"`
	Color      string `json:"color,omitempty"`
}

// AutomationLane holds points for one node parameter over time. Values are
// normalized 0..1; the node manifest maps them onto the parameter's real range,
// so a lane stays valid when a parameter's range changes.
type AutomationLane struct {
	ID      string            `json:"id"`
	TrackID string            `json:"track_id,omitempty"`
	NodeID  string            `json:"node_id"`
	Param   string            `json:"param"`
	Points  []AutomationPoint `json:"points"`
}

// AutomationPoint is one automation value at a tick.
type AutomationPoint struct {
	Tick  int     `json:"tick"`
	Value float64 `json:"value"`
	Curve Curve   `json:"curve,omitempty"`
}

// AssetRef references a content-addressed asset held in the project directory.
// The bytes live on disk; this is the document's view of them.
type AssetRef struct {
	ID     string    `json:"id"`
	SHA256 string    `json:"sha256"`
	Kind   AssetKind `json:"kind"`
	MIME   string    `json:"mime,omitempty"`
	Name   string    `json:"name,omitempty"`
	Bytes  int64     `json:"bytes,omitempty"`

	DurationMS int `json:"duration_ms,omitempty"`
	SampleRate int `json:"sample_rate,omitempty"`
	Channels   int `json:"channels,omitempty"`

	// Provenance records how a generated asset came to be, so an AI result can
	// always be traced back to its prompt and provider.
	Provenance map[string]any `json:"provenance,omitempty"`
}

// Canvas is the graph editor layout sidecar. Filled in Phase 1.
type Canvas struct {
	Nodes map[string]CanvasNode `json:"nodes"`
}

// CanvasNode is one node's on-screen placement.
type CanvasNode struct {
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	W         float64 `json:"w,omitempty"`
	H         float64 `json:"h,omitempty"`
	Collapsed bool    `json:"collapsed,omitempty"`
}

// Meta carries document bookkeeping.
type Meta struct {
	// Version increments on every applied operation batch and is the basis for
	// optimistic concurrency between clients and agents.
	Version int64    `json:"version"`
	Tags    []string `json:"tags,omitempty"`
}

// NewProject returns a valid, empty song: 120 BPM, 4/4, 48 kHz, C major.
func NewProject(id, name string) Project {
	return Project{
		Schema: SchemaVersion,
		ID:     id,
		Name:   name,
		Settings: Settings{
			SampleRate: 48000,
			PPQ:        PPQ,
			Key:        Key{Root: 0, Scale: "major"},
		},
		TempoMap:       []TempoEvent{{Tick: 0, BPM: 120, Curve: CurveStep}},
		TimeSignatures: []TimeSignature{{Bar: 1, Numerator: 4, Denominator: 4}},
		// Non-nil so the document marshals as [] rather than null; the
		// TypeScript reducer would otherwise need a null case per collection.
		Tracks: []Track{},
		Graph:  Graph{Nodes: []GraphNode{}, Edges: []GraphEdge{}},
		Arrangement: Arrangement{
			Clips:      []Clip{},
			Markers:    []Marker{},
			Sections:   []Section{},
			Automation: []AutomationLane{},
		},
		Assets: []AssetRef{},
		Canvas: Canvas{Nodes: map[string]CanvasNode{}},
		Meta:   Meta{Version: 1},
	}
}

// Validate reports the first structural problem with the document. It is total:
// every stored or submitted document passes through it, so a malformed document
// cannot reach the engine or the reducer.
func (p Project) Validate() error {
	if p.Schema != SchemaVersion {
		return fmt.Errorf("schema must be %d (got %d)", SchemaVersion, p.Schema)
	}
	if p.ID == "" || !projectIDPattern.MatchString(p.ID) {
		return fmt.Errorf("id must match %s (got %q)", projectIDPattern, p.ID)
	}
	if p.Name == "" {
		return fmt.Errorf("name must not be empty")
	}
	if err := p.Settings.validate(); err != nil {
		return err
	}
	if err := validateTempoMap(p.TempoMap); err != nil {
		return err
	}
	if err := validateTimeSignatures(p.TimeSignatures); err != nil {
		return err
	}
	return p.validateStructure()
}

func (s Settings) validate() error {
	if _, ok := supportedSampleRates[s.SampleRate]; !ok {
		return fmt.Errorf("settings.sample_rate must be 44100, 48000, 88200 or 96000 (got %d)", s.SampleRate)
	}
	if s.PPQ != PPQ {
		return fmt.Errorf("settings.ppq must be %d (got %d)", PPQ, s.PPQ)
	}
	if s.Key.Root < 0 || s.Key.Root > 11 {
		return fmt.Errorf("settings.key.root must be 0..11 (got %d)", s.Key.Root)
	}
	if s.Loop.StartTick < 0 || s.Loop.EndTick < 0 {
		return fmt.Errorf("settings.loop ticks must not be negative")
	}
	if s.Loop.EndTick != 0 && s.Loop.EndTick < s.Loop.StartTick {
		return fmt.Errorf("settings.loop end_tick must not precede start_tick")
	}
	return nil
}

func validateTempoMap(events []TempoEvent) error {
	if len(events) == 0 {
		return fmt.Errorf("tempo_map must contain at least one event")
	}
	if events[0].Tick != 0 {
		return fmt.Errorf("tempo_map must define a tempo at tick 0")
	}
	for i, ev := range events {
		if ev.BPM <= 0 {
			return fmt.Errorf("tempo_map[%d].bpm must be positive (got %v)", i, ev.BPM)
		}
		if ev.Curve != CurveStep && ev.Curve != CurveLinear {
			return fmt.Errorf("tempo_map[%d].curve must be step or linear (got %q)", i, ev.Curve)
		}
		if i > 0 && ev.Tick <= events[i-1].Tick {
			return fmt.Errorf("tempo_map ticks must be in ascending order (index %d)", i)
		}
	}
	return nil
}

func validateTimeSignatures(signatures []TimeSignature) error {
	if len(signatures) == 0 {
		return fmt.Errorf("time_signatures must contain at least one entry")
	}
	if signatures[0].Bar != 1 {
		return fmt.Errorf("time_signatures must define a signature at bar 1")
	}
	for i, sig := range signatures {
		if sig.Numerator <= 0 {
			return fmt.Errorf("time_signatures[%d].numerator must be positive (got %d)", i, sig.Numerator)
		}
		if sig.Denominator <= 0 || sig.Denominator&(sig.Denominator-1) != 0 {
			return fmt.Errorf("time_signatures[%d].denominator must be a power of two (got %d)", i, sig.Denominator)
		}
		if i > 0 && sig.Bar <= signatures[i-1].Bar {
			return fmt.Errorf("time_signatures bars must be in ascending order (index %d)", i)
		}
	}
	return nil
}

// ApplyDefaultTemplate fills an empty project with the smallest graph that
// makes a sound: a tone through a channel to the master.
//
// A new song that produces silence when you press play gives no signal about
// whether anything works — the transport moves, the meters sit still, and there
// is nothing to distinguish "empty project" from "broken engine". One audible
// node answers that immediately, and it is the first thing a user replaces.
func ApplyDefaultTemplate(p Project) Project {
	if len(p.Graph.Nodes) > 0 {
		return p
	}

	// A song that plays something.
	//
	// A bare oscillator into a channel proves the audio path works and teaches
	// nothing: it drones the moment the project opens, has no track, and shows
	// none of what the graph is for. This is the smallest patch that is
	// recognisably music — an instrument on a track, notes in a clip, and a
	// modulator shaping the filter — so opening a new song demonstrates the
	// idea rather than merely making a noise.
	//
	// It is silent until the transport rolls, which is what a musician expects
	// and what a drone very much is not.
	p.Tracks = []Track{{
		ID:    "track-lead",
		Name:  "Lead",
		Kind:  TrackInstrument,
		Color: "#5b86ff",
		Nodes: TrackNodes{Input: "in-lead", Instrument: "synth-lead", Channel: "ch-lead"},
	}}

	p.Graph.Nodes = []GraphNode{
		{ID: "in-lead", Type: "io.track_in", Realm: RealmRT, Title: "Notes", TrackID: "track-lead"},
		{
			ID: "synth-lead", Type: "inst.polysynth", Realm: RealmRT, Title: "Lead",
			TrackID: "track-lead",
			Params: map[string]any{
				"gain": 0.22, "cutoff": 1200.0, "resonance": 0.35,
				"attack": 8.0, "decay": 320.0, "sustain": 0.55, "release": 420.0,
				"filter_env": 0.55, "detune": 12.0, "waveform": "saw",
			},
		},
		{
			ID: "lfo-filter", Type: "mod.lfo", Realm: RealmRT, Title: "Filter Sweep",
			Params: map[string]any{"rate": 0.4, "depth": 1.0, "shape": "triangle"},
		},
		{ID: "ch-lead", Type: "mix.channel", Realm: RealmRT, Title: "Lead", TrackID: "track-lead"},
		{ID: "master", Type: "mix.master", Realm: RealmRT, Title: "Master"},
	}

	// Addressable, because Amount is a pointer: an absent amount means "full
	// depth", and a template that swept the filter end to end would sound like
	// a demo rather than a starting point.
	sweepDepth := 0.35

	p.Graph.Edges = []GraphEdge{
		{ID: "e-in-synth", From: Port{Node: "in-lead", Port: "out"}, To: Port{Node: "synth-lead", Port: "notes"}},
		{ID: "e-synth-ch", From: Port{Node: "synth-lead", Port: "out"}, To: Port{Node: "ch-lead", Port: "in"}},
		{ID: "e-ch-master", From: Port{Node: "ch-lead", Port: "out"}, To: Port{Node: "master", Port: "in"}},
		// Modulation: the LFO opens and closes the synth's filter. Depth is
		// modest, because a template that sweeps the whole range sounds like a
		// demo rather than a starting point.
		{
			ID:     "e-lfo-cutoff",
			From:   Port{Node: "lfo-filter", Port: "out"},
			To:     Port{Node: "synth-lead", Port: "param:cutoff"},
			Amount: &sweepDepth,
		},
	}

	// The LFO sits below and to the left of the track, outside its group: it
	// is not a track member, and drawing it inside the track's box would say
	// otherwise. Left rather than beneath the synth because its wire lands on
	// the synth's cutoff socket, which is on the synth's left edge — and
	// because the synth card is tall, one row per modulatable parameter, so
	// anything placed directly under it is hidden behind it.
	p.Canvas.Nodes = map[string]CanvasNode{
		"in-lead":    {X: 40, Y: 80},
		"synth-lead": {X: 280, Y: 80},
		"lfo-filter": {X: 40, Y: 400},
		"ch-lead":    {X: 540, Y: 80},
		"master":     {X: 780, Y: 80},
	}

	// Two bars of a minor arpeggio, so pressing play produces music rather than
	// a single held note.
	const beat = PPQ
	type step struct {
		tick  int
		pitch int
	}
	pattern := []step{
		{0, 57}, {beat / 2, 64}, {beat, 60}, {beat * 3 / 2, 67},
		{beat * 2, 57}, {beat * 5 / 2, 64}, {beat * 3, 60}, {beat * 7 / 2, 69},
		{beat * 4, 55}, {beat * 9 / 2, 62}, {beat * 5, 58}, {beat * 11 / 2, 65},
		{beat * 6, 55}, {beat * 13 / 2, 62}, {beat * 7, 58}, {beat * 15 / 2, 67},
	}

	notes := make([]Note, 0, len(pattern))
	for i, s := range pattern {
		notes = append(notes, Note{
			ID:         fmt.Sprintf("n-%d", i+1),
			Tick:       s.tick,
			LengthTick: beat / 2,
			Pitch:      s.pitch,
			Velocity:   88,
		})
	}

	p.Arrangement.Clips = []Clip{{
		ID:         "clip-lead",
		TrackID:    "track-lead",
		Kind:       ClipMIDI,
		Name:       "Arp",
		StartTick:  0,
		LengthTick: beat * 8,
		MIDI:       &MIDIClip{Notes: notes},
	}}

	// A loop over the two bars, enabled, so the pattern repeats while the user
	// edits it instead of playing once into silence.
	p.Settings.Loop = Loop{StartTick: 0, EndTick: beat * 8, Enabled: true}

	return p
}
