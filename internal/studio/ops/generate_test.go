package ops

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/studio/model"
)

// Regenerate the conformance fixtures:
//
//	go test ./internal/studio/ops/ -run TestGenerateFixtures -update
//
// The fixtures are golden files: the expected output is produced by this
// reducer, whose behavior is established independently by apply_test.go, and
// then frozen so the TypeScript mirror has something to be held to. Generating
// them keeps the documents internally consistent — a hand-written document that
// failed model.Validate would make a case fail for a reason unrelated to the
// operation it is testing.
//
// Regenerating is not a way to make a failing test pass. If a diff appears here
// that you did not intend, the reducer changed behavior and the question is
// whether that change is correct, not whether the fixture should be updated.
var update = flag.Bool("update", false, "regenerate the conformance fixtures in testdata/")

func TestGenerateFixtures(t *testing.T) {
	if !*update {
		t.Skip("run with -update to regenerate fixtures")
	}

	for file, cases := range map[string][]fixtureSpec{
		"project.json":  projectCases(),
		"tracks.json":   trackCases(),
		"graph.json":    graphCases(),
		"clips.json":    clipCases(),
		"notes.json":    noteCases(),
		"rejected.json": rejectionCases(),
	} {
		writeFixture(t, file, cases)
	}
}

type fixtureSpec struct {
	name        string
	why         string
	doc         model.Project
	ops         []Op
	expectError string
}

func writeFixture(t *testing.T, file string, specs []fixtureSpec) {
	t.Helper()

	type outCase struct {
		Name          string         `json:"name"`
		Why           string         `json:"why"`
		Doc           model.Project  `json:"doc"`
		Ops           []Op           `json:"ops"`
		ExpectDoc     *model.Project `json:"expect_doc,omitempty"`
		ExpectInverse []Op           `json:"expect_inverse,omitempty"`
		ExpectError   string         `json:"expect_error,omitempty"`
	}

	out := struct {
		Cases []outCase `json:"cases"`
	}{}

	for _, spec := range specs {
		entry := outCase{Name: spec.name, Why: spec.why, Doc: spec.doc, Ops: spec.ops}

		got, inverse, err := Apply(spec.doc, spec.ops...)
		if spec.expectError != "" {
			require.Error(t, err, "case %q was expected to fail", spec.name)
			require.Contains(t, err.Error(), spec.expectError, "case %q", spec.name)
			entry.ExpectError = spec.expectError
		} else {
			require.NoError(t, err, "case %q", spec.name)
			entry.ExpectDoc = &got
			entry.ExpectInverse = inverse
		}
		out.Cases = append(out.Cases, entry)
	}

	raw, err := json.MarshalIndent(out, "", "  ")
	require.NoError(t, err)
	raw = append(raw, '\n')
	require.NoError(t, os.WriteFile(filepath.Join("testdata", file), raw, 0o644))
	t.Logf("wrote testdata/%s (%d cases)", file, len(out.Cases))
}

// base is the document the fixtures start from: small enough to read in a diff,
// complete enough that cross-reference validation is meaningful.
func base(t *testing.T) model.Project {
	t.Helper()
	return song(t)
}

func projectCases() []fixtureSpec {
	t := &testing.T{}
	return []fixtureSpec{
		{
			name: "rename",
			why:  "The simplest operation; if this diverges, the envelope or argument decoding differs between the two reducers.",
			doc:  base(t),
			ops:  []Op{op(t, ProjectRename, RenameArgs{Name: "Renamed"})},
		},
		{
			name: "set loop region",
			why:  "Loop is a nested struct replaced wholesale, so it checks that struct-valued arguments survive the round trip.",
			doc:  base(t),
			ops:  []Op{op(t, LoopSet, LoopArgs{Loop: model.Loop{StartTick: 0, EndTick: 7680, Enabled: true}})},
		},
		{
			name: "insert a tempo change out of order",
			why:  "The tempo map must stay sorted by tick regardless of insertion order; the engine and the validator both depend on it.",
			doc:  base(t),
			ops: []Op{
				op(t, TempoSetEvent, TempoEventArgs{Event: model.TempoEvent{Tick: 7680, BPM: 150, Curve: model.CurveStep}}),
				op(t, TempoSetEvent, TempoEventArgs{Event: model.TempoEvent{Tick: 3840, BPM: 130, Curve: model.CurveLinear}}),
			},
		},
		{
			name: "replace the tempo at tick zero",
			why:  "Setting an existing tick replaces rather than inserts, and the inverse must restore the previous BPM rather than delete the event.",
			doc:  base(t),
			ops:  []Op{op(t, TempoSetEvent, TempoEventArgs{Event: model.TempoEvent{Tick: 0, BPM: 90, Curve: model.CurveStep}})},
		},
		{
			name: "add a time signature at bar three",
			why:  "Meter changes shift every later bar, so a wrong inverse here silently moves the whole arrangement.",
			doc:  base(t),
			ops:  []Op{op(t, TimeSigSetEvent, TimeSignatureArgs{Signature: model.TimeSignature{Bar: 3, Numerator: 3, Denominator: 4}})},
		},
	}
}

func trackCases() []fixtureSpec {
	t := &testing.T{}
	return []fixtureSpec{
		{
			name: "add a track together with its spine nodes",
			why:  "A batch is validated once at the end, so a track may name nodes added later in the same batch. The inverse removes those nodes before the track, and must be equally legal — enforcing referential integrity per operation instead of at the batch boundary made this legal edit impossible to undo. Found by driving the running app, not by a unit test.",
			doc:  model.NewProject("song-1", "Empty"),
			ops: []Op{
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
			},
		},
		{
			name: "add a bus track",
			why:  "Appending a track must produce a remove inverse, not a remove-at-index one, since the append position is implied.",
			doc:  base(t),
			ops: []Op{op(t, TrackAdd, TrackAddArgs{Track: model.Track{
				ID: "track-2", Name: "Bus", Kind: model.TrackBus,
				Nodes: model.TrackNodes{Input: "in-1", Channel: "ch-1"},
			}})},
		},
		{
			name: "remove a track after its clips",
			why:  "A track that still owns clips cannot be removed, so the batch order matters and the inverse must restore both in the right order.",
			doc:  base(t),
			ops: []Op{
				op(t, ClipRemove, IDArgs{ID: "clip-1"}),
				op(t, TrackRemove, IDArgs{ID: "track-1"}),
			},
		},
		{
			name: "update only some track fields",
			why:  "The inverse must carry back exactly the fields that changed; carrying the whole track would make undo clobber concurrent edits to other fields.",
			doc:  base(t),
			ops:  []Op{op(t, TrackUpdate, TrackUpdateArgs{ID: "track-1", Name: strp("Lead Synth"), Armed: boolp(true)})},
		},
	}
}

func graphCases() []fixtureSpec {
	t := &testing.T{}
	return []fixtureSpec{
		{
			name: "patch one node parameter",
			why:  "Parameter edits are partial patches; a full replacement would push the entire parameter set into every undo entry.",
			doc:  base(t),
			ops:  []Op{op(t, GraphNodeSetParams, GraphNodeParamsArgs{ID: "syn-1", Params: map[string]any{"cutoff": 440.0}})},
		},
		{
			name: "introduce a parameter that did not exist",
			why:  "Undo must delete the key again rather than leave it at a default, which is why the inverse records nil for a previously absent key.",
			doc:  base(t),
			ops:  []Op{op(t, GraphNodeSetParams, GraphNodeParamsArgs{ID: "syn-1", Params: map[string]any{"drive": 0.5}})},
		},
		{
			name: "add and keep an edge",
			why:  "Edges are ordered, and the remove inverse must restore the original index so the graph serializes identically.",
			doc:  base(t),
			ops: []Op{op(t, GraphEdgeAdd, GraphEdgeAddArgs{Edge: model.GraphEdge{
				ID: "e-1", From: model.Port{Node: "syn-1", Port: "out"}, To: model.Port{Node: "ch-1", Port: "in"},
			}})},
		},
		{
			name: "move a node that had no canvas position",
			why:  "Undo must remove the canvas entry entirely. Moving it back to the origin looks identical on screen but leaves a record that was not there before, and the document no longer equals the one before the edit.",
			doc:  base(t),
			ops:  []Op{op(t, CanvasNodeMove, CanvasNodeMoveArgs{ID: "syn-1", X: 120, Y: 64})},
		},
	}
}

func clipCases() []fixtureSpec {
	t := &testing.T{}
	return []fixtureSpec{
		{
			name: "move a clip along the timeline",
			why:  "The inverse must restore both the start tick and the owning track, since a move can do either or both.",
			doc:  base(t),
			ops:  []Op{op(t, ClipMove, ClipMoveArgs{ID: "clip-1", StartTick: 1920})},
		},
		{
			name: "mute and trim a clip",
			why:  "Optional fields distinguish 'unset' from 'set to zero'; muting must not also reset gain.",
			doc:  base(t),
			ops:  []Op{op(t, ClipUpdate, ClipUpdateArgs{ID: "clip-1", Muted: boolp(true), LengthTick: intp(1920)})},
		},
		{
			name: "remove a clip",
			why:  "Removal must record the index so undo restores ordering, which the arrangement renders in.",
			doc:  base(t),
			ops:  []Op{op(t, ClipRemove, IDArgs{ID: "clip-1"})},
		},
	}
}

func noteCases() []fixtureSpec {
	t := &testing.T{}
	return []fixtureSpec{
		{
			name: "draw a note",
			why:  "Adding without positions appends, which is what drawing in the piano roll does.",
			doc:  base(t),
			ops: []Op{op(t, NotesAdd, NotesAddArgs{ClipID: "clip-1", Notes: []model.Note{
				{ID: "n3", Tick: 960, LengthTick: 480, Pitch: 67, Velocity: 96},
			}})},
		},
		{
			name: "remove the first of two notes",
			why:  "Undo must put the note back at index 0, not append it. Appending gives the same set of notes in a different order, which passes a careless equality check and then serializes differently forever after.",
			doc:  base(t),
			ops:  []Op{op(t, NotesRemove, NotesRemoveArgs{ClipID: "clip-1", IDs: []string{"n1"}})},
		},
		{
			name: "transpose a selection",
			why:  "A multi-note patch must produce one inverse per note carrying only the fields that changed, which is what makes a drag of many notes one undo step.",
			doc:  base(t),
			ops: []Op{op(t, NotesUpdate, NotesUpdateArgs{ClipID: "clip-1", Notes: []NoteChange{
				{ID: "n1", Pitch: intp(72)},
				{ID: "n2", Pitch: intp(76)},
			}})},
		},
		{
			name: "batch several edits under one label",
			why:  "A batch is one undo step: its inverse must be a single batch whose operations run in reverse order.",
			doc:  base(t),
			ops: []Op{op(t, Batch, BatchArgs{Label: "Humanize", Ops: []Op{
				op(t, NotesUpdate, NotesUpdateArgs{ClipID: "clip-1", Notes: []NoteChange{{ID: "n1", Tick: intp(12)}}}),
				op(t, NotesUpdate, NotesUpdateArgs{ClipID: "clip-1", Notes: []NoteChange{{ID: "n2", Tick: intp(468)}}}),
			}})},
		},
	}
}

func rejectionCases() []fixtureSpec {
	t := &testing.T{}
	return []fixtureSpec{
		{
			name:        "unknown operation",
			why:         "An unrecognised operation must fail loudly. Silently ignoring it would let a newer client's edit vanish on an older server.",
			doc:         base(t),
			ops:         []Op{{Type: "not.an.op", Args: []byte(`{}`)}},
			expectError: "unknown operation",
		},
		{
			name:        "note pitch out of range",
			why:         "Validation runs on the result, so an operation cannot produce a document that later code has to defend against.",
			doc:         base(t),
			ops:         []Op{op(t, NotesUpdate, NotesUpdateArgs{ClipID: "clip-1", Notes: []NoteChange{{ID: "n1", Pitch: intp(200)}}})},
			expectError: "pitch",
		},
		{
			name:        "removing a track that still has clips",
			why:         "Clips reference tracks, so a batch that removes only the track leaves them dangling. This is refused by the validator at the batch boundary rather than by a per-operation guard, so that adding a track with its spine — and undoing that — stays legal.",
			doc:         base(t),
			ops:         []Op{op(t, TrackRemove, IDArgs{ID: "track-1"})},
			expectError: "references unknown track",
		},
		{
			name:        "removing a node in a track spine",
			why:         "The spine is what makes the mixer and arrangement projections resolve; removing part of it would render an empty strip with no explanation. Caught by the validator at the batch boundary.",
			doc:         base(t),
			ops:         []Op{op(t, GraphNodeRemove, IDArgs{ID: "syn-1"})},
			expectError: "references unknown node",
		},
		{
			name:        "removing the tempo at tick zero",
			why:         "Tick 0 defines the song's timebase; without it the transport has no tempo at all.",
			doc:         base(t),
			ops:         []Op{op(t, TempoRemoveEvent, TickArgs{Tick: 0})},
			expectError: "tick 0",
		},
		{
			name: "a failing operation in the middle of a batch",
			why:  "Batches are atomic. A half-applied batch would corrupt a song in a way undo could not repair, because the inverse for the failed half was never produced.",
			doc:  base(t),
			ops: []Op{
				op(t, ProjectRename, RenameArgs{Name: "Should not survive"}),
				op(t, ClipRemove, IDArgs{ID: "no-such-clip"}),
			},
			expectError: "no clip",
		},
	}
}
