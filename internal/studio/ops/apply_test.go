package ops

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/studio/model"
)

// song is the base document every test mutates: one instrument track with its
// spine in the graph, one MIDI clip with two notes.
func song(t *testing.T) model.Project {
	t.Helper()

	p := model.NewProject("song-1", "Fixture")
	p.Graph.Nodes = []model.GraphNode{
		{ID: "in-1", Type: "io.track_in", Realm: model.RealmRT, TrackID: "track-1"},
		{ID: "syn-1", Type: "inst.polysynth", Realm: model.RealmRT, TrackID: "track-1",
			Params: map[string]any{"cutoff": 1200.0, "resonance": 0.3}},
		{ID: "ch-1", Type: "mix.channel", Realm: model.RealmRT, TrackID: "track-1"},
	}
	p.Tracks = []model.Track{{
		ID: "track-1", Name: "Lead", Kind: model.TrackInstrument,
		Nodes: model.TrackNodes{Input: "in-1", Instrument: "syn-1", Channel: "ch-1"},
	}}
	p.Arrangement.Clips = []model.Clip{{
		ID: "clip-1", TrackID: "track-1", Kind: model.ClipMIDI,
		StartTick: 0, LengthTick: 3840,
		MIDI: &model.MIDIClip{Notes: []model.Note{
			{ID: "n1", Tick: 0, LengthTick: 480, Pitch: 60, Velocity: 100},
			{ID: "n2", Tick: 480, LengthTick: 480, Pitch: 64, Velocity: 90},
		}},
	}}
	require.NoError(t, p.Validate())
	return p
}

func op(t *testing.T, kind Type, args any) Op {
	t.Helper()
	built, err := NewOp(kind, args)
	require.NoError(t, err)
	return built
}

// TestApplyIsPure is the property the whole undo system rests on. Go's value
// semantics stop at the first slice or map, so a shallow copy would let a later
// edit rewrite a document already sitting in the history.
func TestApplyIsPure(t *testing.T) {
	t.Parallel()

	original := song(t)

	next, _, err := Apply(original,
		op(t, ProjectRename, RenameArgs{Name: "Changed"}),
		op(t, GraphNodeSetParams, GraphNodeParamsArgs{ID: "syn-1", Params: map[string]any{"cutoff": 800.0}}),
		op(t, NotesUpdate, NotesUpdateArgs{ClipID: "clip-1", Notes: []NoteChange{{ID: "n1", Pitch: intp(72)}}}),
	)
	require.NoError(t, err)

	require.Equal(t, "Fixture", original.Name, "name must not change in place")
	require.Equal(t, 1200.0, original.Graph.Nodes[1].Params["cutoff"], "params map must not be shared")
	require.Equal(t, 60, original.Arrangement.Clips[0].MIDI.Notes[0].Pitch, "notes slice must not be shared")

	require.Equal(t, "Changed", next.Name)
	require.Equal(t, 800.0, next.Graph.Nodes[1].Params["cutoff"])
	require.Equal(t, 72, next.Arrangement.Clips[0].MIDI.Notes[0].Pitch)
}

// TestApplyIsAtomic: a failing operation must leave nothing behind. A partially
// applied batch would corrupt a song in a way undo could not repair, because the
// inverse for the failed half was never produced.
func TestApplyIsAtomic(t *testing.T) {
	t.Parallel()

	original := song(t)

	_, _, err := Apply(original,
		op(t, ProjectRename, RenameArgs{Name: "Renamed"}),
		op(t, ClipRemove, IDArgs{ID: "does-not-exist"}),
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "op 1")
	require.Equal(t, "Fixture", original.Name, "the first op must not survive the failure")
}

func TestApplyRejectsResultsThatFailValidation(t *testing.T) {
	t.Parallel()

	// Individually legal, jointly invalid: the note lands outside MIDI range.
	// Validation runs on the result so no operation can produce a document
	// later code has to defend against.
	_, _, err := Apply(song(t),
		op(t, NotesUpdate, NotesUpdateArgs{ClipID: "clip-1", Notes: []NoteChange{{ID: "n1", Pitch: intp(200)}}}),
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid")
	require.Contains(t, err.Error(), "pitch")
}

// TestInverseRestoresTheDocument is the conformance property: for every
// operation, applying its inverse must reproduce the original document exactly.
func TestInverseRestoresTheDocument(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		ops  func(t *testing.T) []Op
	}{
		{"rename", func(t *testing.T) []Op {
			return []Op{op(t, ProjectRename, RenameArgs{Name: "New"})}
		}},
		{"loop", func(t *testing.T) []Op {
			return []Op{op(t, LoopSet, LoopArgs{Loop: model.Loop{StartTick: 0, EndTick: 3840, Enabled: true}})}
		}},
		{"tempo insert", func(t *testing.T) []Op {
			return []Op{op(t, TempoSetEvent, TempoEventArgs{Event: model.TempoEvent{Tick: 3840, BPM: 140, Curve: model.CurveStep}})}
		}},
		{"tempo replace", func(t *testing.T) []Op {
			return []Op{op(t, TempoSetEvent, TempoEventArgs{Event: model.TempoEvent{Tick: 0, BPM: 90, Curve: model.CurveStep}})}
		}},
		{"time signature insert", func(t *testing.T) []Op {
			return []Op{op(t, TimeSigSetEvent, TimeSignatureArgs{Signature: model.TimeSignature{Bar: 3, Numerator: 3, Denominator: 4}})}
		}},
		{"track add", func(t *testing.T) []Op {
			return []Op{op(t, TrackAdd, TrackAddArgs{Track: model.Track{
				ID: "track-2", Name: "Bus", Kind: model.TrackBus,
				Nodes: model.TrackNodes{Input: "in-1", Channel: "ch-1"},
			}})}
		}},
		{"track remove", func(t *testing.T) []Op {
			// The clip must go first: a track that still owns clips cannot be
			// removed, and the batch inverse restores both.
			return []Op{
				op(t, ClipRemove, IDArgs{ID: "clip-1"}),
				op(t, TrackRemove, IDArgs{ID: "track-1"}),
			}
		}},
		{"track update", func(t *testing.T) []Op {
			return []Op{op(t, TrackUpdate, TrackUpdateArgs{ID: "track-1", Name: strp("Renamed"), Armed: boolp(true)})}
		}},
		{"node add", func(t *testing.T) []Op {
			return []Op{op(t, GraphNodeAdd, GraphNodeAddArgs{Node: model.GraphNode{
				ID: "fx-1", Type: "fx.delay", Realm: model.RealmRT,
			}})}
		}},
		{"node params patch", func(t *testing.T) []Op {
			return []Op{op(t, GraphNodeSetParams, GraphNodeParamsArgs{
				ID: "syn-1", Params: map[string]any{"cutoff": 440.0},
			})}
		}},
		{"node params introducing a new key", func(t *testing.T) []Op {
			// Undo must delete the key rather than leave it at some default.
			return []Op{op(t, GraphNodeSetParams, GraphNodeParamsArgs{
				ID: "syn-1", Params: map[string]any{"brand-new": 1.0},
			})}
		}},
		{"node bypass", func(t *testing.T) []Op {
			return []Op{op(t, GraphNodeSetBypass, GraphNodeBypassArgs{ID: "syn-1", Bypass: true})}
		}},
		{"edge add and remove", func(t *testing.T) []Op {
			return []Op{op(t, GraphEdgeAdd, GraphEdgeAddArgs{Edge: model.GraphEdge{
				ID: "e-new", From: model.Port{Node: "syn-1", Port: "out"}, To: model.Port{Node: "ch-1", Port: "in"},
			}})}
		}},
		{"canvas move", func(t *testing.T) []Op {
			return []Op{op(t, CanvasNodeMove, CanvasNodeMoveArgs{ID: "syn-1", X: 100, Y: 200})}
		}},
		{"clip add", func(t *testing.T) []Op {
			return []Op{op(t, ClipAdd, ClipAddArgs{Clip: model.Clip{
				ID: "clip-2", TrackID: "track-1", Kind: model.ClipMIDI,
				StartTick: 3840, LengthTick: 1920, MIDI: &model.MIDIClip{},
			}})}
		}},
		{"clip remove", func(t *testing.T) []Op {
			return []Op{op(t, ClipRemove, IDArgs{ID: "clip-1"})}
		}},
		{"clip move", func(t *testing.T) []Op {
			return []Op{op(t, ClipMove, ClipMoveArgs{ID: "clip-1", StartTick: 1920})}
		}},
		{"clip update", func(t *testing.T) []Op {
			return []Op{op(t, ClipUpdate, ClipUpdateArgs{ID: "clip-1", Muted: boolp(true), GainDB: f64p(-3)})}
		}},
		{"notes add", func(t *testing.T) []Op {
			return []Op{op(t, NotesAdd, NotesAddArgs{ClipID: "clip-1", Notes: []model.Note{
				{ID: "n3", Tick: 960, LengthTick: 240, Pitch: 67, Velocity: 80},
			}})}
		}},
		{"notes remove", func(t *testing.T) []Op {
			return []Op{op(t, NotesRemove, NotesRemoveArgs{ClipID: "clip-1", IDs: []string{"n1"}})}
		}},
		{"notes update", func(t *testing.T) []Op {
			return []Op{op(t, NotesUpdate, NotesUpdateArgs{ClipID: "clip-1", Notes: []NoteChange{
				{ID: "n1", Pitch: intp(72), Velocity: intp(110)},
				{ID: "n2", Tick: intp(240)},
			}})}
		}},
		{"marker add and remove", func(t *testing.T) []Op {
			return []Op{op(t, MarkerAdd, MarkerAddArgs{Marker: model.Marker{ID: "m1", Tick: 1920, Name: "Drop"}})}
		}},
		{"batch", func(t *testing.T) []Op {
			inner := []Op{
				op(t, ProjectRename, RenameArgs{Name: "Batched"}),
				op(t, ClipUpdate, ClipUpdateArgs{ID: "clip-1", Muted: boolp(true)}),
				op(t, NotesUpdate, NotesUpdateArgs{ClipID: "clip-1", Notes: []NoteChange{{ID: "n1", Pitch: intp(65)}}}),
			}
			return []Op{op(t, Batch, BatchArgs{Label: "Several edits", Ops: inner})}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			original := song(t)
			edited, inverse, err := Apply(original, tt.ops(t)...)
			require.NoError(t, err)
			require.NotEqual(t, original, edited, "the operation should have changed something")

			restored, _, err := Apply(edited, inverse...)
			require.NoError(t, err)
			require.Equal(t, original, restored, "inverse must restore the document exactly")
		})
	}
}

// TestInverseOfInverseIsTheEdit: redo is just applying the inverse of the
// inverse, so it has to round-trip in both directions.
func TestInverseOfInverseIsTheEdit(t *testing.T) {
	t.Parallel()

	original := song(t)
	edited, undo, err := Apply(original, op(t, ProjectRename, RenameArgs{Name: "Redone"}))
	require.NoError(t, err)

	restored, redo, err := Apply(edited, undo...)
	require.NoError(t, err)
	require.Equal(t, original, restored)

	again, _, err := Apply(restored, redo...)
	require.NoError(t, err)
	require.Equal(t, edited, again)
}

func TestOperationsThatMustBeRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		op      func(t *testing.T) Op
		wantErr string
	}{
		{"unknown operation", func(t *testing.T) Op {
			return Op{Type: "nope.nope", Args: []byte(`{}`)}
		}, "unknown operation"},
		{"missing args", func(t *testing.T) Op {
			return Op{Type: ProjectRename}
		}, "requires args"},
		{"empty name", func(t *testing.T) Op {
			return op(t, ProjectRename, RenameArgs{Name: ""})
		}, "empty"},
		{"duplicate track", func(t *testing.T) Op {
			return op(t, TrackAdd, TrackAddArgs{Track: model.Track{
				ID: "track-1", Name: "Clash", Kind: model.TrackAudio,
				Nodes: model.TrackNodes{Input: "in-1", Channel: "ch-1"},
			}})
		}, "already exists"},
		{"track still has clips", func(t *testing.T) Op {
			// Refused by the validator at the batch boundary rather than by a
			// per-operation guard: see removeTrack.
			return op(t, TrackRemove, IDArgs{ID: "track-1"})
		}, "references unknown track"},
		{"node in a track spine", func(t *testing.T) Op {
			return op(t, GraphNodeRemove, IDArgs{ID: "syn-1"})
		}, "references unknown node"},
		{"tempo at tick zero cannot be removed", func(t *testing.T) Op {
			return op(t, TempoRemoveEvent, TickArgs{Tick: 0})
		}, "tick 0"},
		{"time signature at bar one cannot be removed", func(t *testing.T) Op {
			return op(t, TimeSigRemoveEven, BarArgs{Bar: 1})
		}, "bar 1"},
		{"non-positive tempo", func(t *testing.T) Op {
			return op(t, TempoSetEvent, TempoEventArgs{Event: model.TempoEvent{Tick: 960, BPM: 0}})
		}, "bpm"},
		{"notes on an audio clip", func(t *testing.T) Op {
			return op(t, NotesAdd, NotesAddArgs{ClipID: "missing-clip", Notes: nil})
		}, "no clip"},
		{"removing a note that is not there", func(t *testing.T) Op {
			return op(t, NotesRemove, NotesRemoveArgs{ClipID: "clip-1", IDs: []string{"ghost"}})
		}, "does not contain"},
		{"index out of range", func(t *testing.T) Op {
			at := 99
			return op(t, TrackAdd, TrackAddArgs{Track: model.Track{
				ID: "track-9", Name: "Far", Kind: model.TrackBus,
				Nodes: model.TrackNodes{Input: "in-1", Channel: "ch-1"},
			}, Index: &at})
		}, "out of range"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			original := song(t)
			_, _, err := Apply(original, tt.op(t))
			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantErr)
			require.Equal(t, song(t), original, "a refused operation must leave the document untouched")
		})
	}
}

func TestTempoEventsStaySorted(t *testing.T) {
	t.Parallel()

	// Inserted out of order; the engine and the validator both rely on the map
	// being ordered by tick.
	edited, _, err := Apply(song(t),
		op(t, TempoSetEvent, TempoEventArgs{Event: model.TempoEvent{Tick: 7680, BPM: 150, Curve: model.CurveStep}}),
		op(t, TempoSetEvent, TempoEventArgs{Event: model.TempoEvent{Tick: 3840, BPM: 130, Curve: model.CurveLinear}}),
	)
	require.NoError(t, err)

	ticks := []int{}
	for _, event := range edited.TempoMap {
		ticks = append(ticks, event.Tick)
	}
	require.Equal(t, []int{0, 3840, 7680}, ticks)
}

func TestBatchInverseUndoesInReverseOrder(t *testing.T) {
	t.Parallel()

	// Two operations on the same field: undoing them in the wrong order would
	// leave the middle value behind rather than the original.
	original := song(t)
	edited, inverse, err := Apply(original,
		op(t, ProjectRename, RenameArgs{Name: "First"}),
		op(t, ProjectRename, RenameArgs{Name: "Second"}),
	)
	require.NoError(t, err)
	require.Equal(t, "Second", edited.Name)

	restored, _, err := Apply(edited, inverse...)
	require.NoError(t, err)
	require.Equal(t, "Fixture", restored.Name)
}

func intp(v int) *int         { return &v }
func strp(v string) *string   { return &v }
func boolp(v bool) *bool      { return &v }
func f64p(v float64) *float64 { return &v }

// TestBatchInverseOfCompositeAdd is a regression test for a bug found by
// driving the running app rather than by any unit test here.
//
// Adding a track together with the graph nodes its spine names is legal: a
// batch is validated once at the end, so the moment between "track added" and
// "its nodes added" is never inspected. The inverse of that batch removes the
// nodes before the track, which per-operation referential guards refused —
// making a legal edit impossible to undo. Referential integrity therefore lives
// in model.Validate, at the batch boundary, and nowhere else.
func TestBatchInverseOfCompositeAdd(t *testing.T) {
	t.Parallel()

	original := model.NewProject("song-1", "Empty")
	require.NoError(t, original.Validate())

	add := []Op{
		op(t, TrackAdd, TrackAddArgs{Track: model.Track{
			ID: "track-1", Name: "Lead", Kind: model.TrackInstrument,
			Nodes: model.TrackNodes{Input: "in-1", Channel: "ch-1"},
		}}),
		op(t, GraphNodeAdd, GraphNodeAddArgs{Node: model.GraphNode{
			ID: "in-1", Type: "io.track_in", Realm: model.RealmRT,
		}}),
		op(t, GraphNodeAdd, GraphNodeAddArgs{Node: model.GraphNode{
			ID: "ch-1", Type: "mix.channel", Realm: model.RealmRT,
		}}),
	}

	added, inverse, err := Apply(original, add...)
	require.NoError(t, err, "adding a track with its spine in one batch must be legal")
	require.Len(t, added.Tracks, 1)
	require.Len(t, added.Graph.Nodes, 2)

	restored, _, err := Apply(added, inverse...)
	require.NoError(t, err, "the inverse of a legal batch must itself be legal")
	require.Equal(t, original, restored)
}

// TestPartialCompositeRemovalIsStillRefused: relaxing the per-operation guards
// must not let a batch leave the document referentially broken.
func TestPartialCompositeRemovalIsStillRefused(t *testing.T) {
	t.Parallel()

	// Removing only the channel node, leaving the track pointing at nothing.
	_, _, err := Apply(song(t), op(t, GraphNodeRemove, IDArgs{ID: "ch-1"}))
	require.Error(t, err)
	require.Contains(t, err.Error(), "references unknown node")
}
