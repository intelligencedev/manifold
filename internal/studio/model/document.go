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

// Track, Graph, Arrangement, AssetRef and Canvas are Phase 1 shapes. They are
// declared as empty structs so the document's JSON shape is stable from the
// start and the TypeScript mirror does not need to change when they gain fields.

// Track is a projection of a chain of graph nodes. Filled in Phase 1.
type Track struct{}

// Graph is the typed-port node graph: the truth for signal flow and for AI
// pipelines. Filled in Phase 1.
type Graph struct {
	Nodes []GraphNode `json:"nodes"`
	Edges []GraphEdge `json:"edges"`
}

// GraphNode is one node in the graph. Filled in Phase 1.
type GraphNode struct{}

// GraphEdge connects two node ports. Filled in Phase 1.
type GraphEdge struct{}

// Arrangement holds clips, markers, sections and automation. Filled in Phase 1.
type Arrangement struct {
	Clips      []Clip           `json:"clips"`
	Markers    []Marker         `json:"markers"`
	Sections   []Section        `json:"sections"`
	Automation []AutomationLane `json:"automation"`
}

// Clip is an audio or MIDI region on a track. Filled in Phase 1.
type Clip struct{}

// Marker is a named position. Filled in Phase 1.
type Marker struct{}

// Section is a named range. Filled in Phase 1.
type Section struct{}

// AutomationLane holds automation points for one parameter. Filled in Phase 1.
type AutomationLane struct{}

// AssetRef references a content-addressed asset. Filled in Phase 1.
type AssetRef struct{}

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
	return validateTimeSignatures(p.TimeSignatures)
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
