package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewProject(t *testing.T) {
	t.Parallel()

	p := NewProject("proj-1", "First Song")

	require.Equal(t, SchemaVersion, p.Schema)
	require.Equal(t, "proj-1", p.ID)
	require.Equal(t, "First Song", p.Name)
	require.Equal(t, 48000, p.Settings.SampleRate)
	require.Equal(t, PPQ, p.Settings.PPQ)
	require.NoError(t, p.Validate())

	// A new project is a playable empty song: one tempo event at tick 0 and one
	// time signature at bar 1, so the transport has a defined tempo everywhere.
	require.Len(t, p.TempoMap, 1)
	require.Equal(t, 0, p.TempoMap[0].Tick)
	require.Equal(t, 120.0, p.TempoMap[0].BPM)
	require.Len(t, p.TimeSignatures, 1)
	require.Equal(t, 1, p.TimeSignatures[0].Bar)
	require.Equal(t, 4, p.TimeSignatures[0].Numerator)
	require.Equal(t, 4, p.TimeSignatures[0].Denominator)
}

func TestProjectValidate(t *testing.T) {
	t.Parallel()

	valid := func(mutate func(*Project)) Project {
		p := NewProject("proj-1", "Song")
		if mutate != nil {
			mutate(&p)
		}
		return p
	}

	tests := []struct {
		name    string
		project Project
		wantErr string
	}{
		{name: "new project is valid", project: valid(nil)},
		{
			name:    "wrong schema rejected",
			project: valid(func(p *Project) { p.Schema = 99 }),
			wantErr: "schema",
		},
		{
			name:    "empty id rejected",
			project: valid(func(p *Project) { p.ID = "" }),
			wantErr: "id",
		},
		{
			name:    "invalid id characters rejected",
			project: valid(func(p *Project) { p.ID = "bad id/../x" }),
			wantErr: "id",
		},
		{
			name:    "empty name rejected",
			project: valid(func(p *Project) { p.Name = "" }),
			wantErr: "name",
		},
		{
			name:    "unsupported sample rate rejected",
			project: valid(func(p *Project) { p.Settings.SampleRate = 12345 }),
			wantErr: "sample_rate",
		},
		{
			name:    "wrong ppq rejected",
			project: valid(func(p *Project) { p.Settings.PPQ = 480 }),
			wantErr: "ppq",
		},
		{
			name:    "empty tempo map rejected",
			project: valid(func(p *Project) { p.TempoMap = nil }),
			wantErr: "tempo_map",
		},
		{
			name: "tempo map not starting at zero rejected",
			project: valid(func(p *Project) {
				p.TempoMap = []TempoEvent{{Tick: 480, BPM: 120, Curve: CurveStep}}
			}),
			wantErr: "tick 0",
		},
		{
			name: "non-positive bpm rejected",
			project: valid(func(p *Project) {
				p.TempoMap = []TempoEvent{{Tick: 0, BPM: 0, Curve: CurveStep}}
			}),
			wantErr: "bpm",
		},
		{
			name: "unsorted tempo map rejected",
			project: valid(func(p *Project) {
				p.TempoMap = []TempoEvent{
					{Tick: 0, BPM: 120, Curve: CurveStep},
					{Tick: 960, BPM: 130, Curve: CurveStep},
					{Tick: 480, BPM: 140, Curve: CurveStep},
				}
			}),
			wantErr: "ascending",
		},
		{
			name:    "empty time signatures rejected",
			project: valid(func(p *Project) { p.TimeSignatures = nil }),
			wantErr: "time_signatures",
		},
		{
			name: "time signature not starting at bar 1 rejected",
			project: valid(func(p *Project) {
				p.TimeSignatures = []TimeSignature{{Bar: 2, Numerator: 4, Denominator: 4}}
			}),
			wantErr: "bar 1",
		},
		{
			name: "non-power-of-two denominator rejected",
			project: valid(func(p *Project) {
				p.TimeSignatures = []TimeSignature{{Bar: 1, Numerator: 4, Denominator: 3}}
			}),
			wantErr: "denominator",
		},
		{
			name: "negative loop rejected",
			project: valid(func(p *Project) {
				p.Settings.Loop.StartTick = -1
			}),
			wantErr: "loop",
		},
		{
			name: "inverted loop rejected",
			project: valid(func(p *Project) {
				p.Settings.Loop.StartTick = 960
				p.Settings.Loop.EndTick = 480
			}),
			wantErr: "loop",
		},
		{
			name: "key root out of range rejected",
			project: valid(func(p *Project) {
				p.Settings.Key.Root = 12
			}),
			wantErr: "key",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.project.Validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// TestProjectJSONRoundTrip pins the wire shape. The TypeScript mirror in
// src/types/studio/ and the Go type must agree field-for-field, so the snake_case
// tags are part of the contract rather than an implementation detail.
func TestProjectJSONRoundTrip(t *testing.T) {
	t.Parallel()

	p := NewProject("proj-1", "Song")
	p.ManifoldProjectID = "manifold-123"

	data, err := json.Marshal(p)
	require.NoError(t, err)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(data, &raw))
	for _, key := range []string{
		"schema", "id", "name", "manifold_project_id", "settings",
		"tempo_map", "time_signatures", "tracks", "graph", "arrangement",
		"assets", "canvas", "meta",
	} {
		require.Contains(t, raw, key, "missing wire field %q", key)
	}

	var back Project
	require.NoError(t, json.Unmarshal(data, &back))
	require.Equal(t, p, back)
	require.NoError(t, back.Validate())
}

// TestEmptyProjectHasNonNilCollections keeps the JSON shape stable: a nil slice
// marshals to null, which the TypeScript reducer would have to special-case.
func TestEmptyProjectHasNonNilCollections(t *testing.T) {
	t.Parallel()

	data, err := json.Marshal(NewProject("p", "n"))
	require.NoError(t, err)

	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &raw))
	for _, key := range []string{"tracks", "assets"} {
		require.Equal(t, "[]", string(raw[key]), "%s must marshal as [] not null", key)
	}
}
